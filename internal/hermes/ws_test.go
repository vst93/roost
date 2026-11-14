package hermes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// testServer is an httptest server that cleans itself up with the test.
type testServer struct{ *httptest.Server }

func newTestServer(t *testing.T, h http.HandlerFunc) *testServer {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &testServer{s}
}

// gwConn is the test's side of one WebSocket connection: a tiny scriptable
// Hermes gateway. Everything it sends is a plain JSON object, exactly as the
// real service frames it (docs/M7-H1.md §2).
type gwConn struct {
	t  *testing.T
	ws *websocket.Conn
}

func (c *gwConn) send(v any) {
	c.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		c.t.Fatalf("marshal frame: %v", err)
	}
	if err := c.ws.Write(context.Background(), websocket.MessageText, raw); err != nil {
		// A closed socket is a normal end of script in the reconnect test.
		return
	}
}

// read returns the next client frame, or nil when the client hung up.
func (c *gwConn) read() map[string]any {
	c.t.Helper()
	_, data, err := c.ws.Read(context.Background())
	if err != nil {
		return nil
	}
	var f map[string]any
	if err := json.Unmarshal(data, &f); err != nil {
		c.t.Fatalf("client sent invalid JSON %q: %v", data, err)
	}
	return f
}

// readUntil reads frames until one names method (skipping pings).
func (c *gwConn) readUntil(method string) map[string]any {
	c.t.Helper()
	for {
		f := c.read()
		if f == nil {
			c.t.Fatalf("connection closed while waiting for %s", method)
		}
		if f["method"] == "gateway.ping" {
			c.reply(f, map[string]any{"ok": true})
			continue
		}
		if f["method"] == method {
			return f
		}
	}
}

func (c *gwConn) reply(req map[string]any, result any) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
}

func (c *gwConn) ready(epoch string) {
	c.send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "event",
		"params": map[string]any{
			"type":    "gateway.ready",
			"payload": map[string]any{"heartbeat": true, "replay_epoch": epoch, "change_events": true},
		},
	})
}

func (c *gwConn) event(typ, sessionID string, seq int, payload any) {
	c.send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "event",
		"params": map[string]any{
			"type":       typ,
			"session_id": sessionID,
			"seq":        seq,
			"payload":    payload,
		},
	})
}

// gwServer is a scriptable stand-in for `hermes serve`'s /api/ws. Each
// connection runs script(conn, index) on its own goroutine.
type gwServer struct {
	t      *testing.T
	srv    *testServer
	epoch  string
	mu     sync.Mutex
	conns  int
	script func(c *gwConn, n int)
}

func newGWServer(t *testing.T, script func(c *gwConn, n int)) *gwServer {
	t.Helper()
	g := &gwServer{t: t, epoch: "epoch-1", script: script}
	g.srv = newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ws" {
			http.NotFound(w, r)
			return
		}
		if tok := r.URL.Query().Get("token"); tok != "secret" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "")
		ws.SetReadLimit(DefaultReadLimit)
		g.mu.Lock()
		g.conns++
		n := g.conns
		g.mu.Unlock()
		g.script(&gwConn{t: t, ws: ws}, n)
	})
	return g
}

func (g *gwServer) cfg() Config {
	return Config{URL: g.srv.URL, Token: "secret"}
}

// handshake is the prologue every script must run: gateway.ready, then the
// client's capability announcement.
func handshake(c *gwConn, epoch string) map[string]any {
	c.ready(epoch)
	caps := c.readUntil("client.capabilities")
	c.reply(caps, map[string]any{
		"server_requests": []string{"approval", "clarify", "sudo"},
	})
	return caps
}

