package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/vst93/roost/internal/hermes"
)

// fakeService is a stand-in for `hermes serve`: the REST endpoints roost reads
// and the JSON-RPC WebSocket it drives. It is one httptest server, so the
// adapter's real code paths (URL resolution, token header, handshake, event
// loop) all run — only the agent behind them is fake.
type fakeService struct {
	t   *testing.T
	srv *httptest.Server
	// token is the value the WS query must carry.
	token string
	// epoch is the replay_epoch gateway.ready reports.
	epoch string

	mu       sync.Mutex
	conns    int
	frames   []map[string]any // every client→server frame, in order
	sessions []map[string]any // REST session rows
	messages map[string][]map[string]any
	results  []map[string]any

	// searchQuery records the query string of the last search call so a test
	// can assert what the adapter asked the service for (limit, filters).
	searchQuery url.Values

	hooks wsHooks
}

// wsHooks lets one test change one step of the standard gateway script.
type wsHooks struct {
	// onPrompt runs after prompt.submit was answered; it pushes the turn.
	onPrompt func(c *fakeConn, sessionID, text string)
	// onResume, onCreate and onSince may answer themselves and report true.
	onResume  func(c *fakeConn, req map[string]any) bool
	onCreate  func(c *fakeConn, req map[string]any) bool
	onSince   func(c *fakeConn, req map[string]any) bool
	afterCaps func(c *fakeConn)
	// beforeLoop runs after the capabilities handshake; returning true means the
	// hook ran the connection itself (used by the reconnect test, which has to
	// drop the first socket mid-turn).
	beforeLoop func(c *fakeConn, conn int) bool
	// epochFor overrides the replay_epoch gateway.ready reports on a given
	// connection (used to simulate a service restart: a new epoch).
	epochFor func(conn int) string
}

func newFakeService(t *testing.T) *fakeService {
	t.Helper()
	f := &fakeService{
		t:        t,
		token:    "secret",
		epoch:    "epoch-1",
		messages: map[string][]map[string]any{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.route))
	t.Cleanup(f.srv.Close)
	return f
}

// cfg is the endpoint the adapter should use.
func (f *fakeService) cfg() hermes.Config {
	return hermes.Config{URL: f.srv.URL, Token: f.token, URLSource: "test", TokenSource: "test"}
}

