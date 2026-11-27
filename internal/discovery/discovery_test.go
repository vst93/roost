package discovery

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestNormalizeLocalOnly(t *testing.T) {
	for _, addr := range []string{"http://192.168.1.1:9119", "http://example.com", "http://127.0.0.1@external.test", "http://secret@127.0.0.1", "http://127.0.0.1?q=secret", "file:///tmp/service", "http://localhost.evil"} {
		if _, ok := Normalize(Endpoint{core.KindHermes, addr}); ok {
			t.Errorf("accepted %q", addr)
		}
	}
	a := Key(Endpoint{core.KindHermes, "http://localhost:9119/"})
	b := Key(Endpoint{core.KindHermes, "http://127.0.0.1:9119"})
	if a == "" || a != b {
		t.Fatal("literal loopback alias not normalized")
	}
	if Key(Endpoint{core.KindHerdrTUI, "relative.sock"}) != "" {
		t.Fatal("accepted relative socket")
	}
	if Key(Endpoint{core.KindCodex, "/tmp/history"}) != "" {
		t.Fatal("history is not runtime discovery")
	}
}

func TestScanReadOnlyDeduplicatedAndNoRedirect(t *testing.T) {
	var hits, redirected atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer foreign.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/api/health") || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected discovery request %s %s", r.Method, r.URL)
		}
		switch strings.Split(r.URL.Path, "/")[1] {
		case "auth":
			w.WriteHeader(401)
		case "denied":
			w.WriteHeader(403)
		case "redirect":
			http.Redirect(w, r, foreign.URL, 302)
		case "unknown":
			w.Write([]byte(`{"message":"ISOLATED_PRIVATE_BODY"}`))
		default:
			json.NewEncoder(w).Encode(map[string]bool{"ok": true, "auth_required": strings.HasPrefix(r.URL.Path, "/required/")})
		}
	}))
	defer srv.Close()
	var endpoints []Endpoint
	for _, path := range []string{"", "", "/auth", "/denied", "/redirect", "/unknown", "/required"} {
		endpoints = append(endpoints, Endpoint{core.KindHermes, srv.URL + path})
	}
	got := Scan(t.Context(), endpoints)
	want := []State{Reachable, AuthRequired, Denied, Unrecognized, Unrecognized, AuthRequired}
	if len(got) != len(want) {
		t.Fatalf("results %v", got)
	}
	for i, r := range got {
		if r.State != want[i] {
			t.Errorf("%d: %s", i, r.State)
		}
	}
	if hits.Load() != 6 || redirected.Load() != 0 {
		t.Fatalf("requests=%d redirected=%d", hits.Load(), redirected.Load())
	}
}

func TestScanCancelTimeoutAndCap(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); <-r.Context().Done() }))
	defer srv.Close()
	e := Endpoint{core.KindHermes, srv.URL}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := Scan(ctx, []Endpoint{e}); len(got) != 0 || hits.Load() != 0 {
		t.Fatal("canceled pass made requests")
	}
	start := time.Now()
	got := Scan(t.Context(), []Endpoint{e})
	if len(got) != 1 || got[0].State != Unavailable || time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("unbounded timeout: %v after %v", got, time.Since(start))
	}
	ctx, cancel = context.WithCancel(t.Context())
	ch := make(chan []Result, 1)
	go func() { ch <- Scan(ctx, []Endpoint{e}) }()
	deadline := time.Now().Add(time.Second)
	for hits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-ch:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("cancel did not stop request")
	}
	endpoints := make([]Endpoint, MaxEndpoints+1)
	for i := range endpoints {
		endpoints[i] = Endpoint{core.KindHerdrTUI, filepath.Join(t.TempDir(), "absent.sock")}
	}
	if got := Scan(t.Context(), endpoints); len(got) != MaxEndpoints {
		t.Fatal("candidate cap", len(got))
	}
}

func TestSocketPresenceNoPayloadAndReappearance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr.sock")
	e := Endpoint{core.KindHerdrTUI, path}
	check := func(want State) {
		t.Helper()
		r := Scan(t.Context(), []Endpoint{e})
		if len(r) != 1 || r[0].State != want {
			t.Fatalf("%v want %s", r, want)
		}
	}
	check(Unavailable)
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	payload := make(chan int, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(time.Second))
		b := make([]byte, 32)
		n, _ := c.Read(b)
		payload <- n
	}()
	check(Reachable)
	select {
	case n := <-payload:
		if n != 0 {
			t.Fatal("discovery sent payload")
		}
	case <-time.After(time.Second):
		t.Fatal("socket was not closed")
	}
	listener.Close()
	check(Unavailable)
	if err := os.WriteFile(path, []byte("not a socket"), 0600); err != nil {
		t.Fatal(err)
	}
	check(Unavailable)
}

func TestDefaultsOnlyKnownEnvironmentPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(dir, "tui.sock"))
	t.Setenv("HC_SOCKET", filepath.Join(dir, "core.sock"))
	got := Defaults()
	if len(got) != 3 || got[1].Addr != filepath.Join(dir, "tui.sock") || got[2].Addr != filepath.Join(dir, "core.sock") {
		t.Fatal(got)
	}
	// Inspect candidate construction only: never scan the production default.
}
