package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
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

// startFakeMuxRPCServer is a minimal /v1/rpc-stream peer: it keeps reading so
// WebSocket pings are answered, and answers each JSON line after the delay
// chosen for its method.
func startFakeMuxRPCServer(t *testing.T, delayFor func(method string) time.Duration) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var upgrades atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/rpc-stream" {
			http.NotFound(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		upgrades.Add(1)
		defer ws.CloseNow()
		var writeMu sync.Mutex
		write := func(line []byte) {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = ws.Write(r.Context(), websocket.MessageBinary, line)
		}
		for {
			_, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			for _, line := range bytes.Split(data, []byte("\n")) {
				line = bytes.TrimSpace(line)
				if len(line) == 0 {
					continue
				}
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(line, &req) != nil {
					continue
				}
				id := append(json.RawMessage(nil), req.ID...)
				method := req.Method
				go func() {
					if d := delayFor(method); d > 0 {
						time.Sleep(d)
					}
					answer, _ := json.Marshal(map[string]any{
						"id":     id,
						"result": map[string]any{"echo": method},
					})
					write(append(answer, '\n'))
				}()
			}
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &upgrades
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

// A slow request on a live multiplexed link only fails itself: the pong from
// the liveness probe keeps the WebSocket, its other pending request and later
// calls working. The late answer for the abandoned request is dropped.
func TestRelayRPCStreamRequestTimeoutKeepsLiveLink(t *testing.T) {
	ts, upgrades := startFakeMuxRPCServer(t, func(method string) time.Duration {
		switch method {
		case "slow":
			return 300 * time.Millisecond
		case "medium":
			return 200 * time.Millisecond
		}
		return 0
	})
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

	if _, err := c1.Write([]byte(`{"id":"slow-1","method":"slow","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Write([]byte(`{"id":"medium-1","method":"medium","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = c1.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	start := time.Now()
	if _, err := c1.Read(make([]byte, 4096)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("slow request read = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("live link probe held the timed-out request for %v", elapsed)
	}

	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	if got := readRPCLine(t, c2, bufio.NewReader(c2)); got["id"] != "medium-1" {
		t.Fatalf("concurrent request across timeout = %+v, want medium-1", got)
	}
	_ = c1.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c1.Write([]byte(`{"id":"after-1","method":"fast","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if got := readRPCLine(t, c1, bufio.NewReader(c1)); got["id"] != "after-1" {
		t.Fatalf("new request after timeout = %+v, want after-1", got)
	}
	time.Sleep(350 * time.Millisecond)
	if _, err := c1.Write([]byte(`{"id":"after-2","method":"fast","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if got := readRPCLine(t, c1, bufio.NewReader(c1)); got["id"] != "after-2" {
		t.Fatalf("request after late answer = %+v, want after-2", got)
	}
	if upgrades.Load() != 1 {
		t.Fatalf("relay stream upgrades = %d after a live probe, want the original link", upgrades.Load())
	}
}

// A late answer for an abandoned id is discarded silently and does not
// pollute another request waiting on the same link.
func TestRelayRPCStreamDropsLateAnswerForAbandonedID(t *testing.T) {
	ts, upgrades := startFakeMuxRPCServer(t, func(method string) time.Duration {
		switch method {
		case "gone":
			return 180 * time.Millisecond
		case "live":
			return 260 * time.Millisecond
		}
		return 0
	})
	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if _, err := c.Write([]byte(`{"id":"gone","method":"gone","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, err := c.Read(make([]byte, 4096)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("abandoned request read = %v, want deadline exceeded", err)
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write([]byte(`{"id":"live","method":"live","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	got := readRPCLine(t, c, bufio.NewReader(c))
	if got["id"] != "live" {
		t.Fatalf("answer after late reply = %+v, want live", got)
	}
	result, _ := got["result"].(map[string]any)
	if result["echo"] != "live" {
		t.Fatalf("answer payload = %+v", got)
	}
	m := liveRelayMux(ts.URL, "secret-token", "herdr-tui")
	if m == nil || !m.alive() {
		t.Fatal("live link failed after discarding a late answer")
	}
	m.mu.Lock()
	pending := len(m.pending)
	m.mu.Unlock()
	if pending != 0 {
		t.Fatalf("pending entries leaked: %d", pending)
	}
	if upgrades.Load() != 1 {
		t.Fatalf("relay stream upgrades = %d, want 1", upgrades.Load())
	}
}

// A truly dead link fails the whole multiplexer: the timed-out request still
// reports its deadline, the other pending request fails too, and the next dial
// opens a fresh WebSocket.
func TestRelayRPCStreamDeadLinkFailsWholeLink(t *testing.T) {
	prevProbe := rpcMuxProbeTimeout
	rpcMuxProbeTimeout = 150 * time.Millisecond
	defer func() { rpcMuxProbeTimeout = prevProbe }()

	done := make(chan struct{})
	var upgrades atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/rpc-stream" {
			http.NotFound(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		upgrades.Add(1)
		defer ws.CloseNow()
		<-done
	}))
	defer ts.Close()
	defer close(done)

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

	if _, err := c1.Write([]byte(`{"id":"dead-1","method":"slow","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Write([]byte(`{"id":"dead-2","method":"other","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = c1.SetReadDeadline(time.Now().Add(60 * time.Millisecond))
	start := time.Now()
	if _, err := c1.Read(make([]byte, 4096)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("timed-out request on dead link = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("probe held the dead-link timeout for %v", elapsed)
	}
	_ = c2.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c2.Read(make([]byte, 4096)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("other pending request on dead link = %v, want unexpected EOF", err)
	}
	if liveRelayMux(ts.URL, "secret-token", "herdr-tui") != nil {
		t.Fatal("dead multiplexed link is still tracked as alive")
	}

	c3, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	if upgrades.Load() != 2 {
		t.Fatalf("relay stream upgrades = %d, want a fresh link after dead probe", upgrades.Load())
	}
}
