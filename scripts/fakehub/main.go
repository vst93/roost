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
//
// --second-agent NAME mounts a second scripted agent beside the primary one
// (M37-B6). Both are the *real* hub, each with its own surface and its own
// event feed; the smoke switches between them and asserts that a frame from the
// agent the window is not looking at changes nothing on screen. Without the
// flag the fixture is exactly what it was: one agent, one feed.
//
// --dead-agent NAME mounts an agent that could not be opened (M87-B19): the real
// hub.Unavailable with an opener's sentence, which is what a local adapter looks
// like when its directory is not there. The fixture's job is to keep the one
// half no test can fake — a backend that answers 503 in its own words — while
// the browser is asked what the sidebar draws and what the panel says.
package main

import (
	"context"
	"encoding/json"
	"errors"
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
	Kind    string            `json:"kind"` // approve | answer | reply | interrupt | create | send
	ID      string            `json:"id"`
	Choice  string            `json:"choice,omitempty"`
	Answers map[string]string `json:"answers,omitempty"`
	Value   string            `json:"value,omitempty"` // reply: the sudo/secret value (M58-H30)
	// Agent/Cwd/Text are a create's (or a send's) own three facts: which channel
	// the window asked, where it said to start, and what it said first. A probe
	// compares them with what the fixture answered, so a body that went to the
	// wrong channel is visible in the ledger rather than inferred from a screen.
	Agent string    `json:"agent,omitempty"`
	Cwd   string    `json:"cwd,omitempty"`
	Text  string    `json:"text,omitempty"`
	At    time.Time `json:"at"`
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
	// id is this fixture's one session id. It is a field, not a constant, because
	// with --second-agent mounted two fixtures are live at once and a frame must
	// only ever land in the owner's feed and the owner's list.
	id string
	// indexed is this fixture's own "index": the lines the scripted agent says
	// it has indexed, so /api/v1/search answers 200 with a hit instead of the
	// 501 an agent with no index gives (M98-S15). It is deliberately **not**
	// derived from Transcript: a fixture that answered search by scanning what
	// it can already read would model exactly the shortcut the hub refuses to
	// take (hub.Searcher's comment), and the browser assertion that presses the
	// field would pass over a shape the real adapter never has. Empty means this
	// agent has no index at all, which is how the primary is mounted.
	indexed []string
	// canStart is this fixture's `new` bit (internal/hub CapNew): whether it can
	// open a conversation of its own. True by default — the shape of a Hermes
	// channel — and false with --no-new, which is the shape of both herdr
	// runtimes (they type into something that already exists).
	canStart bool
	// created is the id a create answers with, so a probe can find the row the
	// window opened rather than guessing it is the newest one.
	created string
}

const (
	// primaryName is the hub's PrimaryName: the bare /api/v1/* paths serve it.
	primaryName = "fake"
	sessionID   = "fx-1"
	// longTail ends the fixture's 6,611-rune tool body. Nothing else in the
	// fixture says it, so the browser finding it means the whole body arrived.
	longTail = "FX-TAIL-END"
	// secondSessionID belongs to the mounted agent; it differs from sessionID so
	// a cross-fed status is visible in the session list, not only in the panel.
	secondSessionID = "fx-2"
	secondAgentName = "other"
	// approvalID and clarifyID are what the window must echo back. They are the
	// service's ids, not roost's: a client that renames them answers the wrong
	// request.
	// deadReason is the opener's sentence, verbatim — the kind of thing
	// os.Open says when ~/.claude is not there. The smoke reads it back out of
	// /api/v1/agents and then looks for that same string on screen, so the
	// criterion compares the hub's words with the pixels instead of comparing
	// both with a copy in the test file (M87-B19).
	deadReason = "open /tmp/roost-fake-home/.claude: no such file or directory"
	approvalID = "req-approval"
	clarifyID  = "req-clarify"
	sudoID     = "req-sudo"
	// oneQuestionID is the one-press clarify (`--one-question`): one question,
	// single-select, two labels. The default fixture's clarify is deliberately the
	// hard case (three questions, one of them multi-select) because the *panel*
	// has to draw a form; the list row's one-press shape needs the easy case
	// alone, so the labels on the row belong to the only request waiting.
	oneQuestionID = "req-clarify-one"
)

