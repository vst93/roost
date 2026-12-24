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

type uploadResult struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type stagedUpload struct {
	id        string
	name      string
	targetID  string
	path      string
	dir       string
	size      int64
	offset    int64
	done      bool
	result    uploadResult
	updatedAt time.Time
}

func (s *Server) pruneUploadSessionsLocked(now time.Time) {
	cutoff := now.Add(-s.uploadTTL())
	for id, up := range s.uploads {
		if up.updatedAt.Before(cutoff) {
			_ = os.RemoveAll(up.dir)
			delete(s.uploads, id)
		}
	}
}

func (s *Server) pruneUploads() {
	now := time.Now()
	pruneUploads(s.uploadDir(), s.uploadTTL(), now)
	s.uploadsMu.Lock()
	s.pruneUploadSessionsLocked(now)
	s.uploadsMu.Unlock()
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

func (s *Server) validUploadTarget(targetID string) (int, string) {
	if targetID == "" {
		return http.StatusBadRequest, "missing target_id"
	}
	s.mu.RLock()
	target, ok := s.targets[targetID]
	s.mu.RUnlock()
	if !ok {
		return http.StatusNotFound, "unknown target"
	}
	if target.Kind != "herdr-tui" && target.Kind != "herdr-core" {
		return http.StatusBadRequest, "target does not accept attachment uploads"
	}
	return 0, ""
}

func writeUploadJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// handleUploadInit starts a resumable upload staged under the same rules as
// the single-shot POST /v1/uploads path.
func (s *Server) handleUploadInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		TargetID string `json:"target_id"`
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(body).Decode(&in); err != nil {
		http.Error(w, "invalid upload request", http.StatusBadRequest)
		return
	}
	if status, msg := s.validUploadTarget(in.TargetID); status != 0 {
		http.Error(w, msg, status)
		return
	}
	limit := s.uploadMaxBytes()
	if in.Size <= 0 {
		http.Error(w, "empty upload", http.StatusBadRequest)
		return
	}
	if in.Size > limit {
		http.Error(w, "file is too large", http.StatusRequestEntityTooLarge)
		return
	}
	name := safeUploadName(in.Name)
	dir := s.uploadDir()
	if err := ensureOwnerDir(dir); err != nil {
		http.Error(w, "cannot prepare upload directory", http.StatusInternalServerError)
		return
	}
	s.pruneUploads()
	subdir, err := filepath.Abs(filepath.Join(dir, uploadStagedPrefix+randomUploadPrefix()))
	if err != nil {
		http.Error(w, "cannot store upload", http.StatusInternalServerError)
		return
	}
	if err := os.Mkdir(subdir, 0o700); err != nil {
		http.Error(w, "cannot store upload", http.StatusInternalServerError)
		return
	}
	path := filepath.Join(subdir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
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
	now := time.Now()
	s.uploadsMu.Lock()
	if s.uploads == nil {
		s.uploads = make(map[string]*stagedUpload)
	}
	var id string
	for {
		id = randomUploadPrefix()
		if _, exists := s.uploads[id]; !exists {
			break
		}
	}
	s.uploads[id] = &stagedUpload{
		id:        id,
		name:      name,
		targetID:  in.TargetID,
		path:      path,
		dir:       subdir,
		size:      in.Size,
		updatedAt: now,
	}
	s.uploadsMu.Unlock()
	writeUploadJSON(w, http.StatusCreated, map[string]any{"id": id, "offset": 0})
}

func (s *Server) handleUploadSession(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/v1/uploads/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleUploadStatus(w, r, id)
	case http.MethodPatch:
		s.handleUploadPatch(w, r, id)
	case http.MethodDelete:
		s.handleUploadAbort(w, r, id)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request, id string) {
	now := time.Now()
	s.uploadsMu.Lock()
	defer s.uploadsMu.Unlock()
	s.pruneUploadSessionsLocked(now)
	up, ok := s.uploads[id]
	if !ok {
		http.Error(w, "unknown upload", http.StatusNotFound)
		return
	}
	writeUploadJSON(w, http.StatusOK, map[string]any{
		"offset": up.offset,
		"size":   up.size,
		"done":   up.done,
	})
}

func (s *Server) handleUploadAbort(w http.ResponseWriter, r *http.Request, id string) {
	now := time.Now()
	s.uploadsMu.Lock()
	defer s.uploadsMu.Unlock()
	s.pruneUploadSessionsLocked(now)
	up, ok := s.uploads[id]
	if !ok {
		http.Error(w, "unknown upload", http.StatusNotFound)
		return
	}
	delete(s.uploads, id)
	_ = os.RemoveAll(up.dir)
	w.WriteHeader(http.StatusNoContent)
}

func writeUploadChunk(path string, offset int64, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Truncate(path, offset)
		return err
	}
	return f.Close()
}