// TestHandshake checks the two frames the protocol is built on: the server
// speaks first with gateway.ready (whose replay_epoch roost remembers), and the
// client must answer client.capabilities with server_requests:true or the agent
// loses the ability to ask a human anything.
func TestHandshake(t *testing.T) {
	capsSeen := make(chan map[string]any, 1)
	g := newGWServer(t, func(c *gwConn, _ int) {
		caps := handshake(c, "epoch-abc")
		capsSeen <- caps
		<-time.After(2 * time.Second)
	})
	conn, err := Dial(context.Background(), g.cfg(), Handlers{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	if got := conn.Epoch(); got != "epoch-abc" {
		t.Errorf("Epoch() = %q, want epoch-abc (from gateway.ready)", got)
	}
	select {
	case caps := <-capsSeen:
		params, _ := caps["params"].(map[string]any)
		if params["server_requests"] != true {
			t.Errorf("client.capabilities params = %v, want server_requests:true", params)
		}
		if _, ok := caps["id"].(string); !ok {
			t.Errorf("request id = %v, want a string (the protocol's id type)", caps["id"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the client never sent client.capabilities")
	}
}

// TestCallPairing proves responses are matched to their own request, not to
// "the next one that arrives": two calls run concurrently and each gets its own
// answer.
func TestCallPairing(t *testing.T) {
	g := newGWServer(t, func(c *gwConn, _ int) {
		handshake(c, "e1")
		for {
			f := c.read()
			if f == nil {
				return
			}
			switch f["method"] {
			case "session.list":
				time.Sleep(30 * time.Millisecond) // answer out of order
				c.reply(f, map[string]any{"sessions": []any{}, "which": "list"})
			case "session.interrupt":
				c.reply(f, map[string]any{"which": "interrupt", "status": "interrupted"})
			default:
				c.reply(f, map[string]any{"ok": true})
			}
		}
	})
	conn, err := Dial(context.Background(), g.cfg(), Handlers{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	var list struct {
		Which string `json:"which"`
	}
	var intr struct {
		Which  string `json:"which"`
		Status string `json:"status"`
	}
	errs := make(chan error, 2)
	go func() { errs <- conn.CallInto(context.Background(), "session.list", nil, &list) }()
	go func() { errs <- conn.CallInto(context.Background(), "session.interrupt", nil, &intr) }()
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("call: %v", err)
		}
	}
	if list.Which != "list" {
		t.Errorf("session.list got %+v, want its own result", list)
	}
	if intr.Which != "interrupt" || intr.Status != "interrupted" {
		t.Errorf("session.interrupt got %+v, want its own result", intr)
	}
}

// TestEventsAfterBegin covers the backlog rule: an event that arrives before the
// caller has resumed its sessions must not be lost, and must not reach the
// handler before Begin.
func TestEventsAfterBegin(t *testing.T) {
	g := newGWServer(t, func(c *gwConn, _ int) {
		handshake(c, "e1")
		// Pushed immediately, i.e. before the caller calls Begin.
		c.event("message.delta", "rt-1", 1, map[string]any{"text": "early"})
		<-time.After(2 * time.Second)
	})
	var mu sync.Mutex
	var got []Event
	conn, err := Dial(context.Background(), g.cfg(), Handlers{
		OnEvent: func(ev Event) error {
			mu.Lock()
			got = append(got, ev)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	before := len(got)
	mu.Unlock()
	if before != 0 {
		t.Fatalf("handler saw %d events before Begin, want 0 (they are backlogged)", before)
	}
	conn.Begin()
	waitFor(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if got[0].Type != "message.delta" || got[0].SessionID != "rt-1" || got[0].Seq != 1 {
		t.Errorf("event = %+v, want the backlogged message.delta", got[0])
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(got[0].Payload, &payload); err != nil || payload.Text != "early" {
		t.Errorf("payload = %s, want {\"text\":\"early\"}", got[0].Payload)
	}
}

// TestApprovalServerRequest is the reason this transport exists: the gateway
// asks the client for a decision and blocks until it answers. The answer must go
// back on the same JSON-RPC id, with the service's own `choice` shape.
func TestApprovalServerRequest(t *testing.T) {
	answer := make(chan map[string]any, 1)
	g := newGWServer(t, func(c *gwConn, _ int) {
		handshake(c, "e1")
		c.send(map[string]any{
			"jsonrpc": "2.0",
			"id":      "srq-abc123",
			"method":  "approval",
			"params": map[string]any{
				"session_id": "rt-1",
				"request_id": "appr-9",
				"command":    "rm -rf /tmp/x",
				"choices":    []string{"once", "session", "always", "deny"},
			},
		})
		f := c.read()
		if f == nil {
			return
		}
		answer <- f
		<-time.After(time.Second)
	})
	seen := make(chan Request, 1)
	conn, err := Dial(context.Background(), g.cfg(), Handlers{
		OnRequest: func(_ context.Context, req Request) (any, error) {
			seen <- req
			return map[string]any{"choice": "once"}, nil
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	conn.Begin()

	select {
	case req := <-seen:
		if req.Method != "approval" || req.ID != "srq-abc123" || req.SessionID != "rt-1" {
			t.Errorf("request = %+v, want the approval frame", req)
		}
		var p struct {
			RequestID string `json:"request_id"`
			Command   string `json:"command"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.RequestID != "appr-9" || p.Command != "rm -rf /tmp/x" {
			t.Errorf("params = %+v, want the command and its request_id", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnRequest never ran")
	}

	select {
	case f := <-answer:
		if f["id"] != "srq-abc123" {
			t.Errorf("answer id = %v, want the request's own id", f["id"])
		}
		result, _ := f["result"].(map[string]any)
		if result["choice"] != "once" {
			t.Errorf("answer = %v, want {choice:once}", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the client never answered the approval request")
	}
}

// TestRequestDeclinedWithoutHandler covers the safe default: a request nobody
// can answer is *declined* with the gateway's own "not shown here" code, never
// silently accepted (docs/PRINCIPLES.md rule 4).
func TestRequestDeclinedWithoutHandler(t *testing.T) {
	answer := make(chan map[string]any, 1)
	g := newGWServer(t, func(c *gwConn, _ int) {
		handshake(c, "e1")
		c.send(map[string]any{
			"jsonrpc": "2.0", "id": "srq-1", "method": "sudo",
			"params": map[string]any{"session_id": "rt-1", "command": "pacman -S x"},
		})
		if f := c.read(); f != nil {
			answer <- f
		}
		<-time.After(time.Second)
	})
	conn, err := Dial(context.Background(), g.cfg(), Handlers{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	conn.Begin()
	select {
	case f := <-answer:
		e, _ := f["error"].(map[string]any)
		if e == nil {
			t.Fatalf("answer = %v, want an error (decline), not a result", f)
		}
		if code, _ := e["code"].(float64); int(code) != declineCode {
			t.Errorf("decline code = %v, want %d", e["code"], declineCode)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the client never answered")
	}
}

// TestReconnectReplays covers the supervisor: the socket dies, the client dials
// again, OnConnect is told it is a reconnect, and `session.events.since` gives
// back the events that were pushed while it was down.
func TestReconnectReplays(t *testing.T) {
	var mu sync.Mutex
	var sinceParams map[string]any
	g := newGWServer(t, func(c *gwConn, n int) {
		handshake(c, "e1")
		if n == 1 {
			c.event("message.delta", "rt-1", 1, map[string]any{"text": "before"})
			time.Sleep(50 * time.Millisecond)
			// Drop the socket: the next read on the client fails.
			c.ws.Close(websocket.StatusAbnormalClosure, "boom")
			return
		}
		for {
			f := c.read()
			if f == nil {
				return
			}
			if f["method"] == "session.events.since" {
				mu.Lock()
				sinceParams, _ = f["params"].(map[string]any)
				mu.Unlock()
				c.reply(f, map[string]any{
					"events": []any{
						map[string]any{"type": "message.delta", "session_id": "rt-1", "seq": 2,
							"payload": map[string]any{"text": "replayed"}, "replay_epoch": "e1"},
					},
					"latest_seq": 2, "last_sequence": 2, "epoch": "e1", "replay_epoch": "e1",
					"truncated": false, "snapshot_required": false, "count": 1,
				})
				continue
			}
			c.reply(f, map[string]any{"ok": true})
		}
	})

	reconnects := make(chan bool, 4)
	var texts []string
	var mu2 sync.Mutex
	client := NewClient(g.cfg(), Handlers{
		OnEvent: func(ev Event) error {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			mu2.Lock()
			texts = append(texts, p.Text)
			mu2.Unlock()
			return nil
		},
		OnConnect: func(ctx context.Context, c *Conn, reconnected bool) error {
			reconnects <- reconnected
			if !reconnected {
				return nil
			}
			rep, err := c.Replay(ctx, "rt-1", 1, "e1")
			if err != nil {
				t.Errorf("Replay: %v", err)
				return nil
			}
			for _, ev := range rep.Events {
				if ev.Seq > 1 {
					_ = c.handlers.OnEvent(ev)
				}
			}
			return nil
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { _ = client.Run(ctx) }()

	if got := <-reconnects; got {
		t.Error("the first OnConnect reported reconnected=true")
	}
	select {
	case got := <-reconnects:
		if !got {
			t.Error("the second OnConnect reported reconnected=false, want true")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the client never reconnected")
	}
	waitFor(t, 5*time.Second, func() bool {
		mu2.Lock()
		defer mu2.Unlock()
		return len(texts) == 2
	})
	mu2.Lock()
	gotTexts := append([]string(nil), texts...)
	mu2.Unlock()
	if strings.Join(gotTexts, ",") != "before,replayed" {
		t.Errorf("events = %v, want the live one then the replayed one", gotTexts)
	}
	mu.Lock()
	lastSeen := fmt.Sprint(sinceParams["last_seen"])
	mu.Unlock()
	if lastSeen != "1" {
		t.Errorf("session.events.since last_seen = %s, want 1 (the last seq seen)", lastSeen)
	}
}

// TestLargeFrameSurvives proves the read limit is raised: a resume of a long
// session answers with megabytes, and coder/websocket's 32 KiB default would
// kill the socket mid-handshake (observed on the real service).
func TestLargeFrameSurvives(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	g := newGWServer(t, func(c *gwConn, _ int) {
		handshake(c, "e1")
		c.event("message.delta", "rt-1", 1, map[string]any{"text": big})
		<-time.After(2 * time.Second)
	})
	got := make(chan int, 1)
	conn, err := Dial(context.Background(), g.cfg(), Handlers{
		OnEvent: func(ev Event) error {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			got <- len(p.Text)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	conn.Begin()
	select {
	case n := <-got:
		if n != len(big) {
			t.Errorf("payload = %d bytes, want %d", n, len(big))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the large frame never arrived")
	}
}

// TestDialRefusedIsUnreachable checks the failure the user actually hits: no
// service on the port.
func TestDialRefusedIsUnreachable(t *testing.T) {
	// A port that was just closed: bind and release.
	srv := newTestServer(t, func(http.ResponseWriter, *http.Request) {})
	url := srv.URL
	srv.Close()

	_, err := Dial(context.Background(), Config{URL: url, Token: "secret"}, Handlers{})
	if err == nil {
		t.Fatal("Dial to a closed port succeeded")
	}
	if !IsUnreachable(err) {
		t.Errorf("err = %v, want IsUnreachable", err)
	}
	if !strings.Contains(Hint(Config{URL: url}), "hermes serve") {
		t.Errorf("hint = %q, want it to name `hermes serve`", Hint(Config{URL: url}))
	}
}

func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", d)
}