func newFixture(id, agentName, title string, status proto.Status) *fixture {
	now := time.Now()
	f := &fixture{id: id, status: status, subs: map[chan proto.Event]bool{},
		canStart: true, created: id + "-new"}
	f.sessions = []proto.Session{{
		ID:           id,
		Agent:        agentName,
		Title:        title,
		Source:       "cli",
		Cwd:          "/tmp/roost-fake",
		MessageCount: 2,
		UpdatedAt:    &now,
		Status:       status,
	}}
	return f
}

// newPrimary is the agent the rest of the smoke drives: one working session with
// an approval, a clarify and a sudo prompt waiting.
func newPrimary() *fixture {
	f := newFixture(sessionID, primaryName, "deploy the staging build", proto.StatusWorking)
	now := time.Now()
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
				{ID: "q-branch", Question: "which branch?", Choices: []string{"main", "release"}},
				{ID: "q-remote", Question: "push to which remote?"},
				// M55-H26: a multi-select question. Its answer is a JSON list of
				// the picked labels, not one label.
				{ID: "q-parts", Question: "which parts ship?", Choices: []string{"src", "docs"}, MultiSelect: true},
			},
			Since: now,
		},
		{
			// No choices and no questions: one masked value (M58-H30). Before
			// WantsValue existed this card could only say "open the agent's own
			// window"; now the window can carry the string back.
			RequestID:  sudoID,
			SessionID:  sessionID,
			Kind:       "sudo",
			Prompt:     "sudo systemctl restart nginx",
			WantsValue: true,
			Since:      now,
		},
	}
	return f
}

// addQuiet appends n idle sessions with nothing waiting, for a probe that needs a
// list long enough to have an order. Their ids are this fixture's own with a
// suffix, so a frame addressed to the primary's session still lands in exactly
// one row and the fixture cannot be mistaken for the real adapter's.
func (f *fixture) addQuiet(n int) {
	now := time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 0; i < n; i++ {
		f.sessions = append(f.sessions, proto.Session{
			ID:           fmt.Sprintf("%s-q%d", f.id, i+1),
			Agent:        f.sessions[0].Agent,
			Title:        fmt.Sprintf("quiet session %d", i+1),
			Source:       "cli",
			Cwd:          "/tmp/roost-fake",
			MessageCount: 1,
			UpdatedAt:    &now,
			Status:       proto.StatusIdle,
		})
	}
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
	// `f.status` is the primary session's (every existing smoke drives that one),
	// and the sessions --extra-sessions added keep their own: a fixture with one
	// blocked row among idle ones is what an ordering probe needs, and overriding
	// every row with one status could not express it.
	for i := range out {
		if out[i].ID == f.id {
			out[i].Status = f.status
		}
	}
	return out, nil
}

