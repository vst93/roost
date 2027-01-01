package historyremote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

// SSHConfig configures a history source that reads a host's agent stores
// through the connection's existing SSH transport.
type SSHConfig struct {
	SSH      relay.SSHConfig
	SourceID core.SourceID
}

type sshBackend struct {
	cfg      SSHConfig
	mirrorMu sync.Mutex
	dir      string
	mirrors  map[string]*sshMirror
	adMu     sync.Mutex
	adapters map[history.Kind]*history.Adapter
	probeMu  sync.Mutex
	probes   map[string]sshProbeCache
}

// sshProbeCache keeps a row's parsed result keyed by the remote file's size
// and mtime. A periodic list still runs one cheap metadata walk, but only
// changed files pay for head/tail transfers.
type sshProbeCache struct {
	mod     int64
	size    int64
	session core.Session
	ok      bool
}

// NewSSH builds a read-only history source over an SSH connection.
func NewSSH(cfg SSHConfig) *Adapter {
	return &Adapter{sourceID: cfg.SourceID, backend: &sshBackend{
		cfg: cfg, mirrors: map[string]*sshMirror{}, adapters: map[history.Kind]*history.Adapter{},
		probes: map[string]sshProbeCache{},
	}}
}

type sshCandidate struct {
	kind history.Kind
	path string
	mod  time.Time
	size int64
}

type sshLine struct {
	kind history.Kind
	path string
	mod  time.Time
	size int64
}

const sshHistoryListScript = `emit() {
  k="$1"; p="$2"
  [ -f "$p" ] || return
  case "$p" in *.jsonl|*.jsonl.zst|*.jsonl.zstd) ;; *) return;; esac
  s=$(stat -c '%Y %s' "$p" 2>/dev/null || stat -f '%m %z' "$p" 2>/dev/null || echo "0 0")
  set -- $s
  printf '%s\t%s\t%s\t%s\n' "$k" "$1" "$2" "$p"
}
list_root() {
  k="$1"; r="$2"
  [ -n "$r" ] || return
  [ -d "$r" ] || return
  find "$r" -type f -print 2>/dev/null | while IFS= read -r p; do emit "$k" "$p"; done
}
home="${HOME:-}"
sep="/"
pi="${PI_CODING_AGENT_DIR:-$home$sep.pi${sep}agent}"
case "$pi" in */sessions) piroot="$pi";; *) piroot="$pi/sessions";; esac
list_root pi "$piroot"
codex="${CODEX_HOME:-$home$sep.codex}"
case "$codex" in
  */sessions) cxbase="${codex%/sessions}";;
  */archived_sessions) cxbase="${codex%/archived_sessions}";;
  *) cxbase="$codex";;
esac
list_root codex "$cxbase/sessions"
list_root codex "$cxbase/archived_sessions"
claude="${CLAUDE_CONFIG_DIR:-$home$sep.claude}"
case "$claude" in */projects) croot="$claude";; *) croot="$claude/projects";; esac
list_root claude "$croot"
dsh="${DSH_HOME:-$home$sep.dsh}"
case "$dsh" in */sessions) droot="$dsh";; *) droot="$dsh/sessions";; esac
list_root dsh "$droot"
exit 0
`

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func kindFromLine(s string) (history.Kind, bool) {
	switch s {
	case "pi":
		return history.Pi, true
	case "codex":
		return history.Codex, true
	case "claude":
		return history.Claude, true
	case "dsh":
		return history.DSH, true
	}
	return 0, false
}

func parseSSHHistoryList(raw []byte) []sshCandidate {
	seen := map[string]bool{}
	var byKind = map[history.Kind][]sshCandidate{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\t", 4)
		if len(fields) != 4 {
			continue
		}
		kind, ok := kindFromLine(fields[0])
		if !ok {
			continue
		}
		modUnix, err := strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64)
		if err != nil {
			continue
		}
		size, err := strconv.ParseInt(strings.TrimSpace(fields[2]), 10, 64)
		if err != nil {
			continue
		}
		path := fields[3]
		if !filepath.IsAbs(path) || !history.MatchFile(kind, path) || history.IsCompressedPath(path) {
			continue
		}
		if strings.Contains(filepath.ToSlash(path), "/subagents/") && kind == history.Claude {
			continue
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		byKind[kind] = append(byKind[kind], sshCandidate{kind: kind, path: path, mod: time.Unix(modUnix, 0), size: size})
	}
	var result []sshCandidate
	for _, cands := range byKind {
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
		if len(cands) > 200 {
			cands = cands[:200]
		}
		result = append(result, cands...)
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].mod.After(result[j].mod) })
	return result
}

