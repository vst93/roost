package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// startFakeHerdrRPC serves herdr's one-request-per-connection API socket. The
// handler gets the decoded request id and method and returns the raw answer
// line, or a list of lines for a streaming method.
func startFakeHerdrRPC(t *testing.T, delay time.Duration, stream func(write func([]byte))) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "herdr.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				rd := bufio.NewReaderSize(nc, 64<<10)
				line, err := rd.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				_ = json.Unmarshal(line, &req)
				if req.Method == "events.subscribe" {
					stream(func(b []byte) { _, _ = nc.Write(b) })
					return
				}
				if delay > 0 {
					time.Sleep(delay)
				}
				answer, _ := json.Marshal(map[string]any{
					"id":     req.ID,
					"result": map[string]any{"echo": req.Method},
				})
				_, _ = nc.Write(append(answer, '\n'))
			}(nc)
		}
	}()
	return sock
}

func readRPCLine(t *testing.T, conn net.Conn, rd *bufio.Reader) map[string]any {
	t.Helper()
	line, err := rd.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read answer: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(line, &out); err != nil {
		t.Fatalf("answer %q: %v", line, err)
	}
	return out
}

// One source uses one persistent relay WebSocket: sequential calls reuse it
// and concurrent reads overlap over the same link instead of opening several
// HTTP connections.
func TestRelayRPCStreamReusesOneLinkForConcurrentReads(t *testing.T) {
	sock := startFakeHerdrRPC(t, 80*time.Millisecond, nil)
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}}})
	var upgrades, httpCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/rpc-stream":
			upgrades.Add(1)
		case "/v1/rpc":
			httpCalls.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()

	var wg sync.WaitGroup
	errs := make(chan string, 2)
	ask := func(c net.Conn, id, method string) {
		defer wg.Done()
		if _, err := c.Write([]byte(`{"id":"` + id + `","method":"` + method + `","params":{}}` + "\n")); err != nil {
			errs <- err.Error()
			return
		}
		got := readRPCLine(t, c, bufio.NewReader(c))
		if got["id"] != id {
			errs <- "wrong id"
			return
		}
		result, _ := got["result"].(map[string]any)
		if result["echo"] != method {
			errs <- "wrong echo"
		}
	}
	wg.Add(2)
	go ask(c1, "r1", "pane.read")
	go ask(c2, "r2", "pane.list")
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
	// A second request on c1 reuses the same persistent link.
	if _, err := c1.Write([]byte(`{"id":"r3","method":"pane.layout","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	got := readRPCLine(t, c1, bufio.NewReader(c1))
	if got["id"] != "r3" {
		t.Fatalf("reused conn answer = %+v", got)
	}
	if upgrades.Load() != 1 || httpCalls.Load() != 0 {
		t.Fatalf("relay stream upgrades=%d http=%d, want 1 stream and 0 HTTP RPCs", upgrades.Load(), httpCalls.Load())
	}
}

// events.subscribe is a streaming method: it gets its own raw tunnel so
// subscription events arrive over the relay instead of being stuck after the
// first line.
func TestRelayRPCStreamTunnelsStreamingMethodsRaw(t *testing.T) {
	sock := startFakeHerdrRPC(t, 0, func(write func([]byte)) {
		write([]byte(`{"id":"sub","result":{"type":"subscription_started"}}` + "\n"))
		time.Sleep(30 * time.Millisecond)
		write([]byte(`{"event":"pane.updated","data":{"pane_id":"w1:p1"}}` + "\n"))
		<-time.After(2 * time.Second)
	})
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}}})
	var rawRequests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/rpc-stream" && r.URL.Query().Get("mode") == "raw" {
			rawRequests.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(`{"id":"sub","method":"events.subscribe","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReader(conn)
	ack := readRPCLine(t, conn, rd)
	if ack["id"] != "sub" {
		t.Fatalf("subscription ack = %+v", ack)
	}
	line, err := rd.ReadBytes('\n')
	if err != nil {
		t.Fatalf("subscription event: %v", err)
	}
	if !strings.Contains(string(line), `"pane.updated"`) {
		t.Fatalf("subscription event = %q", line)
	}
	if rawRequests.Load() != 1 {
		t.Fatalf("raw tunnel opens = %d, want 1", rawRequests.Load())
	}
}

// A resume probe keeps a healthy multiplexed link alive instead of forcing a
// new WebSocket handshake before the refresh.
func TestValidateRPCStreamsKeepsAHealthyLink(t *testing.T) {
	sock := startFakeHerdrRPC(t, 0, nil)
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}}})
	var upgrades atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/rpc-stream" {
			upgrades.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	ValidateRPCStreams(ctx, 500*time.Millisecond)
	c2, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if _, err := c2.Write([]byte(`{"id":"r1","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	got := readRPCLine(t, c2, bufio.NewReader(c2))
	if got["id"] != "r1" {
		t.Fatalf("answer after probe = %+v", got)
	}
	if upgrades.Load() != 1 {
		t.Fatalf("relay stream upgrades = %d after healthy probe, want 1", upgrades.Load())
	}
}

// An older relay without /v1/rpc-stream still works through /v1/rpc.
func TestRelayRPCStreamFallsBackToHTTPWhenUnsupported(t *testing.T) {
	sock := startFakeHerdrRPC(t, 0, nil)
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}}})
	var httpCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/rpc-stream" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/v1/rpc" {
			httpCalls.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(`{"id":"r1","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	got := readRPCLine(t, conn, bufio.NewReader(conn))
	if got["id"] != "r1" {
		t.Fatalf("fallback answer = %+v", got)
	}
	if httpCalls.Load() != 1 {
		t.Fatalf("HTTP RPC calls = %d, want 1", httpCalls.Load())
	}
}

// A request that times out on a multiplexed link closes the link so the next
// attempt dials a fresh one instead of waiting on the same silent socket. This
// is what a laptop waking from sleep against a black-holed connection looks
// like.
func TestRelayRPCStreamDropsALinkAfterATimeout(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	defer close(release)
	sock := filepath.Join(t.TempDir(), "herdr.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				rd := bufio.NewReaderSize(nc, 64<<10)
				line, err := rd.ReadBytes('\n')
				if err != nil {
					return
				}
				if calls.Add(1) == 1 {
					select {
					case <-release:
					case <-time.After(2 * time.Second):
					}
					return
				}
				var req struct {
					ID json.RawMessage `json:"id"`
				}
				_ = json.Unmarshal(line, &req)
				answer, _ := json.Marshal(map[string]any{
					"id":     req.ID,
					"result": map[string]any{"echo": "pane.list"},
				})
				_, _ = nc.Write(append(answer, '\n'))
			}(nc)
		}
	}()
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}}})
	var upgrades atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/rpc-stream" {
			upgrades.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Write([]byte(`{"id":"r1","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = first.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	buf := make([]byte, 64)
	if _, err := first.Read(buf); err == nil {
		t.Fatal("silent backend answered the request")
	}
	first.Close()

	second, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := second.Write([]byte(`{"id":"r2","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	got := readRPCLine(t, second, bufio.NewReader(second))
	if got["id"] != "r2" {
		t.Fatalf("fresh link answer = %+v", got)
	}
	if upgrades.Load() < 2 {
		t.Fatalf("relay stream upgrades = %d, want a fresh link after the timeout", upgrades.Load())
	}
}