func (f *fixture) Transcript(id string, cur agent.Cursor) ([]proto.Event, agent.Cursor, error) {
	if id == f.created {
		// A conversation this fixture's create made (M216-U15): its own first
		// turn, so the pane that opens it has something to read. Two events —
		// the message the person typed and the reply — which is what the window
		// shows before and after the read lands.
		var title string
		f.mu.Lock()
		for _, s := range f.sessions {
			if s.ID == id {
				title = s.Title
			}
		}
		f.mu.Unlock()
		ev := []proto.Event{
			{ID: 1, Role: "user", Type: proto.EventUserMessage, Text: title},
			{ID: 2, Role: "assistant", Type: proto.EventAssistantText, Text: "FIXTURE-CREATED"},
		}
		return ev, agent.Cursor{SinceID: 2}, nil
	}
	if id != f.id {
		return nil, cur, hub.ErrNotFound
	}
	// M66-B10: the third row is a tool result long enough to have been cut by the
	// window's old 500-rune preview (it was, until this round — the whole body
	// now reaches the block). The tail is the fixture's own end marker: a
	// browser assertion can look for it and no scroll position before the fix
	// could have had it.
	long := strings.Repeat("0123456789\n", 600) + longTail
	ev := []proto.Event{
		{ID: 1, Role: "user", Type: proto.EventUserMessage, Text: f.sessions[0].Title},
		{ID: 2, Role: "assistant", Type: proto.EventAssistantText, Text: "waiting on you"},
		{ID: 3, Role: "assistant", Type: proto.EventToolResult, ToolName: "terminal", Text: long},
	}
	return ev, agent.Cursor{SinceID: 3}, nil
}

// Search is this agent's own index (hub.Searcher, M98-S15). Only a fixture with
// indexed lines is mounted with a Searcher, so reaching here means there is an
// index to match against; a query that matches nothing is an empty list, which
// is the index saying "no", not a failure.
func (f *fixture) Search(_ context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	now := time.Now()
	// The wire, not only the pixels: a probe asserts that pressing the box sent
	// *this* query to *this* agent, and that pressing Clear sent nothing at all.
	f.mu.Lock()
	f.calls = append(f.calls, call{Kind: "search", ID: q, At: now})
	f.mu.Unlock()
	hits := []proto.SearchHit{}
	for i, line := range f.indexed {
		if opt.Limit > 0 && len(hits) == opt.Limit {
			// Limit is the caller's window, applied here because this is where
			// the index lives (agent.SearchOptions.Limit).
			break
		}
		if q == "" || !strings.Contains(strings.ToLower(line), q) {
			continue
		}
		hits = append(hits, proto.SearchHit{
			SessionID: f.id,
			MessageID: int64(i + 1),
			Role:      "assistant",
			Source:    "cli",
			Snippet:   line,
			Timestamp: now,
		})
	}
	return hits, nil
}