// sshProbeSizes returns the head and tail windows fetched for one candidate.
// SSH carries these bytes uncompressed, so a phone link cannot afford half a
// megabyte of head and tail for every file: a store with hundreds of sessions
// would move hundreds of megabytes per list and blow the client timeout.
func sshProbeSizes(kind history.Kind) (headMax, tailMax int64) {
	if kind == history.Codex {
		// Codex puts its session meta and developer instructions ahead of the
		// first real user message, which pushes that line further into the file.
		return 160 << 10, 64 << 10
	}
	return 64 << 10, 64 << 10
}

func (b *sshBackend) probe(ctx context.Context, c sshCandidate) (core.Session, bool, error) {
	key := strconv.Itoa(int(c.kind)) + "|" + c.path
	b.probeMu.Lock()
	if cached, ok := b.probes[key]; ok && cached.mod == c.mod.Unix() && cached.size == c.size {
		b.probeMu.Unlock()
		return cached.session, cached.ok, nil
	}
	b.probeMu.Unlock()
	headMax, tailMax := sshProbeSizes(c.kind)
	var head bytes.Buffer
	size, _, err := relay.FetchSSHFileHead(ctx, b.cfg.SSH, c.path, headMax, &head)
	if err != nil {
		return core.Session{}, false, err
	}
	tail := head.Bytes()
	if size > int64(len(head.Bytes())) {
		var tb bytes.Buffer
		if _, _, err := relay.FetchSSHFileTail(ctx, b.cfg.SSH, c.path, tailMax, &tb); err != nil {
			return core.Session{}, false, err
		}
		tail = tb.Bytes()
	}
	s, ok := history.ProbeFile(ctx, c.kind, c.path, c.mod, head.Bytes(), tail)
	b.probeMu.Lock()
	if len(b.probes) > 1024 {
		b.probes = map[string]sshProbeCache{}
	}
	b.probes[key] = sshProbeCache{mod: c.mod.Unix(), size: c.size, session: s, ok: ok}
	b.probeMu.Unlock()
	return s, ok, nil
}

func (b *sshBackend) List(ctx context.Context, limit int) ([]core.Session, int, bool, error) {
	raw, err := relay.RunSSHCommand(ctx, b.cfg.SSH, "sh -c "+shellQuote(sshHistoryListScript))
	if err != nil {
		return nil, 0, false, err
	}
	cands := parseSSHHistoryList(raw)
	total := len(cands)
	if total == 0 {
		return nil, 0, false, nil
	}
	hasMore := false
	if limit > 0 && len(cands) > limit {
		cands = cands[:limit]
		hasMore = true
	}
	sessions := make([]core.Session, 0, len(cands))
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(c sshCandidate) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			s, ok, err := b.probe(ctx, c)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			if ok {
				sessions = append(sessions, s)
			}
		}(c)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		// Keep whatever was probed before the deadline: the cache holds those
		// rows, and the next refresh only pays for the remaining files.
		if len(sessions) == 0 {
			return nil, total, hasMore, err
		}
		hasMore = true
	}
	if len(sessions) == 0 && firstErr != nil {
		return nil, total, hasMore, firstErr
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].Updated.After(sessions[j].Updated) })
	return sessions, total, hasMore, nil
}

func (b *sshBackend) localAdapter(kind history.Kind) *history.Adapter {
	b.adMu.Lock()
	defer b.adMu.Unlock()
	if a := b.adapters[kind]; a != nil {
		return a
	}
	a := history.New(history.Config{Kind: kind, SourceID: b.cfg.SourceID})
	b.adapters[kind] = a
	return a
}

type sshMirror struct {
	mu    sync.Mutex
	local string
	known bool
	size  int64
	mod   int64
}

type mirrorWriter struct {
	path   string
	offset int64
	f      *os.File
	opened bool
}

func (w *mirrorWriter) Write(p []byte) (int, error) {
	if w.f == nil {
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return 0, err
		}
		if err := f.Truncate(w.offset); err != nil {
			_ = f.Close()
			return 0, err
		}
		if _, err := f.Seek(w.offset, io.SeekStart); err != nil {
			_ = f.Close()
			return 0, err
		}
		w.f, w.opened = f, true
	}
	return w.f.Write(p)
}

