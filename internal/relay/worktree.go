package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/vst93/roost/internal/tasks"
	"golang.org/x/crypto/ssh"
)

const maxRelayWorktreePatch = 64 * 1024

func (s *Server) worktreeTarget(w http.ResponseWriter, r *http.Request) (Target, bool) {
	targetID := r.URL.Query().Get("target_id")
	if targetID == "" {
		http.Error(w, "missing target_id", http.StatusBadRequest)
		return Target{}, false
	}
	s.mu.RLock()
	target, ok := s.targets[targetID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown target", http.StatusNotFound)
		return Target{}, false
	}
	if target.Kind != "herdr-tui" && target.Kind != "herdr-core" && target.Kind != "hermes" {
		http.Error(w, "target does not expose a working directory", http.StatusBadRequest)
		return Target{}, false
	}
	return target, true
}

func (s *Server) handleWorktreeChanges(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.worktreeTarget(w, r); !ok {
		return
	}
	dir := r.URL.Query().Get("dir")
	if dir == "" || !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		http.Error(w, "missing absolute dir", http.StatusBadRequest)
		return
	}
	changes := tasks.WorktreeChangesAt(r.Context(), dir)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"changes": changes})
}

func (s *Server) handleWorktreePatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.worktreeTarget(w, r); !ok {
		return
	}
	q := r.URL.Query()
	dir, rel := q.Get("dir"), q.Get("path")
	if dir == "" || !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		http.Error(w, "missing absolute dir", http.StatusBadRequest)
		return
	}
	if !safeWorktreeRelPath(rel) {
		http.Error(w, "missing relative path", http.StatusBadRequest)
		return
	}
	patch, err := tasks.WorktreePatchAt(r.Context(), dir, rel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"patch": patch})
}

func safeWorktreeRelPath(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) || filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return false
	}
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return false
		}
	}
	return true
}

// FetchRelayWorktreeChanges reads the uncommitted working-tree changes of a
// directory on the relay host. It mirrors the relay file calls: an older relay
// without the route answers 404 and the caller hides the feature.
func FetchRelayWorktreeChanges(ctx context.Context, endpoint, token, targetID, dir string) (tasks.WorktreeChanges, error) {
	data, err := relayWorktreeGET(ctx, endpoint, token, "/v1/worktree/changes", url.Values{
		"target_id": {targetID}, "dir": {dir},
	})
	if err != nil {
		return tasks.WorktreeChanges{}, err
	}
	var body struct {
		Changes tasks.WorktreeChanges `json:"changes"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return tasks.WorktreeChanges{}, err
	}
	if body.Changes.Files == nil {
		body.Changes.Files = []tasks.ChangeFile{}
	}
	return body.Changes, nil
}

// FetchRelayWorktreePatch reads one changed file's unified diff from the relay host.
func FetchRelayWorktreePatch(ctx context.Context, endpoint, token, targetID, dir, rel string) (string, error) {
	data, err := relayWorktreeGET(ctx, endpoint, token, "/v1/worktree/patch", url.Values{
		"target_id": {targetID}, "dir": {dir}, "path": {rel},
	})
	if err != nil {
		return "", err
	}
	var body struct {
		Patch string `json:"patch"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return "", err
	}
	return body.Patch, nil
}

func relayWorktreeGET(ctx context.Context, endpoint, token, route string, q url.Values) ([]byte, error) {
	hc, base, err := RelayHTTPClient(endpoint, token)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(base + route)
	if err != nil {
		return nil, err
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("relay %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func sshWorktreeCommand(script, dir string, extra ...string) string {
	parts := []string{"sh -c", shellQuote(script), "sh", shellQuote(dir)}
	for _, e := range extra {
		parts = append(parts, shellQuote(e))
	}
	return strings.Join(parts, " ")
}

// FetchSSHWorktreeChanges reads the uncommitted working-tree changes of dir
// over the shared SSH connection. It is the SSH counterpart of
// FetchRelayWorktreeChanges.
func FetchSSHWorktreeChanges(ctx context.Context, cfg SSHConfig, dir string) (tasks.WorktreeChanges, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return tasks.WorktreeChanges{Git: false, Note: "not a git repository"}, nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return tasks.WorktreeChanges{}, err
		}
		out, notRepo, err := fetchSSHWorktreeOnce(ctx, lease.client, dir)
		if err == nil {
			lease.release()
			if notRepo {
				return tasks.WorktreeChanges{Git: false, Note: "not a git repository"}, nil
			}
			return parseSSHWorktree(out), nil
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return tasks.WorktreeChanges{Git: false, Note: "not a git repository"}, nil
		}
		if ctx.Err() != nil {
			return tasks.WorktreeChanges{}, ctx.Err()
		}
		return tasks.WorktreeChanges{}, fmt.Errorf("%w: reading changes in %s: %v", ErrSSHRemote, dir, err)
	}
	return tasks.WorktreeChanges{}, fmt.Errorf("%w: reading changes in %s", ErrSSHRemote, dir)
}

