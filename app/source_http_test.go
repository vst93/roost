package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// hubFake is the hub's backend in these tests: no database, no child process,
// no model. It is one value for all three hub interfaces, like the hub's own
// tests use (internal/hub/hub_test.go).
type hubFake struct {
	sessions []proto.Session
	events   map[string][]proto.Event
	// M57-H29: expanded is what the adapter answers when the read carries
	// agent.Cursor.Expand (the hub's expand=1). expands records every read's
	// Expand value, in order, so a test can prove the client asked for the
	// untruncated one and not just that the body came back longer.
	expanded map[string][]proto.Event
	expands  []bool
	// sendErr makes a turn fail, so the client's error mapping can be checked
	// against a real hub response rather than a made-up one.
	sendErr error
	// listErr is the same trick for the read side: the only way to get the real
	// hub to answer 503 with a hint is to have the backend say so.
	listErr error
	// approvals is the hub's agent.Approver behind these tests (nil = the
	// adapter behind the hub has no server→client requests, so /approvals answers
	// 501, which is what a codex/claude/herdr hub really does).
	approvals *approvalFake
	// M22-S1: searchable puts an index behind the hub (a hermes-shaped adapter);
	// false leaves hub.Backend.Searcher nil, so /search answers 501 like a hub
	// over codex really does. hits is what the index answers, and searches records
	// each query the adapter was actually asked — the point being that the client
	// sends what the field says and nothing else.
	searchable bool
	hits       []proto.SearchHit
	searchErr  error
	searches   []string // "query|limit"
	// M25-I1: interruptable puts an Interrupter behind the hub (a hermes-shaped
	// adapter). false leaves hub.Backend.Interrupter nil, so /interrupt answers
	// 501 like a hub over codex does. interrupts records each id the adapter was
	// actually asked to stop.
	interruptable bool
	interruptErr  error
	interrupts    []string
	// M30-H13: refusesUnauthorized is an adapter that can explain its own 401
	// (Hermes can: /api/status says whether it wants a browser login). authHint
	// is the sentence it hands the hub; "" means it has nothing to add, and the
	// hub is left without the optional interface entirely.
	authHint string
	// M60-B9: cutsToolText is what the backend answers to hub.Expander — its
	// read cuts long tool bodies, so the hub's expand=1 is a different read.
	// False is the Hermes shape and also what newHubServer leaves unwired, so a
	// client cannot mistake "not asked" for "no".
	cutsToolText bool
	// M94-S11: sendless leaves hub.Backend.Sender nil, the way
	// `serve --agent claude` now does for a read-only adapter (its Capabilities()
	// has no send bit). The hub then writes `send:false` and both send endpoints
	// answer 501 — the shape the window must read before offering the composer.
	sendless bool
	// M96-S13: pushes puts a hub.Watcher behind the hub, so /api/v1/agents says
	// `watch:true` and /events has a producer behind it. False is the codex /
	// claude shape: no subscription channel at all, so the hub's feed can only
	// carry heartbeats — the window must not sit on it.
	pushes bool

	mu   sync.Mutex
	sent []agent.SendRequest
}

// ExpandsTranscript implements hub.Expander: this fake is wired as one only
// when the test set expands (M60-B9).
func (f *hubFake) ExpandsTranscript() bool { return f.cutsToolText }

// Watch implements hub.Watcher (M96-S13): an event channel with nothing behind
// it, which is all these tests need — the question is whether the window
// subscribes, not what arrives. It ends with the context, so a hub that stops
// its feed (the last client left) leaves nothing running.
func (f *hubFake) Watch(ctx context.Context) (<-chan proto.Event, error) {
	ch := make(chan proto.Event)
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch, nil
}

// TestSameAgentsTreatsEqualAnswersAsOne (M60-B9): Expand is a pointer so that
// silence ("this hub predates the question") stays distinguishable from "no".
// Two answers that carry the same value must still compare equal, or every
// /agents poll would rebuild the sidebar for nothing.
func TestSameAgentsTreatsEqualAnswersAsOne(t *testing.T) {
	yes, yes2, no := true, true, false
	if !sameAgents(
		[]hubAgent{{Name: "codex", Primary: true, Expand: &yes}},
		[]hubAgent{{Name: "codex", Primary: true, Expand: &yes2}},
	) {
		t.Fatal("two agents saying the same thing are the same agent")
	}
	if sameAgents(
		[]hubAgent{{Name: "codex", Expand: &yes}},
		[]hubAgent{{Name: "codex", Expand: &no}},
	) {
		t.Fatal("true and false are different answers")
	}
	if sameAgents(
		[]hubAgent{{Name: "codex", Expand: &yes}},
		[]hubAgent{{Name: "codex"}}, // an older hub: the key is absent
	) {
		t.Fatal("silence is not the same answer as yes")
	}
}

