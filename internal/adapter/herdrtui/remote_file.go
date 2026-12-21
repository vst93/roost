package herdrtui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// mirrorState is one remote session file copied into a local scratch path so
// the history reader can parse it with the same append cache it uses for a
// local agent. size and mod belong to the remote file as of the last fetch.
type mirrorState struct {
	mu        sync.Mutex
	local     string
	known     bool
	size      int64
	mod       int64
	checkedAt time.Time
}

// remoteMirrorFreshFor is how long a verified remote mirror stands without
// asking the far side again when the runtime supports metadata-aware fetches.
// It only coalesces a rapid revisit; the normal list/transcript refresh cadence
// is unchanged, and an active pane's next read past the window revalidates.
var remoteMirrorFreshFor = 2 * time.Second

// mirrorSessionFile keeps a local copy of a remote session file in step with
// the far side and returns the local path the history adapter reads. Only the
// bytes after what was already copied are transferred when the agent appends;
// a rewritten or truncated file is copied again from the start.
func (a *Adapter) mirrorSessionFile(ctx context.Context, remotePath string) (string, error) {
	if a.cfg.FetchFile == nil && a.cfg.FetchFileMeta == nil {
		return "", errors.New("no remote file reader")
	}
	st, err := a.mirrorFor(remotePath)
	if err != nil {
		return "", err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	metaFetch := a.cfg.FetchFileMeta
	if metaFetch != nil && st.known && !st.checkedAt.IsZero() && time.Since(st.checkedAt) < remoteMirrorFreshFor {
		if info, err := os.Stat(st.local); err == nil && info.Size() == st.size {
			return st.local, nil
		}
	}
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
	if metaFetch != nil && offset > 0 && st.known && st.mod > 0 {
		knownMod = st.mod
	}
	for attempt := 0; attempt < 2; attempt++ {
		w := &mirrorWriter{path: st.local, offset: offset}
		var size, mod int64
		var remotePrefix string
		var err error
		if metaFetch != nil {
			size, mod, remotePrefix, err = metaFetch(ctx, remotePath, offset, prefixHash, knownMod, w)
		} else {
			size, mod, remotePrefix, err = a.cfg.FetchFile(ctx, remotePath, offset, prefixHash, w)
		}
		closeErr := w.close()
		if err != nil {
			// A failed copy must leave the previous mirror intact so the next
			// attempt resumes from the same offset instead of duplicating bytes.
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
			offset = 0
			prefixHash = ""
			st.known = false
			_ = os.Remove(st.local)
			continue
		}
		st.known, st.size, st.mod, st.checkedAt = true, size, mod, time.Now()
		return st.local, nil
	}
	return st.local, nil
}

// mirrorWriter opens the local file only when remote bytes actually arrive, so
// an unchanged remote file does not refresh the local mtime and invalidate the
// history reader's cache.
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

func (a *Adapter) mirrorFor(remotePath string) (*mirrorState, error) {
	a.mirrorMu.Lock()
	defer a.mirrorMu.Unlock()
	if a.mirrors == nil {
		a.mirrors = map[string]*mirrorState{}
	}
	if st, ok := a.mirrors[remotePath]; ok {
		return st, nil
	}
	if a.mirrorDir == "" {
		dir, err := os.MkdirTemp("", "roost-sessions-*")
		if err != nil {
			return nil, err
		}
		a.mirrorDir = dir
	}
	sum := sha256.Sum256([]byte(string(a.cfg.SourceID) + "\x00" + remotePath))
	name := fmt.Sprintf("%x", sum[:]) + sessionSuffix(remotePath)
	st := &mirrorState{local: filepath.Join(a.mirrorDir, name)}
	a.mirrors[remotePath] = st
	return st, nil
}

func sessionSuffix(path string) string {
	lower := strings.ToLower(path)
	for _, suffix := range []string{".jsonl.zstd", ".jsonl.zst", ".jsonl"} {
		if strings.HasSuffix(lower, suffix) {
			return suffix
		}
	}
	return ".jsonl"
}

// localPrefixHash is the SHA-256 of the mirrored prefix already on disk. The
// remote script returns the same digest for its own prefix, so a rewritten
// session that grew past the old offset is still detected instead of being
// mistaken for an append.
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
