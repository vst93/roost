// Command fakehub is the browser smoke's stand-in agent: the *real*
// internal/hub in front of a scripted backend.
//
// Why it exists: M21-A1 (approvals), M24-A2 (clarify) and M25-I1 (Stop) all
// shipped with uitest-only proof, because reaching those panels in a real
// browser needs an agent that is actually blocked or actually working — and a
// pending approval is a turn standing still, which no real agent will do on
// demand. So the fake lives here, in scripts/, and *not* in cmd/roostd: the
// shipped binary has no such adapter and no flag that opens one.
//
// Everything except the backend is real: real routes, real bearer check, real
// CORS, real SSE framing, real 400/404/501 answers. Only "what the agent says"
// is scripted — which is exactly the half a browser test cannot fake.
//
//	go run ./scripts/fakehub --listen 127.0.0.1:8480 --token t \
//	    --allow-origin http://127.0.0.1:8479
//
// GET /__fake/state reports what it was asked (choices, answers, interrupts) so
// the browser test can assert on the wire rather than only on the pixels. That
// endpoint is a fixture: loopback only, no token, and roostd never serves it.
//
// POST /__fake/emit is the fixture's other half (M33-B4): it makes the agent
// speak first. Until it existed the hub's /events was heartbeat-only here, so a
// pushed frame — the whole point of the feed — had no browser evidence at all.
// POST /__fake/drop (M36-B5) is the third: it ends the watch under every
// subscriber, so the stream dies the way a real one does and the browser's own
// reconnect (and the hub's `meta` / `resubscribed` frame) becomes observable.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// call is one thing the window asked the agent to do. The smoke asserts on
// these: the panel's POST body is the contract M24-A2 landed, and a screenshot
// of a button that was pressed proves less.
type call struct {
	Kind    string            `json:"kind"` // approve | answer | interrupt
	ID      string            `json:"id"`
	Choice  string            `json:"choice,omitempty"`
	Answers map[string]string `json:"answers,omitempty"`
	At      time.Time         `json:"at"`
}

// fixture is the scripted agent. One mutex: the smoke is a two-request test, and
// a lock that is obviously correct beats one that is clever.
type fixture struct {
	mu       sync.Mutex
	calls    []call
	pending  []proto.Approval
	status   proto.Status
	sessions []proto.Session
	// subs are the live feed subscribers (hub.Watcher): one buffered channel per
	// subscription, removed and closed when its context ends. Guarded by mu, so
	// a publish can never race a close.
	subs map[chan proto.Event]bool
}

const (
	sessionID = "fx-1"
	// approvalID and clarifyID are what the window must echo back. They are the
	// service's ids, not roost's: a client that renames them answers the wrong
	// request.
	approvalID = "req-approval"
	clarifyID  = "req-clarify"
	sudoID     = "req-sudo"
)

func newFixture() *fixture {
	now := time.Now()
	f := &fixture{status: proto.StatusWorking, subs: map[chan proto.Event]bool{}}
	f.sessions = []proto.Session{{
		ID:           sessionID,
		Agent:        "fake",
		Title:        "deploy the staging build",
		Source:       "cli",
		Cwd:          "/tmp/roost-fake",
		MessageCount: 2,
		UpdatedAt:    &now,
		Status:       f.status,
	}}
	f.pending = []proto.Approval{
		{
			RequestID: approvalID,
			SessionID: sessionID,
			Kind:      "approval",
			Prompt:    "run: make deploy-staging",
			// The service's own four words, in the service's order: the window
			// must not translate them (app/approvals.go approvalChoice).
			Choices: []string{"once", "session", "always", "deny"},
			Since:   now,
		},
		{
			RequestID: clarifyID,
			SessionID: sessionID,
			Kind:      "clarify",
			Prompt:    "which branch?",
			Questions: []proto.Question{
				{ID: "q-branch", Question: "which branch?"},
				{ID: "q-remote", Question: "push to which remote?"},
			},
			Since: now,
		},
		{
			// No choices and no questions: the honest answer is "open the
			// agent's own window", never an invented value.
			RequestID: sudoID,
			SessionID: sessionID,
			Kind:      "sudo",
			Prompt:    "sudo systemctl restart nginx",
			Since:     now,
		},
	}
	return f
}

func (f *fixture) record(c call) {
	c.At = time.Now()
	f.calls = append(f.calls, c)
}

func (f *fixture) drop(id string) {
	kept := f.pending[:0]
	for _, a := range f.pending {
		if a.RequestID != id {
			kept = append(kept, a)
		}
	}
	f.pending = kept
}

// --- hub.Backend ------------------------------------------------------------

func (f *fixture) List() ([]proto.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]proto.Session, len(f.sessions))
	copy(out, f.sessions)
	for i := range out {
		out[i].Status = f.status
	}
	return out, nil
}

func (f *fixture) Transcript(id string, cur agent.Cursor) ([]proto.Event, agent.Cursor, error) {
	if id != sessionID {
		return nil, cur, hub.ErrNotFound
	}
	ev := []proto.Event{
		{ID: 1, Role: "user", Type: proto.EventUserMessage, Text: "deploy the staging build"},
		{ID: 2, Role: "assistant", Type: proto.EventAssistantText, Text: "waiting on you"},
	}
	return ev, agent.Cursor{SinceID: 2}, nil
}