func (w *mirrorWriter) close() error {
	if w.f == nil {
		return nil
	}
	if err := w.f.Sync(); err != nil {
		_ = w.f.Close()
		return err
	}
	return w.f.Close()
}

func localPrefixHash(path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyN(h, f, n); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (b *sshBackend) mirrorFor(remotePath string) (*sshMirror, error) {
	b.mirrorMu.Lock()
	defer b.mirrorMu.Unlock()
	if st, ok := b.mirrors[remotePath]; ok {
		return st, nil
	}
	if b.dir == "" {
		dir, err := os.MkdirTemp("", "roost-history-*")
		if err != nil {
			return nil, err
		}
		b.dir = dir
	}
	sum := sha256.Sum256([]byte(string(b.cfg.SourceID) + "\x00" + remotePath))
	// Keep the remote basename: Claude's resume reader matches the file name
	// against its session id, and a random mirror name would hide that.
	base := filepath.Base(remotePath)
	if base == "" || base == "." || base == ".." {
		base = "session.jsonl"
	}
	st := &sshMirror{local: filepath.Join(b.dir, fmt.Sprintf("%x", sum[:])+"-"+base)}
	b.mirrors[remotePath] = st
	return st, nil
}

func (b *sshBackend) mirrorFile(ctx context.Context, remotePath string) (string, error) {
	st, err := b.mirrorFor(remotePath)
	if err != nil {
		return "", err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.known {
		_ = os.Remove(st.local)
	}
	offset := int64(0)
	if info, err := os.Stat(st.local); err == nil && st.known {
		offset = info.Size()
	}
	prefixHash := ""
	if offset > 0 {
		prefixHash = localPrefixHash(st.local, offset)
	}
	knownMod := int64(-1)
	if offset > 0 && st.known && st.mod > 0 {
		knownMod = st.mod
	}
	for attempt := 0; attempt < 2; attempt++ {
		w := &mirrorWriter{path: st.local, offset: offset}
		size, mod, remotePrefix, err := relay.FetchSSHFileKnown(ctx, b.cfg.SSH, remotePath, offset, prefixHash, knownMod, w)
		closeErr := w.close()
		if err != nil {
			if w.opened {
				_ = os.Truncate(st.local, offset)
			}
			if errors.Is(err, fs.ErrNotExist) {
				st.known = false
				_ = os.Remove(st.local)
			}
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		rewritten := false
		if offset > 0 {
			verified := remotePrefix != "" && remotePrefix != "-"
			rewritten = size < offset ||
				verified && !strings.EqualFold(remotePrefix, prefixHash) ||
				!verified && size == offset && st.known && mod != st.mod
		}
		if rewritten && attempt == 0 {
			offset, prefixHash = 0, ""
			st.known = false
			_ = os.Remove(st.local)
			continue
		}
		st.known, st.size, st.mod = true, size, mod
		return st.local, nil
	}
	return st.local, nil
}

func sshKind(agent string) (history.Kind, error) {
	if kind, ok := history.AgentKind(agent); ok {
		return kind, nil
	}
	return 0, &adapter.Unsupported{What: "history agent " + agent}
}

func (b *sshBackend) TranscriptPage(ctx context.Context, agent, path, before string, limit int) (adapter.TranscriptPage, error) {
	kind, err := sshKind(agent)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	local, err := b.mirrorFile(ctx, path)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	return b.localAdapter(kind).TranscriptPage(ctx, local, before, limit)
}

func (b *sshBackend) Transcript(ctx context.Context, agent, path string, limit int) ([]core.Event, error) {
	kind, err := sshKind(agent)
	if err != nil {
		return nil, err
	}
	local, err := b.mirrorFile(ctx, path)
	if err != nil {
		return nil, err
	}
	return b.localAdapter(kind).Transcript(ctx, local, limit)
}

func (b *sshBackend) SavedSession(ctx context.Context, agent, path string) (adapter.SavedSession, error) {
	kind, err := sshKind(agent)
	if err != nil {
		return adapter.SavedSession{}, err
	}
	local, err := b.mirrorFile(ctx, path)
	if err != nil {
		return adapter.SavedSession{}, err
	}
	saved, err := b.localAdapter(kind).SavedSession(ctx, local)
	if err != nil {
		return adapter.SavedSession{}, err
	}
	saved.Path = path
	return saved, nil
}

func (b *sshBackend) Close() error {
	b.mirrorMu.Lock()
	dir := b.dir
	b.dir = ""
	b.mirrors = map[string]*sshMirror{}
	b.mirrorMu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	return nil
}