func (f *fixture) Send(req agent.SendRequest) (*agent.SendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !req.New {
		// A reply into an existing conversation: the smokes that send text do it
		// to see the answer, and the id is the one they asked about.
		f.record(call{Kind: "send", ID: req.SessionID, Text: req.Text})
		id := req.SessionID
		if id == "" {
			id = sessionID
		}
		return &agent.SendResult{SessionID: id, SessionFrom: "fixture"}, nil
	}
	// A new conversation (M216-U15). A fixture that cannot start one refuses in
	// its own words, the way both herdr runtimes do, and the hub is expected to
	// have answered 501 before this was ever reached — so a ledger entry here is
	// a bug the probe can see.
	if !f.canStart {
		f.record(call{Kind: "create-refused", Agent: f.sessions[0].Agent, Cwd: req.Cwd, Text: req.Text})
		return nil, errors.New("fixture: this channel cannot start a conversation")
	}
	f.record(call{Kind: "create", Agent: f.sessions[0].Agent, Cwd: req.Cwd, Text: req.Text})
	// The new session joins the list, so the pane's re-read after a create has a
	// row to open — a fixture whose create answered an id no row carried would
	// make "the list shows what was made" unprovable.
	now := time.Now()
	f.sessions = append([]proto.Session{{
		ID:           f.created,
		Agent:        f.sessions[0].Agent,
		Title:        req.Text,
		Source:       "fixture",
		Cwd:          req.Cwd,
		MessageCount: 1,
		UpdatedAt:    &now,
		Status:       proto.StatusDone,
	}}, f.sessions...)
	return &agent.SendResult{
		SessionID:   f.created,
		SessionFrom: "fixture",
		Events:      []proto.SendEvent{{Seq: 1, Type: proto.EventAssistantText, Text: "FIXTURE-CREATED"}},
	}, nil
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

// Reply answers a sudo/secret prompt with the one string it asked for (M58-H30).
func (f *fixture) Reply(requestID, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.pending {
		if a.RequestID != requestID {
			continue
		}
		if !a.WantsValue {
			return hub.ErrBadRequest
		}
		f.record(call{Kind: "reply", ID: requestID, Value: value})
		f.drop(requestID)
		return nil
	}
	return agent.ErrNoRequest
}

func (f *fixture) Interrupt(_ context.Context, sessionIDArg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sessionIDArg != f.id {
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
//   - what=result   the turn ended. A row going `working` -> `done` carries no
//     `blocked` word, so the window's own rule (app/live.asuka `movesList`) does
//     not re-read the list for it; the frame that *does* end a turn is the
//     `result` envelope, and a probe that wants a `done` dot on screen has to
//     send the shape the hub really sends.
type emitRequest struct {
	Agent     string `json:"agent"`      // fixture name; default: the primary
	What      string `json:"what"`       // status | blocked | result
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
		id = f.id
	}
	known := false
	for _, s := range f.sessions {
		if s.ID == id {
			known = true
			break
		}
	}
	if !known {
		return proto.Event{}, 0, fmt.Errorf("no session %q here (this agent has %d)", id, len(f.sessions))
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
		if id == f.id {
			f.status = to
		} else {
			for i := range f.sessions {
				if f.sessions[i].ID == id {
					f.sessions[i].Status = to
				}
			}
		}
		ev = proto.Event{
			Type:      proto.EventStatus,
			SessionID: id,
			Text:      string(from) + "→" + string(to),
			Timestamp: time.Now(),
		}
	case "result":
		if id == f.id {
			f.status = proto.StatusDone
		} else {
			for i := range f.sessions {
				if f.sessions[i].ID == id {
					f.sessions[i].Status = proto.StatusDone
				}
			}
		}
		ev = proto.Event{
			Type:      proto.EventTurnResult,
			SessionID: id,
			Text:      "done",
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
		// The row this request is about goes to `blocked`, which is what the real
		// adapter does: a pane waiting on a human reports that status, and a probe
		// reading the list must find the row blocked and not only the request.
		if id == f.id {
			f.status = proto.StatusBlocked
		} else {
			for i := range f.sessions {
				if f.sessions[i].ID == id {
					f.sessions[i].Status = proto.StatusBlocked
				}
			}
		}
		ev = proto.Event{
			Type:      proto.EventStatus,
			SessionID: id,
			Text:      string(from) + "→blocked",
			RequestID: req.RequestID,
			Timestamp: time.Now(),
		}
	default:
		return proto.Event{}, 0, fmt.Errorf("what must be status, blocked or result, not %q", req.What)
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

func (b backend) Send(_ context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	return b.f.Send(req)
}

// StartsSessions is this fixture's `new` bit (hub.Newer, M216-U15): the hub asks
// it before it forwards a create, so --no-new answers 501 instead of the
// fixture's own refusal as a 502.
func (b backend) StartsSessions() bool { return b.f.canStart }

func (b backend) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	return b.f.Search(ctx, query, opt)
}

func (b backend) Pending() []proto.Approval { return b.f.Pending() }

func (b backend) Approve(requestID, choice string) error { return b.f.Approve(requestID, choice) }

func (b backend) Answer(requestID string, answers map[string]string) error {
	return b.f.Answer(requestID, answers)
}

func (b backend) Reply(requestID, value string) error { return b.f.Reply(requestID, value) }

func (b backend) Interrupt(ctx context.Context, sessionID string) error {
	return b.f.Interrupt(ctx, sessionID)
}

func (b backend) Watch(ctx context.Context) (<-chan proto.Event, error) {
	return b.f.Watch(ctx)
}

// hubBackend is the whole wiring in one place, so the primary and the mounted
// agent cannot drift apart: both get the fixture's sessions, transcript, send,
// approvals, interrupt and feed.
func (b backend) hubBackend() hub.Backend {
	return hub.Backend{
		Sessions:    b,
		Transcript:  b,
		Sender:      b,
		Newer:       b,
		Approvals:   b,
		Replier:     b,
		Interrupter: b,
		Watch:       b,
	}
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8480", "loopback address to serve on")
	token := flag.String("token", "", "bearer token clients must present (required)")
	origin := flag.String("allow-origin", "", "CORS origin to allow, e.g. http://127.0.0.1:8479")
	second := flag.String("second-agent", "", "mount a second scripted agent under this name (default: none)")
	extra := flag.Int("extra-sessions", 0, "add N quiet sessions to the primary agent (default: 0): a list long enough to show an order")
	noPending := flag.Bool("no-pending", false, "start the primary agent with nothing waiting (default: false)")
	oneQuestion := flag.Bool("one-question", false, "replace the primary's pending set with one single-select, one-question clarify — the shape a list row answers with one press (default: false)")
	dead := flag.String("dead-agent", "", "mount an agent that could not be opened under this name (default: none)")
	indexed := flag.Bool("indexed", false, "give the primary agent a scripted search index, so a window draws its search box (default: false — the primary has none, and 501 is the other half)")
	noNew := flag.Bool("no-new", false, "the primary cannot start a conversation (the shape of both herdr runtimes): it reports new:false and POST /api/v1/sessions answers 501")
	flag.Parse()

	if *token == "" {
		log.Fatal("fakehub: --token is required (the hub refuses an open door)")
	}
	primary := newPrimary()
	if *extra > 0 {
		primary.addQuiet(*extra)
	}
	if *indexed {
		// The primary's own index: sentences about its own session, so a probe
		// can tell "the index answered" from "the list was filtered". One line
		// is shared with the mounted agent on purpose — the same query must
		// reach a different channel when the channel changes.
		primary.indexed = []string{
			"the deploy went out at 04:12 and the rollback is in this session",
			"staging is green again after the restart",
			"the rollback took 40 seconds, here is the log",
		}
	}
	if *noPending {
		// The other half of a "needs you" probe: an agent with nothing waiting.
		// Without it the only such list in the smoke would be a unit test's, and
		// "the header is drawn when something waits" would have no counterpart on
		// screen to prove it is not always drawn.
		primary.pending = nil
	}
	if *noNew {
		primary.canStart = false
	}
	if *oneQuestion {
		// M213-U11: the row's one-press clarify. The answer the window sends is the
		// clarify route's map (`{\"q-branch-one\":\"release\"}`), not an approval's
		// one label, so the fixture has to be a clarify for the body to be the right
		// body and not merely a 200. The two labels are words the session's title
		// does not contain ("deploy the staging build"), because a probe click has
		// to be a click on the label.
		now := time.Now()
		primary.pending = []proto.Approval{{
			RequestID: oneQuestionID,
			SessionID: sessionID,
			Kind:      "clarify",
			Prompt:    "which branch do you want to deploy?",
			Questions: []proto.Question{{
				ID:       "q-branch-one",
				Question: "which branch do you want to deploy?",
				Choices:  []string{"main", "release"},
			}},
			Since: now,
		}}
	}
	// fixtures is every scripted agent by name, the primary included. The
	// handlers take a name (default: primary) so one POST cannot silently drive
	// the wrong agent — which is the very bug the second agent exists to catch.
	fixtures := map[string]*fixture{primaryName: primary}
	mounted := map[string]hub.Backend{}
	if *second != "" {
		if !hub.AgentNameOK(*second) {
			log.Fatalf("fakehub: --second-agent %q is not a URL-safe agent name", *second)
		}
		if *second == primaryName {
			log.Fatalf("fakehub: --second-agent %q would collide with the primary", *second)
		}
		// Idle, no pending requests: the panel belongs to whoever the window is
		// looking at, and a second agent that also had a request waiting would
		// make "nothing appeared" ambiguous.
		secondFixture := newFixture(secondSessionID, *second, "the other agent's own work", proto.StatusIdle)
		// M98-S15: this is the one agent with a scripted index, so the browser's
		// positive search branch has a subject without a live service. The line
		// is the fixture's own sentence, not the smoke's query: the assertion
		// compares what the index returned with what is on screen.
		secondFixture.indexed = []string{
			"the other agent's index: roost answered from here",
			"the other agent's own work, with none of the query in it",
		}
		fixtures[*second] = secondFixture
		sb := backend{secondFixture}
		hb := sb.hubBackend()
		// The primary keeps no Searcher: an agent with no index must still be
		// able to answer 501 in the same run, which is the other half of what
		// the field does.
		hb.Searcher = sb
		mounted[*second] = hb
	}
	if *dead != "" {
		if !hub.AgentNameOK(*dead) {
			log.Fatalf("fakehub: --dead-agent %q is not a URL-safe agent name", *dead)
		}
		if *dead == primaryName || *dead == *second {
			log.Fatalf("fakehub: --dead-agent %q collides with another agent", *dead)
		}
		// No fixture: a dead agent has no state to report, and giving it one
		// would be the fixture inventing the thing under test.
		mounted[*dead] = hub.Unavailable(errors.New(deadReason))
	}

	opt := hub.Options{
		Token:       *token,
		Version:     "fakehub",
		PrimaryName: primaryName,
		Agents:      mounted,
		Heartbeat:   2 * time.Second,
	}
	if *origin != "" {
		opt.AllowedOrigins = []string{*origin}
	}
	b := backend{primary}
	primaryBackend := b.hubBackend()
	if len(primary.indexed) > 0 {
		// Gated on the index existing, exactly as cmd/roostd gates on the
		// capability bit: an adapter with no index must answer 501, and this is
		// where the fixture decides which of the two it is.
		primaryBackend.Searcher = b
	}
	srv, err := hub.New(primaryBackend, opt)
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
		name := req.Agent
		if name == "" {
			name = primaryName
		}
		f, ok := fixtures[name]
		if !ok {
			http.Error(w, fmt.Sprintf(`{"error":"no agent %q here"}`, name), http.StatusBadRequest)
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
			Agent       string      `json:"agent"`
			Emitted     proto.Event `json:"emitted"`
			Subscribers int         `json:"subscribers"`
		}{name, ev, subs})
	})
	mux.HandleFunc("POST /__fake/drop", func(w http.ResponseWriter, r *http.Request) {
		dropped := 0
		for _, f := range fixtures {
			dropped += f.dropWatch()
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(struct {
			Dropped     int `json:"dropped"`
			Subscribers int `json:"subscribers"`
		}{dropped, primary.subscribers()})
	})
	mux.HandleFunc("GET /__fake/state", func(w http.ResponseWriter, r *http.Request) {
		f := primary
		if name := r.URL.Query().Get("agent"); name != "" {
			if want, ok := fixtures[name]; ok {
				f = want
			} else {
				http.Error(w, fmt.Sprintf(`{"error":"no agent %q here"}`, name), http.StatusBadRequest)
				return
			}
		}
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
	log.Printf("fakehub: serving the real hub at http://%s (primary %s/%s, 3 pending requests)", *listen, primaryName, sessionID)
	if *second != "" {
		log.Printf("fakehub: mounted agent %s at /api/v1/agents/%s/ (session %s, idle)", *second, *second, secondSessionID)
	}
	if *dead != "" {
		log.Printf("fakehub: mounted agent %s as unavailable — %s", *dead, deadReason)
	}
	if err := http.ListenAndServe(*listen, mux); err != nil {
		log.Fatalf("fakehub: %v", err)
	}
}