func (f *fixture) Send() (*agent.SendResult, error) {
	// The smoke never sends text; answering what is pending is the point.
	return &agent.SendResult{SessionID: sessionID, SessionFrom: "fixture"}, nil
}

func (f *fixture) Pending() []proto.Approval {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]proto.Approval, len(f.pending))
	copy(out, f.pending)
	return out
}

func (f *fixture) Approve(requestID, choice string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.pending {
		if a.RequestID != requestID {
			continue
		}
		for _, c := range a.Choices {
			if c == choice {
				f.record(call{Kind: "approve", ID: requestID, Choice: choice})
				f.drop(requestID)
				return nil
			}
		}
		// A choice the service did not offer is refused, not coerced: the window
		// answering "always" for "once" would be roost widening a policy.
		return hub.ErrBadRequest
	}
	return agent.ErrNoRequest
}

func (f *fixture) Answer(requestID string, answers map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.pending {
		if a.RequestID != requestID {
			continue
		}
		if len(a.Questions) == 0 {
			return hub.ErrBadRequest
		}
		f.record(call{Kind: "answer", ID: requestID, Answers: answers})
		f.drop(requestID)
		return nil
	}
	return agent.ErrNoRequest
}

func (f *fixture) Interrupt(_ context.Context, sessionIDArg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sessionIDArg != sessionID {
		return hub.ErrNotFound
	}
	f.record(call{Kind: "interrupt", ID: sessionIDArg})
	f.status = proto.StatusDone
	return nil
}

// Watch is the hub's push feed (hub.Watcher). The hub subscribes once per feed
// and passes the canned channel straight to its own fan-out, so all this needs
// to be is honest about two things: it only ever sends frames emit() produced,
// and cancelling ctx closes the channel — a disconnected browser must not leave
// a subscriber behind (docs/PRINCIPLES.md rule 8).
func (f *fixture) Watch(ctx context.Context) (<-chan proto.Event, error) {
	ch := make(chan proto.Event, 16)
	f.mu.Lock()
	f.subs[ch] = true
	f.mu.Unlock()
	go func() {
		<-ctx.Done()
		f.mu.Lock()
		// dropWatch may have closed this one already (it removes it first), so the
		// close is conditional: closing twice panics, and the hub only ever
		// needs to see the channel end once.
		if _, live := f.subs[ch]; live {
			delete(f.subs, ch)
			close(ch)
		}
		f.mu.Unlock()
	}()
	return ch, nil
}

// dropWatch ends the adapter's watch under every subscriber: each channel is closed
// and unregistered, exactly what a hermes WebSocket going away or a herdr pane
// closing looks like from the hub's side. The hub then finishes the feed (it
// writes `: watch closed` and hangs up), every browser's stream ends, and each
// one reconnects on its own — with Last-Event-ID, which after a producer restart
// cannot be proven contiguous, so the reconnect is preceded by the `meta` /
// `resubscribed` frame that tells the window to re-read the world.
//
// This is the only way a browser test can see that frame: no real agent drops
// its stream on request (M36-B5).
func (f *fixture) dropWatch() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for ch := range f.subs {
		delete(f.subs, ch)
		close(ch)
		n++
	}
	return n
}

// subscribers is how many feeds the hub currently has open on this fixture.
func (f *fixture) subscribers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

// emitRequest is one scripted push. Two shapes cover what the app does with a
// frame it did not ask for, which is the entire reason the feed exists:
//
//   - what=status   the agent's turn moved; a row's group has to follow it;
//   - what=blocked  a request landed while the window was idle; the frame's
//     request id is the app's only cue to read /approvals (app/live.go's
//     applyLiveStatus → loadApprovals, no timer anywhere).
type emitRequest struct {
	What      string `json:"what"`       // status | blocked
	SessionID string `json:"session_id"` // default: the fixture's one session
	Status    string `json:"status"`     // status: idle | working | blocked | done
	RequestID string `json:"request_id"` // blocked: the id an answer must carry
	Prompt    string `json:"prompt"`     // blocked: what the agent is blocked on
}

