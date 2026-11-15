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
package main

import (
	"context"
	"encoding/json"
	"flag"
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
	f := &fixture{status: proto.StatusWorking}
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
	}, opt)
	if err != nil {
		log.Fatalf("fakehub: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /__fake/state", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		state := struct {
			Calls   []call           `json:"calls"`
			Pending []proto.Approval `json:"pending"`
			Status  proto.Status     `json:"status"`
		}{Calls: append([]call{}, f.calls...), Status: f.status}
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