func (f *hubFake) List(context.Context, agent.ListOptions) ([]proto.Session, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.sessions, nil
}

func (f *hubFake) Transcript(_ context.Context, id string, cur agent.Cursor, _ int) ([]proto.Event, agent.Cursor, error) {
	f.mu.Lock()
	f.expands = append(f.expands, cur.Expand)
	f.mu.Unlock()
	base := f.events
	if cur.Expand {
		if e, ok := f.expanded[id]; ok {
			base = map[string][]proto.Event{id: e}
		}
	}
	events, ok := base[id]
	if !ok {
		return nil, cur, hub.ErrNotFound
	}
	next := cur
	if len(events) > 0 {
		next.SinceID = events[len(events)-1].ID
	}
	return events, next, nil
}

func (f *hubFake) Send(_ context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	f.mu.Lock()
	f.sent = append(f.sent, req)
	f.mu.Unlock()
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	id := req.SessionID
	if req.New {
		id = "hub-new-session"
	}
	return &agent.SendResult{
		SessionID: id,
		Text:      "OK",
		Events: []proto.SendEvent{
			{Type: proto.EventAssistantText, Frame: "text", Text: "OK"},
			{Type: proto.EventTurnResult, Frame: "result", Text: "OK"},
		},
	}, nil
}

func (f *hubFake) Search(_ context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	f.mu.Lock()
	f.searches = append(f.searches, fmt.Sprintf("%s|%d", query, opt.Limit))
	f.mu.Unlock()
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	return f.hits, nil
}

// AuthHint is the adapter's explanation of a refused credential, forwarded by
// the hub as the envelope's hint.
func (f *hubFake) AuthHint(error) string { return f.authHint }

func (f *hubFake) Interrupt(_ context.Context, id string) error {
	f.mu.Lock()
	f.interrupts = append(f.interrupts, id)
	f.mu.Unlock()
	return f.interruptErr
}

// stopped is what the adapter was asked to interrupt, in order.
func (f *hubFake) stopped() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.interrupts...)
}

// expandCalls is every transcript read's agent.Cursor.Expand, in order.
func (f *hubFake) expandCalls() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.expands...)
}

func (f *hubFake) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.searches...)
}

func (f *hubFake) turns() []agent.SendRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agent.SendRequest(nil), f.sent...)
}

// hubFixture is the fake backend the app tests read: two sessions, one with a
// transcript.
//
// It pushes by default (M96-S13): a hub whose adapter has an event subscription
// is the hermes/herdr shape, and a window over it keeps its feed. The other
// shape — no subscription at all, so `watch:false` — is set explicitly by the
// test that is about it (push_test.go), rather than being every test's default
// by accident.
func hubFixture() *hubFake {
	at := time.Now().Add(-3 * time.Minute)
	return &hubFake{
		pushes: true,
		sessions: []proto.Session{
			{ID: "s1", Agent: "hermes", Title: "Fix the build", Source: "gui", UpdatedAt: &at, Status: proto.StatusDone},
			{ID: "s2", Agent: "hermes", Title: "Ship it", Source: "tool", UpdatedAt: &at, Status: proto.StatusIdle},
		},
		events: map[string][]proto.Event{
			"s1": {
				{ID: 1, Type: proto.EventUserMessage, Role: "user", Text: "why is it red", Timestamp: at},
				{ID: 2, Type: proto.EventAssistantText, Role: "assistant", Text: "fixed it", Timestamp: at},
			},
		},
	}
}

// hubHandler builds the real hub over a fake backend, unhooked from any socket:
// newHubServer wraps it, and a test that needs to watch the window's requests
// (M95-S12 counts the pending-approvals reads) wraps the same handler itself.
func hubHandler(t *testing.T, backend *hubFake, token string) http.Handler {
	t.Helper()
	b := hub.Backend{Sessions: backend, Transcript: backend}
	if !backend.sendless {
		b.Sender = backend
	}
	if backend.approvals != nil {
		b.Approvals = backend.approvals
		// M58-H30: the same fake also answers a one-string request (sudo/secret),
		// so a hub over it serves the value shape the window's masked field uses.
		b.Replier = backend.approvals
	}
	if backend.authHint != "" {
		b.AuthHinter = backend
	}
	if backend.searchable {
		b.Searcher = backend
	}
	if backend.pushes {
		b.Watch = backend
	}
	if backend.interruptable {
		b.Interrupter = backend
	}
	if backend.cutsToolText {
		b.Expander = backend
	}
	srv, err := hub.New(b, hub.Options{Token: token, Version: "test"})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return srv
}

// newHubServer serves the real hub (internal/hub) over httptest with a fake
// backend: the client speaks the real endpoint shapes, and nothing leaves the
// process.
func newHubServer(t *testing.T, backend *hubFake, token string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(hubHandler(t, backend, token))
	t.Cleanup(server.Close)
	return server
}

