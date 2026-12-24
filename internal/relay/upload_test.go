package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRelayUploadStoresOwnerOnlyFileWithSafeName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "uploads")
	srv := NewServer(Config{
		Token:     "secret-token",
		Targets:   []Target{{ID: "herdr", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"}},
		UploadDir: dir,
		UploadTTL: time.Hour,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	body := []byte("attachment-bytes")
	u := ts.URL + "/v1/uploads?target_id=herdr&name=" + url.QueryEscape(`../../evil name.png`)
	req, _ := http.NewRequest(http.MethodPost, u, bytes.NewReader(body))
	if resp, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
		}
	}

	req, _ = http.NewRequest(http.MethodPost, u, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload status = %d: %s", resp.StatusCode, data)
	}
	var out struct {
		Path string `json:"path"`
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Size != len(body) || !strings.HasPrefix(out.Path, dir+string(filepath.Separator)) {
		t.Fatalf("upload answer = %+v", out)
	}
	base := filepath.Base(out.Path)
	if base != "evil-name.png" || strings.Contains(base, "..") {
		t.Fatalf("unsafe upload name %q", base)
	}
	if st, err := os.Stat(filepath.Dir(out.Path)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("staged subdir mode err=%v", err)
	}
	got, err := os.ReadFile(out.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("stored bytes = %q", got)
	}
	if st, err := os.Stat(out.Path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode err=%v, want 0600", err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode err=%v, want 0700", err)
	}

	// UploadRelayFile is the client half and must return the same remote path.
	remote, err := UploadRelayFile(t.Context(), ts.URL, "secret-token", "herdr", "clip.png", body)
	if err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(remote)
	if err != nil || string(got) != string(body) {
		t.Fatalf("client upload stored %q err=%v", got, err)
	}
}

func TestRelayUploadRefusesWrongTargetAndOversizedFile(t *testing.T) {
	srv := NewServer(Config{
		Token: "secret-token",
		Targets: []Target{
			{ID: "herdr", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"},
			{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119"},
		},
		UploadDir:      t.TempDir(),
		UploadMaxBytes: 8,
		UploadTTL:      time.Hour,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	post := func(target string, data []byte) int {
		t.Helper()
		u := ts.URL + "/v1/uploads?target_id=" + target + "&name=a.txt"
		req, _ := http.NewRequest(http.MethodPost, u, bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer secret-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := post("unknown", []byte("x")); got != http.StatusNotFound {
		t.Errorf("unknown target = %d", got)
	}
	if got := post("hermes", []byte("x")); got != http.StatusBadRequest {
		t.Errorf("hermes target = %d, want 400", got)
	}
	if got := post("herdr", bytes.Repeat([]byte("x"), 9)); got != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized upload = %d, want 413", got)
	}
	if got := post("herdr", nil); got != http.StatusBadRequest {
		t.Errorf("empty upload = %d, want 400", got)
	}
}

func TestRelayUploadPrunesExpiredFiles(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(Config{
		Token:     "secret-token",
		Targets:   []Target{{ID: "herdr", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"}},
		UploadDir: dir,
		UploadTTL: time.Hour,
	})
	old := filepath.Join(dir, "roost-old.txt")
	fresh := filepath.Join(dir, "roost-fresh.txt")
	other := filepath.Join(dir, "notes.txt")
	for _, p := range []string{old, fresh, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{old, other} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	srv.pruneUploads()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("expired upload was kept: %v", err)
	}
	for _, p := range []string{fresh, other} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s should be kept: %v", p, err)
		}
	}
}

func uploadReq(t *testing.T, method, u string, body []byte, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestRelayResumableUploadFlowAndErrors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "uploads")
	srv := NewServer(Config{
		Token: "secret-token",
		Targets: []Target{
			{ID: "herdr", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"},
			{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119"},
		},
		UploadDir:      dir,
		UploadTTL:      time.Hour,
		UploadMaxBytes: 10,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	authed := func(method, path string, body []byte, h map[string]string) (int, []byte) {
		merged := map[string]string{"Authorization": "Bearer secret-token"}
		for k, v := range h {
			merged[k] = v
		}
		return uploadReq(t, method, ts.URL+path, body, merged)
	}
	initBody := func(name string, size int64, target string) []byte {
		b, _ := json.Marshal(map[string]any{"name": name, "size": size, "target_id": target})
		return b
	}

	// Authentication applies to every resumable endpoint.
	if code, _ := uploadReq(t, http.MethodPost, ts.URL+"/v1/uploads/init", initBody("a.txt", 4, "herdr"), nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated init = %d, want 401", code)
	}
	if code, _ := uploadReq(t, http.MethodGet, ts.URL+"/v1/uploads/nope", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d, want 401", code)
	}
	if code, _ := uploadReq(t, http.MethodPatch, ts.URL+"/v1/uploads/nope", []byte("x"), map[string]string{"X-Offset": "0"}); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PATCH = %d, want 401", code)
	}
	if code, _ := uploadReq(t, http.MethodDelete, ts.URL+"/v1/uploads/nope", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated DELETE = %d, want 401", code)
	}

	if code, _ := authed(http.MethodPost, "/v1/uploads/init", initBody("a.txt", 0, "herdr"), nil); code != http.StatusBadRequest {
		t.Errorf("zero-size init = %d, want 400", code)
	}
	if code, _ := authed(http.MethodPost, "/v1/uploads/init", initBody("a.txt", 11, "herdr"), nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized init = %d, want 413", code)
	}
	if code, _ := authed(http.MethodPost, "/v1/uploads/init", initBody("a.txt", 4, "unknown"), nil); code != http.StatusNotFound {
		t.Errorf("unknown target init = %d, want 404", code)
	}
	if code, _ := authed(http.MethodPost, "/v1/uploads/init", initBody("a.txt", 4, "hermes"), nil); code != http.StatusBadRequest {
		t.Errorf("hermes target init = %d, want 400", code)
	}

	body := []byte("abcdefgh")
	code, data := authed(http.MethodPost, "/v1/uploads/init", initBody(`../../evil name.png`, int64(len(body)), "herdr"), nil)
	if code != http.StatusCreated {
		t.Fatalf("init status = %d: %s", code, data)
	}
	var initOut struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
	}
	if err := json.Unmarshal(data, &initOut); err != nil || initOut.ID == "" || initOut.Offset != 0 {
		t.Fatalf("init answer = %s err=%v", data, err)
	}
	if code, _ := authed(http.MethodGet, "/v1/uploads/unknown-id", nil, nil); code != http.StatusNotFound {
		t.Errorf("unknown GET = %d, want 404", code)
	}
	if code, _ := authed(http.MethodPatch, "/v1/uploads/unknown-id", []byte("x"), map[string]string{"X-Offset": "0"}); code != http.StatusNotFound {
		t.Errorf("unknown PATCH = %d, want 404", code)
	}
	if code, _ := authed(http.MethodDelete, "/v1/uploads/unknown-id", nil, nil); code != http.StatusNotFound {
		t.Errorf("unknown DELETE = %d, want 404", code)
	}

	path := "/v1/uploads/" + initOut.ID
	offsetHeader := func(n int) map[string]string { return map[string]string{"X-Offset": strconv.Itoa(n)} }

	if code, _ := authed(http.MethodPatch, path, body[:4], nil); code != http.StatusBadRequest {
		t.Errorf("missing X-Offset = %d, want 400", code)
	}
	if code, _ := authed(http.MethodPatch, path, body[:4], map[string]string{"X-Offset": "-1"}); code != http.StatusBadRequest {
		t.Errorf("negative X-Offset = %d, want 400", code)
	}
	if code, _ := authed(http.MethodPatch, path, []byte("123456789"), offsetHeader(0)); code != http.StatusBadRequest {
		t.Errorf("chunk beyond declared size = %d, want 400", code)
	}
	if code, data := authed(http.MethodGet, path, nil, nil); code != http.StatusOK {
		t.Errorf("status after rejected chunk = %d: %s", code, data)
	} else {
		var st struct {
			Offset int64 `json:"offset"`
			Size   int64 `json:"size"`
			Done   bool  `json:"done"`
		}
		if err := json.Unmarshal(data, &st); err != nil || st.Offset != 0 || st.Size != 8 || st.Done {
			t.Fatalf("initial status = %s", data)
		}
	}

	if code, data := authed(http.MethodPatch, path, body[:4], offsetHeader(0)); code != http.StatusOK {
		t.Fatalf("first chunk = %d: %s", code, data)
	}
	// Duplicate append at a stale offset is rejected with the current offset.
	if code, data := authed(http.MethodPatch, path, body[:4], offsetHeader(0)); code != http.StatusConflict {
		t.Fatalf("stale offset = %d: %s, want 409", code, data)
	} else {
		var conflict struct {
			Offset int64 `json:"offset"`
		}
		if err := json.Unmarshal(data, &conflict); err != nil || conflict.Offset != 4 {
			t.Fatalf("conflict body = %s", data)
		}
	}
	// Wrong gap offset is also 409 with the current offset.
	if code, data := authed(http.MethodPatch, path, body[6:], offsetHeader(6)); code != http.StatusConflict {
		t.Fatalf("gap offset = %d: %s, want 409", code, data)
	}

	code, data = authed(http.MethodPatch, path, body[4:], offsetHeader(4))
	if code != http.StatusCreated {
		t.Fatalf("final chunk = %d: %s", code, data)
	}
	var out struct {
		Path string `json:"path"`
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.Size != len(body) || out.Name != "evil-name.png" {
		t.Fatalf("final answer = %s err=%v", data, err)
	}
	if !strings.HasPrefix(out.Path, dir+string(filepath.Separator)) || !strings.HasSuffix(out.Path, "evil-name.png") {
		t.Fatalf("unsafe staged path %q", out.Path)
	}
	if st, err := os.Stat(filepath.Dir(out.Path)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("staged dir mode err=%v", err)
	}
	if st, err := os.Stat(out.Path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("staged file mode err=%v", err)
	}
	got, err := os.ReadFile(out.Path)
	if err != nil || string(got) != string(body) {
		t.Fatalf("stored bytes = %q err=%v", got, err)
	}

	// Repeating the final request after completion is idempotent.
	if code, data := authed(http.MethodPatch, path, nil, offsetHeader(len(body))); code != http.StatusCreated {
		t.Fatalf("completed retry = %d: %s", code, data)
	} else if err := json.Unmarshal(data, &out); err != nil || out.Path == "" {
		t.Fatalf("completed retry answer = %s", data)
	}
	// A stale duplicate write after completion returns 409 and changes nothing.
	if code, _ := authed(http.MethodPatch, path, body[:4], offsetHeader(0)); code != http.StatusConflict {
		t.Fatalf("stale write after completion = %d, want 409", code)
	}
	if got, _ := os.ReadFile(out.Path); string(got) != string(body) {
		t.Fatalf("bytes corrupted after duplicate = %q", got)
	}
	if code, data := authed(http.MethodGet, path, nil, nil); code != http.StatusOK {
		t.Fatalf("final status = %d: %s", code, data)
	} else {
		var st struct {
			Offset int64 `json:"offset"`
			Size   int64 `json:"size"`
			Done   bool  `json:"done"`
		}
		if err := json.Unmarshal(data, &st); err != nil || st.Offset != 8 || st.Size != 8 || !st.Done {
			t.Fatalf("final status body = %s", data)
		}
	}

	// DELETE abandons a partial upload and removes its staged directory.
	code, data = authed(http.MethodPost, "/v1/uploads/init", initBody("b.txt", 4, "herdr"), nil)
	if code != http.StatusCreated {
		t.Fatalf("second init = %d: %s", code, data)
	}
	initOut = struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
	}{}
	if err := json.Unmarshal(data, &initOut); err != nil {
		t.Fatal(err)
	}
	path2 := "/v1/uploads/" + initOut.ID
	if code, data := authed(http.MethodPatch, path2, []byte("ab"), offsetHeader(0)); code != http.StatusOK {
		t.Fatalf("second upload chunk = %d: %s", code, data)
	}
	if code, _ := authed(http.MethodDelete, path2, nil, nil); code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want 204", code)
	}
	if code, _ := authed(http.MethodGet, path2, nil, nil); code != http.StatusNotFound {
		t.Fatalf("GET after DELETE = %d, want 404", code)
	}
}

func TestRelayResumableUploadExpires(t *testing.T) {
	srv := NewServer(Config{
		Token:     "secret-token",
		Targets:   []Target{{ID: "herdr", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"}},
		UploadDir: t.TempDir(),
		UploadTTL: 25 * time.Millisecond,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	auth := map[string]string{"Authorization": "Bearer secret-token"}
	initReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/uploads/init",
		bytes.NewReader([]byte(`{"name":"a.txt","size":4,"target_id":"herdr"}`)))
	initReq.Header.Set("Authorization", "Bearer secret-token")
	resp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	var initOut struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&initOut); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || initOut.ID == "" {
		t.Fatalf("init = %d %+v", resp.StatusCode, initOut)
	}
	time.Sleep(60 * time.Millisecond)
	if code, _ := uploadReq(t, http.MethodGet, ts.URL+"/v1/uploads/"+initOut.ID, nil, auth); code != http.StatusNotFound {
		t.Errorf("expired GET = %d, want 404", code)
	}
	if code, _ := uploadReq(t, http.MethodPatch, ts.URL+"/v1/uploads/"+initOut.ID, []byte("abcd"),
		map[string]string{"Authorization": "Bearer secret-token", "X-Offset": "0"}); code != http.StatusNotFound {
		t.Errorf("expired PATCH = %d, want 404", code)
	}
}

type fakeChunkRelay struct {
	mu          sync.Mutex
	id          string
	name        string
	stored      []byte
	size        int
	expectedOff int
	initOffset  int
	legacy      []byte
	patches     int
	gets        int
	deletes     int
	dropFirst   bool
	dropDone    bool
	failFirst   bool
	initStatus  int
	path        string
	onFirst     func()
}

func (f *fakeChunkRelay) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/uploads" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.legacy = append([]byte(nil), b...)
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"path": "/fake/legacy", "name": "a", "size": len(b)})
		case r.URL.Path == "/v1/uploads/init" && r.Method == http.MethodPost:
			f.mu.Lock()
			status := f.initStatus
			f.mu.Unlock()
			if status != 0 {
				http.Error(w, "no init", status)
				return
			}
			var in struct {
				Name string `json:"name"`
				Size int    `json:"size"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				http.Error(w, "bad init", http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			if f.id == "" {
				f.id = "u1"
			}
			f.name = in.Name
			f.size = in.Size
			if f.path == "" {
				f.path = "/fake/staged.png"
			}
			f.expectedOff = f.initOffset
			offset := f.initOffset
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": f.id, "offset": offset})
		case strings.HasPrefix(r.URL.Path, "/v1/uploads/") && r.Method == http.MethodPatch:
			chunk, _ := io.ReadAll(r.Body)
			off, err := strconv.Atoi(r.Header.Get("X-Offset"))
			if err != nil {
				http.Error(w, "bad offset", http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			f.patches++
			first := f.patches == 1
			if first && f.onFirst != nil {
				f.onFirst()
			}
			if first && f.failFirst {
				f.mu.Unlock()
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			if first && f.dropFirst {
				if off == len(f.stored) {
					f.stored = append(f.stored, chunk...)
					f.expectedOff = len(f.stored)
				}
				f.mu.Unlock()
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						conn.Close()
					}
				}
				return
			}
			if off != f.expectedOff {
				cur := f.expectedOff
				f.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"offset": cur})
				return
			}
			f.stored = append(f.stored, chunk...)
			f.expectedOff = len(f.stored)
			done := len(f.stored) >= f.size
			size := f.size
			path := f.path
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if done && len(chunk) > 0 {
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{"path": path, "name": "a", "size": size})
				return
			}
			if done {
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{"path": path, "name": "a", "size": size})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"offset": len(f.stored)})
		case strings.HasPrefix(r.URL.Path, "/v1/uploads/") && r.Method == http.MethodGet:
			f.mu.Lock()
			f.gets++
			off := len(f.stored)
			size := f.size
			done := size > 0 && off >= size
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"offset": off, "size": size, "done": done})
		case strings.HasPrefix(r.URL.Path, "/v1/uploads/") && r.Method == http.MethodDelete:
			f.mu.Lock()
			f.deletes++
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, fmt.Sprintf("unexpected %s %s", r.Method, r.URL.Path), http.StatusNotFound)
		}
	})
}

func TestUploadRelayFileResumesAfterDroppedResponse(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefg"), (2<<20)/7+1)
	fake := &fakeChunkRelay{dropFirst: true}
	ts := httptest.NewServer(fake.handler(t))
	defer ts.Close()
	path, err := UploadRelayFile(t.Context(), ts.URL, "", "herdr", "photo.png", data)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/fake/staged.png" {
		t.Fatalf("path = %q", path)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !bytes.Equal(fake.stored, data) {
		t.Fatalf("stored %d bytes, want %d", len(fake.stored), len(data))
	}
	if fake.gets == 0 {
		t.Fatalf("client did not GET server offset after network failure")
	}
	if fake.patches < 3 {
		t.Fatalf("patches = %d, want >= 3", fake.patches)
	}
}

func TestUploadRelayFileStartsFromServerOffset(t *testing.T) {
	first := bytes.Repeat([]byte("z"), 1<<20)
	data := append(append([]byte(nil), first...), bytes.Repeat([]byte("y"), 512<<10)...)
	fake := &fakeChunkRelay{
		stored:     append([]byte(nil), first...),
		initOffset: len(first),
		path:       "/fake/resumed.png",
		size:       len(data),
	}
	ts := httptest.NewServer(fake.handler(t))
	defer ts.Close()
	path, err := UploadRelayFile(t.Context(), ts.URL, "", "herdr", "photo.png", data)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/fake/resumed.png" {
		t.Fatalf("path = %q", path)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !bytes.Equal(fake.stored, data) {
		t.Fatalf("stored %d bytes, want %d", len(fake.stored), len(data))
	}
	if fake.patches != 1 {
		t.Fatalf("patches = %d, want 1 (only the remaining half chunk)", fake.patches)
	}
}

func TestUploadRelayFileAlignsOnConflict(t *testing.T) {
	data := bytes.Repeat([]byte("q"), (1<<20)+100)
	fake := &fakeChunkRelay{initOffset: 0, path: "/fake/conflict.png"}
	// Simulate a server that already holds the first chunk despite answering
	// init with offset 0: its first PATCH returns 409 with the real offset.
	base := fake.handler(t)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/uploads/") && r.Method == http.MethodPatch {
			fake.mu.Lock()
			first := fake.patches == 0
			if first {
				firstChunk := (1 << 20)
				fake.stored = append([]byte(nil), data[:firstChunk]...)
				fake.expectedOff = firstChunk
				fake.size = len(data)
				fake.patches++
				fake.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"offset": firstChunk})
				return
			}
			fake.mu.Unlock()
		}
		base.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(h)
	defer ts.Close()
	path, err := UploadRelayFile(t.Context(), ts.URL, "", "herdr", "photo.png", data)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/fake/conflict.png" {
		t.Fatalf("path = %q", path)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !bytes.Equal(fake.stored, data) {
		t.Fatalf("stored %d bytes, want %d", len(fake.stored), len(data))
	}
}

func TestUploadRelayFileFallsBackToLegacyUpload(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			data := []byte("legacy-bytes")
			fake := &fakeChunkRelay{initStatus: status}
			ts := httptest.NewServer(fake.handler(t))
			defer ts.Close()
			path, err := UploadRelayFile(t.Context(), ts.URL, "", "herdr", "a.txt", data)
			if err != nil {
				t.Fatal(err)
			}
			if path != "/fake/legacy" {
				t.Fatalf("path = %q", path)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if !bytes.Equal(fake.legacy, data) {
				t.Fatalf("legacy upload body = %q", fake.legacy)
			}
		})
	}
}

func TestUploadRelayFileCancellationStopsRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &fakeChunkRelay{failFirst: true, onFirst: cancel}
	ts := httptest.NewServer(fake.handler(t))
	defer ts.Close()
	start := time.Now()
	_, err := UploadRelayFile(ctx, ts.URL, "", "herdr", "a.txt", bytes.Repeat([]byte("x"), 2<<20))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("cancel took too long: %v", time.Since(start))
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.patches != 1 {
		t.Fatalf("patches after cancel = %d, want 1", fake.patches)
	}
}