// open builds the adapter against this fake service.
func (f *fakeService) open(t *testing.T) *Adapter {
	t.Helper()
	a, err := Open(f.cfg())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func (f *fakeService) route(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/health":
		_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
	case r.URL.Path == "/api/ws":
		f.serveWS(w, r)
	case r.URL.Path == "/api/sessions":
		f.mu.Lock()
		rows := f.sessions
		f.mu.Unlock()
		writeJSON(w, map[string]any{"sessions": rows, "total": len(rows)})
	case r.URL.Path == "/api/sessions/search":
		f.mu.Lock()
		res := f.results
		f.searchQuery = r.URL.Query()
		f.mu.Unlock()
		writeJSON(w, map[string]any{"results": res})
	case strings.HasPrefix(r.URL.Path, "/api/sessions/") && strings.HasSuffix(r.URL.Path, "/messages"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/messages")
		f.mu.Lock()
		msgs, ok := f.messages[id]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			writeJSON(w, map[string]any{"detail": "Session not found"})
			return
		}
		writeJSON(w, map[string]any{"session_id": id, "messages": msgs,
			"pagination": map[string]any{"limit": len(msgs), "offset": 0, "order": "oldest"}})
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeService) serveWS(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("token") != f.token {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	ws.SetReadLimit(64 << 20)

	f.mu.Lock()
	f.conns++
	n := f.conns
	f.mu.Unlock()

	c := &fakeConn{f: f, t: f.t, ws: ws}
	epoch := f.epoch
	if f.hooks.epochFor != nil {
		epoch = f.hooks.epochFor(n)
	}
	c.send(map[string]any{
		"jsonrpc": "2.0", "method": "event",
		"params": map[string]any{"type": "gateway.ready", "payload": map[string]any{
			"heartbeat": true, "replay_epoch": epoch, "change_events": true,
		}},
	})
	caps := c.readUntil("client.capabilities")
	c.reply(caps, map[string]any{"server_requests": []string{"approval", "clarify"}})
	if f.hooks.afterCaps != nil {
		f.hooks.afterCaps(c)
	}
	if f.hooks.beforeLoop != nil && f.hooks.beforeLoop(c, n) {
		return
	}
	f.standardLoop(c, n)
}

// standardLoop is the gateway's normal behaviour: answer the session RPCs, run
// a prompt, replay events, interrupt, and keep the heartbeat answered.
func (f *fakeService) standardLoop(c *fakeConn, conn int) {
	for {
		frame := c.read()
		if frame == nil {
			return
		}
		switch frame["method"] {
		case "gateway.ping":
			c.reply(frame, map[string]any{"ok": true})
		case "client.capabilities":
			c.reply(frame, map[string]any{"server_requests": []string{"approval"}})
		case "session.create":
			if f.hooks.onCreate != nil && f.hooks.onCreate(c, frame) {
				continue
			}
			params, _ := frame["params"].(map[string]any)
			c.reply(frame, map[string]any{
				"session_id": "rt-new", "stored_session_id": "stored-new",
				"message_count": 0, "messages": []any{},
				"info": map[string]any{"model": "fake-model", "cwd": params["cwd"]},
			})
		case "session.resume":
			if f.hooks.onResume != nil && f.hooks.onResume(c, frame) {
				continue
			}
			params, _ := frame["params"].(map[string]any)
			id, _ := params["session_id"].(string)
			c.reply(frame, map[string]any{
				"session_id": "rt-1", "session_key": id, "resumed": id,
				"status": "idle", "running": false, "message_count": 2, "messages": []any{},
			})
		case "prompt.submit":
			params, _ := frame["params"].(map[string]any)
			sid, _ := params["session_id"].(string)
			text, _ := params["text"].(string)
			c.reply(frame, map[string]any{"status": "streaming", "user_row_id": 1})
			if f.hooks.onPrompt != nil {
				f.hooks.onPrompt(c, sid, text)
			}
		case "session.interrupt":
			c.reply(frame, map[string]any{"status": "interrupted"})
		case "session.events.since":
			if f.hooks.onSince != nil && f.hooks.onSince(c, frame) {
				continue
			}
			c.reply(frame, map[string]any{
				"events": []any{}, "latest_seq": 0, "last_sequence": 0,
				"epoch": f.epoch, "replay_epoch": f.epoch, "truncated": false,
				"snapshot_required": false, "count": 0,
			})
		default:
			c.reply(frame, map[string]any{"ok": true})
		}
	}
}

// recorded returns every client frame that named method.
func (f *fakeService) recorded(method string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, fr := range f.frames {
		if fr["method"] == method {
			out = append(out, fr)
		}
	}
	return out
}

// waitForFrame waits until a frame naming method arrives (or the test fails).
func (f *fakeService) waitForFrame(t *testing.T, method string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fr := f.recorded(method); len(fr) > 0 {
			return fr[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the client never sent %s", method)
	return nil
}

// fakeConn is the service's side of one connection.
type fakeConn struct {
	f  *fakeService
	t  *testing.T
	ws *websocket.Conn
}

func (c *fakeConn) send(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		c.t.Fatalf("marshal: %v", err)
	}
	if err := c.ws.Write(context.Background(), websocket.MessageText, raw); err != nil {
		return
	}
}

func (c *fakeConn) read() map[string]any {
	_, data, err := c.ws.Read(context.Background())
	if err != nil {
		return nil
	}
	var frame map[string]any
	if err := json.Unmarshal(data, &frame); err != nil {
		c.t.Fatalf("client sent invalid JSON: %v", err)
	}
	c.f.mu.Lock()
	c.f.frames = append(c.f.frames, frame)
	c.f.mu.Unlock()
	return frame
}

func (c *fakeConn) readUntil(method string) map[string]any {
	for {
		frame := c.read()
		if frame == nil {
			c.t.Fatalf("connection closed while waiting for %s", method)
		}
		if frame["method"] == "gateway.ping" {
			c.reply(frame, map[string]any{"ok": true})
			continue
		}
		if frame["method"] == method {
			return frame
		}
	}
}

func (c *fakeConn) reply(req map[string]any, result any) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
}

func (c *fakeConn) replyError(req map[string]any, code int, message string) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": req["id"],
		"error": map[string]any{"code": code, "message": message}})
}

func (c *fakeConn) event(typ, sessionID string, seq int, payload any) {
	c.send(map[string]any{
		"jsonrpc": "2.0", "method": "event",
		"params": map[string]any{"type": typ, "session_id": sessionID, "seq": seq, "payload": payload},
	})
}

// apiOKTurn is the turn every send test uses: the deltas spell "API-OK", which
// is what the M7-H1 acceptance row greps for.
func apiOKTurn(c *fakeConn, sessionID string) {
	c.event("message.start", sessionID, 2, map[string]any{"turn_id": "t1"})
	c.event("message.delta", sessionID, 3, map[string]any{"text": "API", "turn_id": "t1", "segment": 0, "offset": 0})
	c.event("message.delta", sessionID, 4, map[string]any{"text": "-", "turn_id": "t1", "segment": 0, "offset": 3})
	c.event("message.delta", sessionID, 5, map[string]any{"text": "OK", "turn_id": "t1", "segment": 0, "offset": 4})
	c.event("session.usage", sessionID, 6, map[string]any{"usage": map[string]any{
		"input": 10, "output": 4, "total": 14, "cache_read": 2, "cache_write": 0,
	}})
	c.event("message.complete", sessionID, 7, map[string]any{
		"text":  "API-OK",
		"usage": map[string]any{"input": 10, "output": 4, "total": 14},
	})
}