// TestHTTPSourceReads is ①: sessions and transcript come back as proto values.
func TestHTTPSourceReads(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sessions, err := src.Sessions(ctx)
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if len(sessions) != 2 || sessions[0].ID != "s1" || sessions[0].Title != "Fix the build" {
		t.Fatalf("sessions = %+v, want the hub's two", sessions)
	}
	if sessions[0].Status != proto.StatusDone || sessions[0].UpdatedAt == nil {
		t.Errorf("session = %+v, want its status and timestamp decoded", sessions[0])
	}

	events, err := src.Transcript(ctx, "s1")
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 2 || events[1].Text != "fixed it" || events[1].Type != proto.EventAssistantText {
		t.Fatalf("events = %+v, want the hub's two", events)
	}

	if _, err := src.Transcript(ctx, "nope"); err == nil {
		t.Error("Transcript of an unknown session succeeded, want an error")
	}
}

// TestHTTPSourceExpandedAsksForTheUntruncatedRead is M57-H29: the hub's second
// read is expand=1, and it is a different request, not a different decoder — so
// the assertion is on the Expand the adapter behind the hub was asked, next to
// the longer body it answered with.
func TestHTTPSourceExpandedAsksForTheUntruncatedRead(t *testing.T) {
	at := time.Now()
	backend := &hubFake{
		sessions: []proto.Session{{ID: "s1", Agent: "codex", Title: "Long build", Source: "cli", UpdatedAt: &at}},
		events: map[string][]proto.Event{
			"s1": {{ID: 1, Type: proto.EventToolResult, Role: "tool", ToolName: "bash", Text: "first line…"}},
		},
		expanded: map[string][]proto.Event{
			"s1": {{ID: 1, Type: proto.EventToolResult, Role: "tool", ToolName: "bash", Text: "first line\nsecond line"}},
		},
	}
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	trimmed, err := src.Transcript(ctx, "s1")
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(trimmed) != 1 || !strings.HasSuffix(trimmed[0].Text, "…") {
		t.Fatalf("trimmed = %+v, want the adapter's cut body", trimmed)
	}
	full, err := src.TranscriptExpanded(ctx, "s1")
	if err != nil {
		t.Fatalf("TranscriptExpanded: %v", err)
	}
	if len(full) != 1 || full[0].Text != "first line\nsecond line" {
		t.Fatalf("expanded = %+v, want the whole body", full)
	}
	if got := backend.expandCalls(); !reflect.DeepEqual(got, []bool{false, true}) {
		t.Errorf("adapter Expand values = %v, want [false true]", got)
	}
}

// TestHTTPSourceSend is ①'s write half: a resume and a new session, with the
// turn's events delivered through OnEvent and its text taken from the result
// frame.
func TestHTTPSourceSend(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	var streamed []proto.SendEvent
	res, err := src.Send(context.Background(), SendRequest{
		SessionID: "s1",
		Text:      "reply with exactly: OK",
		OnEvent:   func(ev proto.SendEvent) error { streamed = append(streamed, ev); return nil },
	})
	if err != nil {
		t.Fatalf("Send (resume): %v", err)
	}
	if res.SessionID != "s1" || res.Text != "OK" {
		t.Errorf("resume = %+v, want s1 / OK", res)
	}
	if len(streamed) != 2 || streamed[1].Type != proto.EventTurnResult {
		t.Errorf("streamed = %+v, want the turn's two frames", streamed)
	}

	res, err = src.Send(context.Background(), SendRequest{New: true, Cwd: "/tmp/roost-probe", Text: "hi"})
	if err != nil {
		t.Fatalf("Send (new): %v", err)
	}
	if res.SessionID != "hub-new-session" || res.Text != "OK" {
		t.Errorf("new = %+v, want the id the hub created", res)
	}

	turns := backend.turns()
	if len(turns) != 2 {
		t.Fatalf("the hub ran %d turns, want 2", len(turns))
	}
	if turns[0].SessionID != "s1" || turns[0].New || turns[0].Text != "reply with exactly: OK" {
		t.Errorf("resume turn = %+v", turns[0])
	}
	if !turns[1].New || turns[1].Cwd != "/tmp/roost-probe" || turns[1].Text != "hi" {
		t.Errorf("new turn = %+v, want New in /tmp/roost-probe", turns[1])
	}
}

// TestHTTPSourceSendError is the hub's own error envelope reaching the client as
// a sentence: 502 keeps the hub's message (the project's rule is to report the
// failure as it is).
func TestHTTPSourceSendError(t *testing.T) {
	backend := hubFixture()
	backend.sendErr = errors.New("hermes: chat exited 1: boom")
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	_, err := src.Send(context.Background(), SendRequest{SessionID: "s1", Text: "hi"})
	if err == nil {
		t.Fatal("Send succeeded, want the hub's failure")
	}
	if !strings.Contains(err.Error(), "hermes: chat exited 1: boom") {
		t.Errorf("error = %q, want the hub's message in it", err)
	}
}

