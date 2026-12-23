package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