func (s *Server) handleUploadPatch(w http.ResponseWriter, r *http.Request, id string) {
	rawOffset := strings.TrimSpace(r.Header.Get("X-Offset"))
	if rawOffset == "" {
		http.Error(w, "missing X-Offset", http.StatusBadRequest)
		return
	}
	offset, err := strconv.ParseInt(rawOffset, 10, 64)
	if err != nil || offset < 0 {
		http.Error(w, "invalid X-Offset", http.StatusBadRequest)
		return
	}
	limit := s.uploadMaxBytes()
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit+1))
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
	now := time.Now()
	s.uploadsMu.Lock()
	defer s.uploadsMu.Unlock()
	s.pruneUploadSessionsLocked(now)
	up, ok := s.uploads[id]
	if !ok {
		http.Error(w, "unknown upload", http.StatusNotFound)
		return
	}
	if offset != up.offset {
		writeUploadJSON(w, http.StatusConflict, map[string]any{"offset": up.offset})
		return
	}
	if up.done {
		if len(data) == 0 {
			writeUploadJSON(w, http.StatusCreated, up.result)
			return
		}
		writeUploadJSON(w, http.StatusConflict, map[string]any{"offset": up.offset})
		return
	}
	if int64(len(data)) > up.size-up.offset {
		http.Error(w, "upload exceeds declared size", http.StatusBadRequest)
		return
	}
	if int64(len(data)) > 0 {
		if err := writeUploadChunk(up.path, up.offset, data); err != nil {
			http.Error(w, "cannot store upload", http.StatusInternalServerError)
			return
		}
		up.offset += int64(len(data))
	}
	up.updatedAt = now
	// Keep the staged directory fresh for the TTL pruner while chunks arrive.
	_ = os.Chtimes(up.dir, now, now)
	if up.offset == up.size {
		up.done = true
		up.result = uploadResult{Path: up.path, Name: up.name, Size: up.size}
		writeUploadJSON(w, http.StatusCreated, up.result)
		return
	}
	writeUploadJSON(w, http.StatusOK, map[string]any{"offset": up.offset})
}

const (
	uploadChunkBytes   = 1 << 20
	uploadChunkRetries = 3
	uploadChunkBackoff = 50 * time.Millisecond
)

