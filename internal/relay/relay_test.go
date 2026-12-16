package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRelayRequiresAuthAndProxiesRPC(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "herdr.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				line, err := bufio.NewReader(nc).ReadBytes('\n')
				if err != nil {
					return
				}
				var req map[string]any
				_ = json.Unmarshal(line, &req)
				_ = json.NewEncoder(nc).Encode(map[string]any{
					"id":     req["id"],
					"result": map[string]any{"echo": req["method"]},
				})
			}(c)
		}
	}()

	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated request must be rejected.
	resp, err := http.Get(ts.URL + "/v1/targets")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	// Authenticated RPC over DialRPCStream round-trips JSON-RPC lines.
	conn, err := DialRPCStream(context.Background(), ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(`{"id":"1","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID     string            `json:"id"`
		Result map[string]string `json:"result"`
	}
	if err := json.Unmarshal(line, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID != "1" || out.Result["echo"] != "pane.list" {
		t.Fatalf("unexpected rpc response: %+v", out)
	}
}

func TestRelayBinaryStreamProxiesHerdrClientSocket(t *testing.T) {
	dir := t.TempDir()
	apiSocket := filepath.Join(dir, "herdr.sock")
	clientSocket := filepath.Join(dir, "herdr-client.sock")
	ln, err := net.Listen("unix", clientSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		msg := make([]byte, 4)
		if _, err := io.ReadFull(conn, msg); err != nil {
			return
		}
		_, _ = conn.Write([]byte("pong"))
	}()

	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: apiSocket}}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := DialBinaryStream(ctx, ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "pong" {
		t.Fatalf("binary stream response = %q, want pong", got)
	}
}

func TestRelayRefusesStartWithoutToken(t *testing.T) {
	srv := NewServer(Config{ListenAddr: "127.0.0.1:0"})
	if err := srv.Start(context.Background()); err == nil {
		t.Fatal("expected error starting relay without token")
	}
}

// A tunnel whose peer stops answering must be closed, not waited on. The fake
// relay here accepts the upgrade and then never reads, so it never answers a
// ping — which is what a suspended host or a dropped NAT entry looks like from
// this side.
func TestRelayStreamEndsWhenThePeerStopsAnswering(t *testing.T) {
	prevInterval, prevTimeout := streamPingInterval, streamPingTimeout
	streamPingInterval, streamPingTimeout = 40*time.Millisecond, 40*time.Millisecond
	defer func() { streamPingInterval, streamPingTimeout = prevInterval, prevTimeout }()

	release := make(chan struct{})
	defer close(release)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		// Accepted, connected, and silent: no Read, so no pong.
		<-release
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := DialBinaryStream(ctx, ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	done := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case <-done:
		// Any error is the point: the read returned instead of hanging.
	case <-time.After(5 * time.Second):
		t.Fatal("a silent peer kept the reader blocked; the keepalive never closed the stream")
	}
}

// The ping loop itself: a peer that answers keeps the stream, one that does not
// ends it.
func TestPingStreamClosesOnlyASilentPeer(t *testing.T) {
	prevInterval, prevTimeout := streamPingInterval, streamPingTimeout
	streamPingInterval, streamPingTimeout = 40*time.Millisecond, 40*time.Millisecond
	defer func() { streamPingInterval, streamPingTimeout = prevInterval, prevTimeout }()

	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		<-r.Context().Done()
	}))
	defer silent.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(silent.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	dead := make(chan struct{})
	pingStream(ctx, ws, streamPingInterval, streamPingTimeout, func() { close(dead) })
	select {
	case <-dead:
	case <-time.After(3 * time.Second):
		t.Fatal("a peer that never answers a ping was never reported dead")
	}
}

// A relay with several Hermes targets is explicit about which one a request
// reaches, and a target update takes effect without restarting the listener.
func TestRelayHermesTargetSelectionAndUpdate(t *testing.T) {
	backend := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body + " " + r.URL.Path))
		}))
	}
	a, b := backend("A"), backend("B")
	defer a.Close()
	defer b.Close()
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{
		{ID: "a", Kind: "hermes", Addr: a.URL},
		{ID: "b", Kind: "hermes", Addr: b.URL},
	}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	get := func(path string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if code, _ := get("/v1/hermes/api/sessions"); code != http.StatusConflict {
		t.Fatalf("ambiguous Hermes proxy status = %d, want 409", code)
	}
	if code, body := get("/v1/hermes-target/a/api/sessions"); code != http.StatusOK || body != "A /api/sessions" {
		t.Fatalf("target a = %d %q", code, body)
	}
	if code, body := get("/v1/hermes-target/b/api/sessions"); code != http.StatusOK || body != "B /api/sessions" {
		t.Fatalf("target b = %d %q", code, body)
	}
	srv.SetTargets([]Target{{ID: "b", Kind: "hermes", Addr: b.URL}})
	if code, body := get("/v1/hermes/api/sessions"); code != http.StatusOK || body != "B /api/sessions" {
		t.Fatalf("single target after update = %d %q", code, body)
	}
}