const sshWorktreeScript = `d="$1"
root=$(git -C "$d" rev-parse --show-toplevel 2>/dev/null) || exit 2
branch=$(git -C "$root" symbolic-ref --short -q HEAD 2>/dev/null || git -C "$root" rev-parse --short -q HEAD 2>/dev/null)
head=$(git -C "$root" rev-parse --verify -q HEAD 2>/dev/null)
printf '\001ROOT\001\000%s\000\001BRANCH\001\000%s\000\001HEAD\001\000%s\000\001NUMSTAT\001\000' "$root" "$branch" "$head"
if [ -n "$head" ]; then
  git -C "$root" diff --no-ext-diff --numstat -z HEAD
else
  git -C "$root" diff --no-ext-diff --cached --numstat -z
  git -C "$root" diff --no-ext-diff --numstat -z
fi
printf '\001NAME\001\000'
if [ -n "$head" ]; then
  git -C "$root" diff --no-ext-diff --name-status -z HEAD
else
  git -C "$root" diff --no-ext-diff --cached --name-status -z
  git -C "$root" diff --no-ext-diff --name-status -z
fi
printf '\001OTHERS\001\000'
git -C "$root" ls-files --others --exclude-standard -z
printf '\001END\001'`

func fetchSSHWorktreeOnce(ctx context.Context, client *ssh.Client, dir string) (out []byte, notRepo bool, err error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	data, err := sess.Output(sshWorktreeCommand(sshWorktreeScript, dir))
	if err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return nil, true, nil
		}
		return nil, false, err
	}
	return data, false, nil
}

func parseSSHWorktree(out []byte) tasks.WorktreeChanges {
	changes := tasks.WorktreeChanges{Git: true, Files: []tasks.ChangeFile{}}
	sections := map[string][]string{}
	cur := ""
	for _, tok := range strings.Split(string(out), "\x00") {
		if len(tok) > 2 && tok[0] == '\x01' && tok[len(tok)-1] == '\x01' {
			cur = tok[1 : len(tok)-1]
			sections[cur] = []string{}
			continue
		}
		if tok == "" && cur == "" {
			continue
		}
		if cur != "" {
			sections[cur] = append(sections[cur], tok)
		}
	}
	first := func(name string) string {
		if v := sections[name]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	reassemble := func(name string) string {
		v := sections[name]
		if len(v) == 0 {
			return ""
		}
		if len(v[len(v)-1]) == 0 {
			v = v[:len(v)-1]
		}
		if len(v) == 0 {
			return ""
		}
		return strings.Join(v, "\x00") + "\x00"
	}
	changes.Root = first("ROOT")
	changes.Branch = first("BRANCH")
	changes.HeadSHA = first("HEAD")
	files, truncated := tasks.ParseWorktreeChanges(reassemble("NUMSTAT"), reassemble("NAME"), reassemble("OTHERS"), nil)
	changes.Files = files
	changes.Truncated = truncated
	return changes
}

const sshWorktreePatchScript = `d="$1"; rel="$2"
root=$(git -C "$d" rev-parse --show-toplevel 2>/dev/null) || exit 2
if [ -n "$(git -C "$root" ls-files --others --exclude-standard -- "$rel" 2>/dev/null)" ]; then
  printf 'UNTRACKED\000%s' "$root"
  exit 0
fi
printf 'PATCH\000'
if git -C "$root" rev-parse --verify -q HEAD >/dev/null 2>&1; then
  git -C "$root" diff --no-ext-diff HEAD -- "$rel"
else
  out=$(git -C "$root" diff --no-ext-diff --cached -- "$rel")
  if [ -z "$out" ]; then out=$(git -C "$root" diff --no-ext-diff -- "$rel"); fi
  printf '%s' "$out"
fi`

// FetchSSHWorktreePatch reads one changed file's unified diff over SSH.
func FetchSSHWorktreePatch(ctx context.Context, cfg SSHConfig, dir, rel string) (string, error) {
	if strings.TrimSpace(dir) == "" || !safeWorktreeRelPath(rel) {
		return "", nil
	}
	var (
		out     []byte
		notRepo bool
		lastErr error
	)
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return "", err
		}
		out, notRepo, lastErr = fetchSSHWorktreePatchOnce(ctx, lease.client, dir, rel)
		if lastErr == nil {
			lease.release()
			break
		}
		var exit *ssh.ExitError
		if !errors.As(lastErr, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(lastErr, &exit) && exit.ExitStatus() == 2 {
			return "", nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: reading patch %s: %v", ErrSSHRemote, rel, lastErr)
	}
	if lastErr != nil {
		return "", fmt.Errorf("%w: reading patch %s: %v", ErrSSHRemote, rel, lastErr)
	}
	if notRepo || len(out) == 0 {
		return "", nil
	}
	kind, rest, _ := strings.Cut(string(out), "\x00")
	if kind == "UNTRACKED" {
		root := rest
		remotePath := strings.TrimRight(root, "/") + "/" + path.Clean(rel)
		var buf strings.Builder
		if _, _, _, err := FetchSSHFile(ctx, cfg, remotePath, 0, "", &buf); err != nil {
			return "", err
		}
		return tasks.UntrackedPatch(rel, []byte(buf.String())), nil
	}
	patch := rest
	if len(patch) > maxRelayWorktreePatch {
		patch = patch[:maxRelayWorktreePatch] + "\n... (truncated)"
	}
	return patch, nil
}

func fetchSSHWorktreePatchOnce(ctx context.Context, client *ssh.Client, dir, rel string) (out []byte, notRepo bool, err error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	data, err := sess.Output(sshWorktreeCommand(sshWorktreePatchScript, dir, rel))
	if err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return nil, true, nil
		}
		return nil, false, err
	}
	return data, false, nil
}