func sleepUploadRetry(ctx context.Context, attempt int) error {
	d := uploadChunkBackoff << attempt
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func uploadArg(req *http.Request, token string) {
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

func relayUploadLegacy(ctx context.Context, client *http.Client, base, token, targetID, name string, data []byte) (string, error) {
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
	uploadArg(req, token)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("relay %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out uploadResult
	if err := json.Unmarshal(body, &out); err != nil || out.Path == "" {
		return "", fmt.Errorf("relay returned an unreadable upload answer")
	}
	return out.Path, nil
}

func parseUploadResult(body []byte) (string, error) {
	var out uploadResult
	if err := json.Unmarshal(body, &out); err != nil || out.Path == "" {
		return "", fmt.Errorf("relay returned an unreadable upload answer")
	}
	return out.Path, nil
}

func relayUploadRequest(ctx context.Context, client *http.Client, method, rawURL, token string, body []byte, headers map[string]string) (int, []byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	uploadArg(req, token)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, respBody, nil
}

func relayUploadStatus(ctx context.Context, client *http.Client, base, token, id string) (offset, size int64, done bool, err error) {
	code, body, err := relayUploadRequest(ctx, client, http.MethodGet, base+"/v1/uploads/"+url.PathEscape(id), token, nil, nil)
	if err != nil {
		return 0, 0, false, err
	}
	if code >= 400 {
		return 0, 0, false, fmt.Errorf("relay %d: %s", code, strings.TrimSpace(string(body)))
	}
	var out struct {
		Offset int64 `json:"offset"`
		Size   int64 `json:"size"`
		Done   bool  `json:"done"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return 0, 0, false, fmt.Errorf("relay returned an unreadable upload status")
	}
	return out.Offset, out.Size, out.Done, nil
}

func relayUploadFinalize(ctx context.Context, client *http.Client, base, token, id string, size int64) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= uploadChunkRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		code, body, err := relayUploadRequest(ctx, client, http.MethodPatch,
			base+"/v1/uploads/"+url.PathEscape(id), token, nil,
			map[string]string{"X-Offset": strconv.FormatInt(size, 10), "Content-Type": "application/octet-stream"})
		if err == nil && code >= 200 && code < 300 {
			return parseUploadResult(body)
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("relay %d: %s", code, strings.TrimSpace(string(body)))
		}
		if attempt < uploadChunkRetries {
			if err := sleepUploadRetry(ctx, attempt); err != nil {
				return "", err
			}
		}
	}
	return "", lastErr
}

func relayUploadSession(ctx context.Context, client *http.Client, base, token, id string, data []byte, offset int64) (string, error) {
	size := int64(len(data))
	retries := 0
	for offset < size {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		end := offset + uploadChunkBytes
		if end > size {
			end = size
		}
		chunk := data[offset:end]
		start := offset
		code, body, err := relayUploadRequest(ctx, client, http.MethodPatch,
			base+"/v1/uploads/"+url.PathEscape(id), token, chunk,
			map[string]string{"X-Offset": strconv.FormatInt(offset, 10), "Content-Type": "application/octet-stream"})
		if err != nil {
			retries++
			if retries > uploadChunkRetries {
				return "", err
			}
			if waitErr := sleepUploadRetry(ctx, retries-1); waitErr != nil {
				return "", waitErr
			}
			// The server may have stored some or all of the chunk before the
			// connection dropped; align to its offset before sending again.
			if serverOffset, _, _, statusErr := relayUploadStatus(ctx, client, base, token, id); statusErr == nil {
				if serverOffset >= 0 && serverOffset <= size {
					offset = serverOffset
				}
			}
			continue
		}
		switch {
		case code >= 200 && code < 300:
			if end == size {
				return parseUploadResult(body)
			}
			offset = end
			retries = 0
		case code == http.StatusConflict:
			var conflict struct {
				Offset int64 `json:"offset"`
			}
			if json.Unmarshal(body, &conflict) == nil {
				offset = conflict.Offset
			} else if serverOffset, _, _, statusErr := relayUploadStatus(ctx, client, base, token, id); statusErr == nil {
				offset = serverOffset
			} else {
				return "", fmt.Errorf("relay 409: %s", strings.TrimSpace(string(body)))
			}
			if offset < 0 || offset > size {
				return "", fmt.Errorf("relay reported invalid upload offset %d", offset)
			}
			if offset == start {
				retries++
				if retries > uploadChunkRetries {
					return "", fmt.Errorf("relay 409: %s", strings.TrimSpace(string(body)))
				}
				if waitErr := sleepUploadRetry(ctx, retries-1); waitErr != nil {
					return "", waitErr
				}
			} else {
				retries = 0
			}
		case code >= 500 || code == http.StatusTooManyRequests:
			retries++
			if retries > uploadChunkRetries {
				return "", fmt.Errorf("relay %d: %s", code, strings.TrimSpace(string(body)))
			}
			if waitErr := sleepUploadRetry(ctx, retries-1); waitErr != nil {
				return "", waitErr
			}
		default:
			return "", fmt.Errorf("relay %d: %s", code, strings.TrimSpace(string(body)))
		}
	}
	return relayUploadFinalize(ctx, client, base, token, id, size)
}

// UploadRelayFile uploads one attachment to a Roost relay and returns the path
// on the relay host where its local runtimes can read it. It uses chunked
// resumable uploads when the relay supports them and falls back to the
// original single-request upload for older relays.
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
	initBody, err := json.Marshal(struct {
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		TargetID string `json:"target_id"`
	}{Name: name, Size: int64(len(data)), TargetID: targetID})
	if err != nil {
		return "", err
	}
	code, body, err := relayUploadRequest(ctx, &client, http.MethodPost, base+"/v1/uploads/init", token, initBody,
		map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return "", err
	}
	if code == http.StatusNotFound || code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented {
		return relayUploadLegacy(ctx, &client, base, token, targetID, name, data)
	}
	if code >= 400 {
		return "", fmt.Errorf("relay %d: %s", code, strings.TrimSpace(string(body)))
	}
	var initOut struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
	}
	if err := json.Unmarshal(body, &initOut); err != nil || initOut.ID == "" {
		return "", fmt.Errorf("relay returned an unreadable upload answer")
	}
	if initOut.Offset < 0 || initOut.Offset > int64(len(data)) {
		return "", fmt.Errorf("relay reported invalid upload offset %d", initOut.Offset)
	}
	if initOut.Offset >= int64(len(data)) {
		return relayUploadFinalize(ctx, &client, base, token, initOut.ID, int64(len(data)))
	}
	path, err := relayUploadSession(ctx, &client, base, token, initOut.ID, data, initOut.Offset)
	if err != nil {
		// Best-effort abandon so an aborted upload does not linger until TTL.
		_, _, _ = relayUploadRequest(context.WithoutCancel(ctx), &client, http.MethodDelete,
			base+"/v1/uploads/"+url.PathEscape(initOut.ID), token, nil, nil)
		return "", err
	}
	return path, nil
}
