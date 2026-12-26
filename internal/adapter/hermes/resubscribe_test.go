package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vst93/roost/internal/core"
)

// resubscribeGateway is a gateway that keeps a per-socket subscription, like
// the session authority: prompt.submit is refused until session.resume has run
// on this socket, and the subscription can be dropped server-side while the
// socket stays healthy.
type resubscribeGateway struct {
	mu         sync.Mutex
	resumes    int
	submits    int
	subscribed bool
	// dropOnce drops the subscription right after the next resume, standing in
	// for a runtime reclaimed between resume and submit.
	dropOnce bool
	// refusal is the JSON-RPC error for a submit on an unsubscribed socket.
	refusal map[string]any
	// gapAfterSubmit pushes session.replay_gap after the first accepted submit
	// and drops the subscription, like a fan-out overflow.
	gapAfterSubmit bool
	gapSent        bool
	conn           *websocket.Conn
	writeMu        sync.Mutex
}

func (g *resubscribeGateway) write(v any) {
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	if g.conn == nil {
		return
	}
	body, _ := json.Marshal(v)
	_ = g.conn.Write(context.Background(), websocket.MessageText, body)
}

func (g *resubscribeGateway) handle(conn *websocket.Conn) {
	g.mu.Lock()
	g.conn = conn
	g.mu.Unlock()
	for {
		_, data, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		var req struct {
			ID     string         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(data, &req) != nil || req.Method == "" || req.Method == "client.capabilities" {
			continue
		}
		switch req.Method {
		case "session.resume":
			g.mu.Lock()
			g.resumes++
			if g.dropOnce {
				g.dropOnce = false
				g.subscribed = false
			} else {
				g.subscribed = true
			}
			g.mu.Unlock()
			g.write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"session_id": "s1", "stored_session_id": "s1", "execution_generation": 1,
			}})
		case "prompt.submit":
			g.mu.Lock()
			ok := g.subscribed
			g.submits++
			gap := g.gapAfterSubmit && ok && !g.gapSent
			if gap {
				g.gapSent = true
				g.subscribed = false
			}
			g.mu.Unlock()
			if !ok {
				g.write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": g.refusal})
				continue
			}
			g.write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"status": "streaming"}})
			if gap {
				g.write(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
					"type": "session.replay_gap", "session_id": "s1",
					"payload": map[string]any{"latest_seq": 5},
				}})
			}
		default:
			g.write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		}
	}
}

func startResubscribeGateway(t *testing.T, g *resubscribeGateway) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		g.handle(conn)
	}))
	t.Cleanup(srv.Close)
	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "t"})
	t.Cleanup(func() { a.Close() })
	return a
}

// A send whose socket lost its subscription (reclaimed runtime, or a detach)
// gets "permission_denied field=subscription detail=resume required" — or the
// older sidecar's "session not found". The adapter resumes the stored session
// on the same socket and repeats the submit once, so the send is not shown as
// an unconfirmed delivery.
func TestSendResubscribesAfterSubscriptionRefusal(t *testing.T) {
	cases := []struct {
		name    string
		refusal map[string]any
	}{
		{"canonical subscription refusal", map[string]any{
			"code": 4001, "message": "permission_denied",
			"data": map[string]any{"reason": "permission_denied", "field": "subscription", "detail": "resume required"},
		}},
		{"legacy session not found", map[string]any{"code": 4001, "message": "session not found"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &resubscribeGateway{dropOnce: true, refusal: tc.refusal}
			a := startResubscribeGateway(t, g)
			if err := a.Send(context.Background(), core.SendRequest{Session: "s1", Text: "hi"}); err != nil {
				t.Fatalf("Send after a dropped subscription: %v", err)
			}
			g.mu.Lock()
			resumes, submits := g.resumes, g.submits
			g.mu.Unlock()
			if resumes != 2 {
				t.Fatalf("session.resume calls = %d, want 2 (initial attach + re-subscribe)", resumes)
			}
			if submits != 2 {
				t.Fatalf("prompt.submit calls = %d, want 2 (refused + retry)", submits)
			}
		})
	}
}

// session.replay_gap means the gateway dropped this peer's subscription after
// its event mailbox overflowed during a long stream. The socket stays open, so
// the cached runtime mapping must be forgotten and the transcript re-read; the
// next send resumes again instead of failing every time.
func TestReplayGapForgetsMappingAndRefreshesTranscript(t *testing.T) {
	s := newSink()
	s.conn.stored["rt1"] = "saved1"
	s.conn.knownStored = map[string]string{"rt1": "saved1"}
	s.event("session.replay_gap", "rt1", 0, map[string]any{"latest_seq": 5})
	if got := s.conn.stored["rt1"]; got != "" {
		t.Fatalf("cached mapping survived replay gap: %q", got)
	}
	if len(s.notes) != 1 || s.notes[0].Session != "saved1" || !s.notes[0].TranscriptChanged {
		t.Fatalf("notices = %+v, want one transcript refresh for saved1", s.notes)
	}
}

// session.reclaimed (idle TTL, LRU cap, WS-orphan reap) is a broadcast naming
// the dead runtime in its payload. The stored conversation survives; the
// mapping must go so the next send resumes it again.
func TestReclaimedForgetsMappingAndRefreshesTranscript(t *testing.T) {
	s := newSink()
	s.conn.stored["rt1"] = "saved1"
	s.conn.knownStored = map[string]string{"rt1": "saved1"}
	s.event("session.reclaimed", "", 0, map[string]any{
		"session_id": "rt1", "stored_session_id": "saved1", "reason": "ws_orphan_reap",
	})
	if got := s.conn.stored["rt1"]; got != "" {
		t.Fatalf("cached mapping survived reclaim: %q", got)
	}
	if got := s.conn.knownStored["rt1"]; got != "" {
		t.Fatalf("known mapping survived reclaim: %q", got)
	}
	if len(s.notes) != 1 || s.notes[0].Session != "saved1" || !s.notes[0].TranscriptChanged {
		t.Fatalf("notices = %+v, want one transcript refresh for saved1", s.notes)
	}
}

// After a replay gap the next send must call session.resume again, not rely on
// the stale runtime id.
func TestSendAfterReplayGapResumesAgain(t *testing.T) {
	g := &resubscribeGateway{gapAfterSubmit: true}
	a := startResubscribeGateway(t, g)
	ctx := context.Background()
	if err := a.Send(ctx, core.SendRequest{Session: "s1", Text: "first"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		w := a.ws
		a.mu.Unlock()
		gone := false
		if w != nil {
			w.stMu.Lock()
			_, still := w.stored["s1"]
			w.stMu.Unlock()
			gone = !still
		}
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replay_gap did not drop the cached runtime mapping")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := a.Send(ctx, core.SendRequest{Session: "s1", Text: "second"}); err != nil {
		t.Fatalf("second Send after replay gap: %v", err)
	}
	g.mu.Lock()
	resumes, submits := g.resumes, g.submits
	g.mu.Unlock()
	if resumes != 2 {
		t.Fatalf("session.resume calls = %d, want 2 (initial + after gap)", resumes)
	}
	if submits != 2 {
		t.Fatalf("prompt.submit calls = %d, want 2", submits)
	}
}
