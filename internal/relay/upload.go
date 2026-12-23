package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultUploadMaxBytes = 20 << 20
	defaultUploadTTL      = 24 * time.Hour
	uploadCleanupEvery    = 10 * time.Minute
	uploadStagedPrefix    = "roost-"
)

// uploadDir resolves the directory the server stages attachments in. It is
// created owner-only so another local account cannot read or race the files.
func (s *Server) uploadDir() string {
	if dir := strings.TrimSpace(s.cfg.UploadDir); dir != "" {
		return dir
	}
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "roost", "uploads")
	}
	return filepath.Join(os.TempDir(), "roost-uploads")
}

func (s *Server) uploadTTL() time.Duration {
	if s.cfg.UploadTTL > 0 {
		return s.cfg.UploadTTL
	}
	return defaultUploadTTL
}

func (s *Server) uploadMaxBytes() int64 {
	if s.cfg.UploadMaxBytes > 0 {
		return s.cfg.UploadMaxBytes
	}
	return defaultUploadMaxBytes
}

// safeUploadName keeps the extension and only characters that are safe in a
// path and in a prompt's @file reference. Traversal is impossible because the
// result is a single base name.
func safeUploadName(raw string) string {
	name := filepath.Base(strings.TrimSpace(raw))
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "attachment"
	}
	ext := cleanUploadPart(filepath.Ext(name))
	stem := cleanUploadPart(strings.TrimSuffix(name, filepath.Ext(name)))
	if stem == "" {
		stem = "attachment"
	}
	if len(ext) > 16 {
		ext = ""
	}
	suffix := ""
	if ext != "" {
		suffix = "." + ext
	}
	if len(stem)+len(suffix) > 120 {
		stem = stem[:120-len(suffix)]
	}
	return stem + suffix
}

func cleanUploadPart(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), ".-")
}

func randomUploadPrefix() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

func ensureOwnerDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("upload path is not a directory")
	}
	// A symlink here could redirect our writes into another directory.
	if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("upload directory is a symlink")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return nil
}

// pruneUploads removes staged attachments older than ttl. Entries are staged
// under a roost-* name (sometimes a directory holding the original filename);
// symlinks are never followed.
func pruneUploads(dir string, ttl time.Duration, now time.Time) {
	if ttl <= 0 {
		ttl = defaultUploadTTL
	}
	cutoff := now.Add(-ttl)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), uploadStagedPrefix) {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(full)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			if info.ModTime().Before(cutoff) {
				_ = os.RemoveAll(full)
				continue
			}
			subEntries, _ := os.ReadDir(full)
			for _, sub := range subEntries {
				child := filepath.Join(full, sub.Name())
				ci, cerr := os.Lstat(child)
				if cerr != nil || ci.Mode()&os.ModeSymlink != 0 || !ci.Mode().IsRegular() {
					continue
				}
				if ci.ModTime().Before(cutoff) {
					_ = os.Remove(child)
				}
			}
			if remaining, _ := os.ReadDir(full); len(remaining) == 0 {
				_ = os.Remove(full)
			}
			continue
		}
		if info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
			_ = os.Remove(full)
		}
	}
}

func (s *Server) pruneUploads() {
	pruneUploads(s.uploadDir(), s.uploadTTL(), time.Now())
}

func (s *Server) uploadCleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(uploadCleanupEvery)
	defer ticker.Stop()
	s.pruneUploads()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pruneUploads()
		}
	}
}

// handleUpload stores a client-picked file on the relay host and answers the
// absolute path where a local runtime can read it. Only herdr targets need
// this: Hermes has its own attachment API and receives bytes through it.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	targetID := q.Get("target_id")
	if targetID == "" {
		http.Error(w, "missing target_id", http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	target, ok := s.targets[targetID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown target", http.StatusNotFound)
		return
	}
	if target.Kind != "herdr-tui" && target.Kind != "herdr-core" {
		http.Error(w, "target does not accept attachment uploads", http.StatusBadRequest)
		return
	}
	limit := s.uploadMaxBytes()
	body := http.MaxBytesReader(w, r.Body, limit+1)
	data, err := io.ReadAll(body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || int64(len(data)) > limit {
			http.Error(w, "file is too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "cannot read upload", http.StatusBadRequest)
		return
	}
	if int64(len(data)) > limit {
		http.Error(w, "file is too large", http.StatusRequestEntityTooLarge)
		return
	}
	if len(data) == 0 {
		http.Error(w, "empty upload", http.StatusBadRequest)
		return
	}
	name := safeUploadName(q.Get("name"))
	dir := s.uploadDir()
	if err := ensureOwnerDir(dir); err != nil {
		http.Error(w, "cannot prepare upload directory", http.StatusInternalServerError)
		return
	}
	s.pruneUploads()
	subdir := filepath.Join(dir, uploadStagedPrefix+randomUploadPrefix())
	if err := os.Mkdir(subdir, 0o700); err != nil {
		http.Error(w, "cannot store upload", http.StatusInternalServerError)
		return
	}
	path := filepath.Join(subdir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = os.Remove(subdir)
		http.Error(w, "cannot store upload", http.StatusInternalServerError)
		return
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.RemoveAll(subdir)
		http.Error(w, "cannot store upload", http.StatusInternalServerError)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.RemoveAll(subdir)
		http.Error(w, "cannot store upload", http.StatusInternalServerError)
		return
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = os.RemoveAll(subdir)
		http.Error(w, "cannot protect upload", http.StatusInternalServerError)
		return
	}
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"path": path,
		"name": name,
		"size": len(data),
	})
}

// UploadRelayFile uploads one attachment to a Roost relay and returns the path
// on the relay host where its local runtimes can read it.
func UploadRelayFile(ctx context.Context, endpoint, token, targetID, name string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("empty attachment")
	}
	hc, base, err := RelayHTTPClient(endpoint, token)
	if err != nil {
		return "", err
	}
	client := *hc
	client.Timeout = 2 * time.Minute
	u, err := url.Parse(base + "/v1/uploads")
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("target_id", targetID)
	q.Set("name", name)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("relay %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Path == "" {
		return "", fmt.Errorf("relay returned an unreadable upload answer")
	}
	return out.Path, nil
}