// TestHTTPSourceUnauthorized is ②: a wrong token is one clear sentence, not a
// status code.
func TestHTTPSourceUnauthorized(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")

	for _, token := range []string{"wrong", ""} {
		src := newHTTPSource(hubConfig{URL: server.URL, Token: token})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		sessions, err := src.Sessions(ctx)
		cancel()
		if err == nil {
			t.Fatalf("token %q: Sessions succeeded, want 401", token)
		}
		if got := err.Error(); got != "hub rejected the token" {
			t.Errorf("token %q: error = %q, want %q", token, got, "hub rejected the token")
		}
		if sessions != nil {
			t.Errorf("token %q: sessions = %+v, want nil", token, sessions)
		}
	}
}

// TestHTTPSourceUnreachable is ③: nothing listening is "hub unreachable: addr".
func TestHTTPSourceUnreachable(t *testing.T) {
	// A port that was open a moment ago and is closed now: the kernel refuses
	// the connection instead of the test waiting on a timeout.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	src := newHTTPSource(hubConfig{URL: "http://" + addr, Token: "tok"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err = src.Sessions(ctx)
	if err == nil {
		t.Fatal("Sessions succeeded against a closed port")
	}
	if got := err.Error(); got != "hub unreachable: "+addr {
		t.Errorf("error = %q, want %q", got, "hub unreachable: "+addr)
	}
}

// TestHTTPSourceCancelIsNotAHubFailure: the Cancel button's context ends a turn
// with context.Canceled, so the app can say "Cancelled." instead of blaming the
// hub.
func TestHTTPSourceCancelIsNotAHubFailure(t *testing.T) {
	src := newHTTPSource(hubConfig{URL: "http://127.0.0.1:1", Token: "tok"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.Sessions(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestHTTPSourceUnavailableKeepsItsHint is the asymmetry this round closes, from
// the hub's side: a 503 service_unavailable means the hub is up and the agent's
// own service is not. The verdict is failed (the hub answered, so "start the
// hub" would be wrong advice), and the hint the hub handed over — the copyable
// command that fixes it — has to survive to the window; dropping it left the
// error line saying "unavailable" with nothing to do about it.
func TestHTTPSourceUnavailableKeepsItsHint(t *testing.T) {
	backend := hubFixture()
	backend.listErr = &hub.UnavailableError{
		Err:  errors.New("hermes: cannot reach http://127.0.0.1:9119"),
		Hint: "start it with: hermes serve",
	}
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := src.Sessions(ctx)
	if err == nil {
		t.Fatal("Sessions succeeded, want the hub's 503")
	}
	for _, want := range []string{"hermes: cannot reach", "start it with: hermes serve"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q in it", err, want)
		}
	}
	var ue *unavailableError
	if !errors.As(err, &ue) {
		t.Fatalf("error = %T, want *unavailableError", err)
	}
	if got := connStateOfErr(err); got != connFailed {
		t.Errorf("connStateOfErr(503) = %v, want failed", got)
	}
}

// TestHTTPSourceUpstreamRefusalKeepsItsHint is M26-H12's blind spot 2 closed
// from the client's side: a browser (and any window on a hub channel) can only
// reach the agent through the hub, so the hub's forwarded sentence is the only
// guidance it will ever get for a refused credential. Before this round the hint
// was parsed and dropped for everything but the 503, so the window showed
// "hub failed (502 Bad Gateway): HTTP 401: Unauthorized" and stopped.
func TestHTTPSourceUpstreamRefusalKeepsItsHint(t *testing.T) {
	backend := hubFixture()
	backend.listErr = errors.New(`HTTP 401: Unauthorized (body: {"error":"unauthenticated","reason":"no_cookie","login_url":"/login"})`)
	backend.authHint = "this service wants an interactive login (auth_providers: basic · login_url: /login) — " +
		"start a second instance: HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port 9120 --skip-build"
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := src.Sessions(ctx)
	if err == nil {
		t.Fatal("Sessions succeeded, want the hub's 502")
	}
	for _, want := range []string{"HTTP 401", "interactive login", "hermes serve --port 9120"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q in it", err, want)
		}
	}
	// The verdict must not change: the hub answered, and it is not a rejected
	// hub token (that is the one thing 401 from the hub itself means).
	if got := connStateOfErr(err); got != connFailed {
		t.Errorf("connStateOfErr(502 with hint) = %v, want failed", got)
	}
	var ue *unauthorizedError
	if errors.As(err, &ue) {
		t.Errorf("error = %T, want plain upstream failure (a 401 from the agent is not a hub token rejection)", err)
	}
}