// emit pushes one frame and reports how many subscribers it reached. A retried
// emit must not double the panel, so a request id that is already pending is
// re-announced rather than added again.
func (f *fixture) emit(req emitRequest) (proto.Event, int, error) {
	id := req.SessionID
	if id == "" {
		id = sessionID
	}
	if id != sessionID {
		return proto.Event{}, 0, fmt.Errorf("no session %q (this fixture has one: %s)", id, sessionID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	from := f.status
	var ev proto.Event
	switch req.What {
	case "status":
		to := proto.Status(strings.ToLower(req.Status))
		switch to {
		case proto.StatusIdle, proto.StatusWorking, proto.StatusBlocked, proto.StatusDone:
		default:
			return proto.Event{}, 0, fmt.Errorf("status %q is not one of idle|working|blocked|done", req.Status)
		}
		f.status = to
		ev = proto.Event{
			Type:      proto.EventStatus,
			SessionID: id,
			Text:      string(from) + "→" + string(to),
			Timestamp: time.Now(),
		}
	case "blocked":
		if req.RequestID == "" {
			return proto.Event{}, 0, fmt.Errorf("blocked needs a request_id")
		}
		known := false
		for _, a := range f.pending {
			if a.RequestID == req.RequestID {
				known = true
				break
			}
		}
		if !known {
			f.pending = append(f.pending, proto.Approval{
				RequestID: req.RequestID,
				SessionID: id,
				Kind:      "approval",
				Prompt:    req.Prompt,
				Choices:   []string{"once", "deny"},
				Since:     time.Now(),
			})
		}
		f.status = proto.StatusBlocked
		ev = proto.Event{
			Type:      proto.EventStatus,
			SessionID: id,
			Text:      string(from) + "→blocked",
			RequestID: req.RequestID,
			Timestamp: time.Now(),
		}
	default:
		return proto.Event{}, 0, fmt.Errorf("what must be status or blocked, not %q", req.What)
	}
	// Non-blocking: a subscriber that is not reading is the hub's problem, not
	// the agent's, and a fixture must not deadlock on one.
	for ch := range f.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	return ev, len(f.subs), nil
}

// backend is one value satisfying every hub interface (sessions, transcript,
// send, approvals, interrupt): the fixture is one agent, so splitting it into
// five types would only make the scripted facts harder to read.
type backend struct{ f *fixture }

func (b backend) List(_ context.Context, _ agent.ListOptions) ([]proto.Session, error) {
	return b.f.List()
}

func (b backend) Transcript(_ context.Context, id string, cur agent.Cursor, _ int) ([]proto.Event, agent.Cursor, error) {
	return b.f.Transcript(id, cur)
}

func (b backend) Send(_ context.Context, _ agent.SendRequest) (*agent.SendResult, error) {
	return b.f.Send()
}

func (b backend) Pending() []proto.Approval { return b.f.Pending() }

func (b backend) Approve(requestID, choice string) error { return b.f.Approve(requestID, choice) }

func (b backend) Answer(requestID string, answers map[string]string) error {
	return b.f.Answer(requestID, answers)
}

func (b backend) Interrupt(ctx context.Context, sessionID string) error {
	return b.f.Interrupt(ctx, sessionID)
}

func (b backend) Watch(ctx context.Context) (<-chan proto.Event, error) {
	return b.f.Watch(ctx)
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8480", "loopback address to serve on")
	token := flag.String("token", "", "bearer token clients must present (required)")
	origin := flag.String("allow-origin", "", "CORS origin to allow, e.g. http://127.0.0.1:8479")
	flag.Parse()

	if *token == "" {
		log.Fatal("fakehub: --token is required (the hub refuses an open door)")
	}
	f := newFixture()

	opt := hub.Options{
		Token:       *token,
		Version:     "fakehub",
		PrimaryName: "fake",
		Heartbeat:   2 * time.Second,
	}
	if *origin != "" {
		opt.AllowedOrigins = []string{*origin}
	}
	b := backend{f}
	srv, err := hub.New(hub.Backend{
		Sessions:    b,
		Transcript:  b,
		Sender:      b,
		Approvals:   b,
		Interrupter: b,
		Watch:       b,
	}, opt)
	if err != nil {
		log.Fatalf("fakehub: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /__fake/emit", func(w http.ResponseWriter, r *http.Request) {
		var req emitRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"body is not JSON"}`, http.StatusBadRequest)
			return
		}
		ev, subs, err := f.emit(req)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(struct {
			Emitted     proto.Event `json:"emitted"`
			Subscribers int         `json:"subscribers"`
		}{ev, subs})
	})
	mux.HandleFunc("POST /__fake/drop", func(w http.ResponseWriter, r *http.Request) {
		dropped := f.dropWatch()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(struct {
			Dropped     int `json:"dropped"`
			Subscribers int `json:"subscribers"`
		}{dropped, f.subscribers()})
	})
	mux.HandleFunc("GET /__fake/state", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		state := struct {
			Calls   []call           `json:"calls"`
			Pending []proto.Approval `json:"pending"`
			Status  proto.Status     `json:"status"`
			// Subscribers is how many feeds the fixture is pushing to: the smoke
			// asserts it is non-zero before it believes a push went anywhere.
			Subscribers int `json:"subscribers"`
		}{Calls: append([]call{}, f.calls...), Status: f.status, Subscribers: len(f.subs)}
		for _, a := range f.pending {
			state.Pending = append(state.Pending, a)
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(state)
	})
	mux.Handle("/", srv)

	if !strings.HasPrefix(*listen, "127.0.0.1:") && !strings.HasPrefix(*listen, "localhost:") {
		log.Printf("fakehub: warning: %s is not loopback; this fixture has a token-free /__fake/state", *listen)
	}
	log.Printf("fakehub: serving the real hub at http://%s (session %s, 3 pending requests)", *listen, sessionID)
	if err := http.ListenAndServe(*listen, mux); err != nil {
		log.Fatalf("fakehub: %v", err)
	}
}
