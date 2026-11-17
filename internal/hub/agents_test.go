package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// --- many agents in one hub (M19-H10) ------------------------------------

// twoAgents returns a hub whose primary agent answers "a" and whose mounted
// agent "herdr" answers "b", so every assertion can tell which one replied.
func twoAgents(t *testing.T, opt Options) (*Server, *fakeAdapter, *fakeAdapter) {
	t.Helper()
	primary := &fakeAdapter{sessions: []proto.Session{{ID: "a"}}}
	mounted := &fakeAdapter{
		sessions:   []proto.Session{{ID: "b"}},
		sendResult: &agent.SendResult{SessionID: "b"},
	}
	if opt.Token == "" {
		opt.Token = testToken
	}
	opt.PrimaryName = "hermes"
	opt.Agents = map[string]Backend{"herdr": {Sessions: mounted, Transcript: mounted, Sender: mounted}}
	s, err := New(Backend{Sessions: primary, Transcript: primary, Sender: primary}, opt)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return s, primary, mounted
}

func sessionIDs(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var body sessionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v (%s)", err, rec.Body.String())
	}
	ids := make([]string, 0, len(body.Sessions))
	for _, s := range body.Sessions {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestMountedAgentAnswersItsOwnBackend(t *testing.T) {
	s, primary, mounted := twoAgents(t, Options{})

	t.Run("primary keeps the bare paths", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if got := sessionIDs(t, rec); len(got) != 1 || got[0] != "a" {
			t.Fatalf("bare /sessions = %v, want [a]", got)
		}
	})

	t.Run("the mounted agent answers under its name", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/agents/herdr/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if got := sessionIDs(t, rec); len(got) != 1 || got[0] != "b" {
			t.Fatalf("/agents/herdr/sessions = %v, want [b]", got)
		}
	})

	t.Run("the primary is reachable by name too", func(t *testing.T) {
		// GET /api/v1/agents lists "hermes"; a client that then asks for
		// /agents/hermes/... must not get a 404.
		rec := request(t, s, http.MethodGet, "/api/v1/agents/hermes/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if got := sessionIDs(t, rec); len(got) != 1 || got[0] != "a" {
			t.Fatalf("/agents/hermes/sessions = %v, want [a]", got)
		}
	})

	t.Run("an unknown agent is 404, not the primary", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/agents/nope/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusNotFound)
		if !strings.Contains(rec.Body.String(), "no such agent") {
			t.Errorf("body = %s", rec.Body.String())
		}
	})

	t.Run("a name with no endpoint under it is 404", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/agents/herdr", testToken, "", nil)
		wantStatus(t, rec, http.StatusNotFound)
	})

	t.Run("send lands on the agent named in the path", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/agents/herdr/sessions/b/send", testToken, `{"text":"hi"}`, nil)
		wantStatus(t, rec, http.StatusOK)
		if got := mounted.lastSend(t); got.SessionID != "b" || got.Text != "hi" {
			t.Fatalf("mounted send = %+v", got)
		}
		primary.mu.Lock()
		defer primary.mu.Unlock()
		if len(primary.sends) != 0 {
			t.Fatalf("the primary agent was asked to send: %+v", primary.sends)
		}
	})

	t.Run("one token guards every agent", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/agents/herdr/sessions", "", "", nil)
		wantStatus(t, rec, http.StatusUnauthorized)
	})
}

func TestAgentsListReportsCapabilities(t *testing.T) {
	s, _, _ := twoAgents(t, Options{})
	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)

	var body agentsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body.Count != 2 || body.Primary != "hermes" {
		t.Fatalf("count=%d primary=%q body=%s", body.Count, body.Primary, rec.Body.String())
	}
	// The primary comes first: a client that just wants "the hub's own agent"
	// does not have to search.
	if body.Agents[0].Name != "hermes" || !body.Agents[0].Primary {
		t.Fatalf("first agent = %+v", body.Agents[0])
	}
	if body.Agents[1].Name != "herdr" || body.Agents[1].Primary {
		t.Fatalf("second agent = %+v", body.Agents[1])
	}
	for _, a := range body.Agents {
		// An adapter that opened answers every bit (true **or** false): silence
		// is reserved for the agent nobody could ask (M90-S7).
		if a.Send == nil || a.Watch == nil || a.Approvals == nil || a.Interrupt == nil || a.Search == nil {
			t.Errorf("%s capabilities = %+v, want every bit written (nil means nobody asked)", a.Name, a)
			continue
		}
		if !*a.Send || *a.Watch || *a.Approvals || *a.Interrupt {
			t.Errorf("%s capabilities = send:%v watch:%v approvals:%v interrupt:%v, want send only (the fakes have no watch/approvals)",
				a.Name, *a.Send, *a.Watch, *a.Approvals, *a.Interrupt)
		}
	}
}

// expandAdapter is a backend that answers the one fact /api/v1/agents cannot
// derive from an interface: does its own transcript read cut long tool bodies?
type expandAdapter struct {
	*fakeAdapter
	expands bool
}

func (e *expandAdapter) ExpandsTranscript() bool { return e.expands }

// TestAgentsListSaysWhichReadsCutToolBodies (M60-B9): the window offers a "full
// output" switch only over a channel whose plain read truncates. That is the
// adapter's fact, so the hub must carry it per agent: a codex-shaped agent on
// one surface and a hermes-shaped one on another have different answers.
func TestAgentsListSaysWhichReadsCutToolBodies(t *testing.T) {
	cuts := &expandAdapter{fakeAdapter: &fakeAdapter{sessions: []proto.Session{{ID: "a"}}}, expands: true}
	whole := &expandAdapter{fakeAdapter: &fakeAdapter{sessions: []proto.Session{{ID: "b"}}}}
	unknown := &fakeAdapter{sessions: []proto.Session{{ID: "c"}}}

	s, err := New(
		Backend{Sessions: cuts, Transcript: cuts, Sender: cuts, Expander: cuts},
		Options{Token: testToken, PrimaryName: "codex", Agents: map[string]Backend{
			"hermes": {Sessions: whole, Transcript: whole, Sender: whole, Expander: whole},
			"herdr":  {Sessions: unknown, Transcript: unknown, Sender: unknown},
		}},
	)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}

	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	var body agentsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	want := map[string]bool{"codex": true, "hermes": false, "herdr": false}
	if len(body.Agents) != len(want) {
		t.Fatalf("agents = %+v", body.Agents)
	}
	for _, a := range body.Agents {
		exp, ok := want[a.Name]
		if !ok || a.Expand == nil || *a.Expand != exp {
			t.Errorf("%s expand = %v, want %v (body %s)", a.Name, a.Expand, exp, rec.Body.String())
		}
	}
}

func TestMountedAgentApprovalsDoNotLeakToThePrimary(t *testing.T) {
	primary := &approvalAdapter{fakeAdapter: &fakeAdapter{}}
	mounted := &approvalAdapter{
		fakeAdapter: &fakeAdapter{},
		pending:     []proto.Approval{{RequestID: "req-1", Kind: "approval"}},
	}
	s, err := New(Backend{Sessions: primary, Transcript: primary, Sender: primary}, Options{
		Token: testToken, PrimaryName: "hermes",
		Agents: map[string]Backend{"herdr": {
			Sessions: mounted, Transcript: mounted, Sender: mounted, Approvals: mounted, Interrupter: mounted,
		}},
	})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}

	// The primary has no Approver, so its own endpoint still says 501 rather
	// than borrowing the mounted agent's map.
	rec := request(t, s, http.MethodGet, "/api/v1/approvals", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotImplemented)

	rec = request(t, s, http.MethodGet, "/api/v1/agents/herdr/approvals", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "req-1") {
		t.Fatalf("mounted approvals = %s", rec.Body.String())
	}

	rec = request(t, s, http.MethodPost, "/api/v1/agents/herdr/approvals/req-1", testToken, `{"choice":"once"}`, nil)
	wantStatus(t, rec, http.StatusOK)
	if len(mounted.approved) != 1 || mounted.approved[0] != "req-1=once" {
		t.Fatalf("mounted approved = %v", mounted.approved)
	}

	rec = request(t, s, http.MethodPost, "/api/v1/agents/herdr/sessions/b/interrupt", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if len(mounted.interrupt) != 1 {
		t.Fatalf("mounted interrupt = %v", mounted.interrupt)
	}
	// And the primary's interrupt is still unimplemented.
	rec = request(t, s, http.MethodPost, "/api/v1/sessions/a/interrupt", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotImplemented)
}

func TestMountedAgentEventsAcceptTokenInQuery(t *testing.T) {
	// EventSource cannot set a header, so the mounted stream must accept
	// ?token= exactly like the primary one. A missing heartbeat or a 401 here is
	// what a browser would show as "events: offline".
	s, _, _ := twoAgents(t, Options{Heartbeat: 50 * time.Millisecond})
	srv := httptest.NewServer(s)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// An unmounted agent name is refused before the stream starts.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/agents/nope/events?token="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown agent stream status = %d", resp.StatusCode)
	}

	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/agents/herdr/events?token="+testToken, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect mounted stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mounted stream status = %d", resp.StatusCode)
	}
	// The fakes have no Watch, so the feed cannot start: the stream says why in
	// a comment and stays alive (heartbeat + retry hint). Reading proves the
	// mounted stream was reached instead of a 404 or a body-less 200.
	buf := make([]byte, 512)
	n, err := resp.Body.Read(buf)
	if n == 0 {
		t.Fatalf("mounted stream body: %v", err)
	}
	got := string(buf[:n])
	for _, want := range []string{"watch unavailable", "retry: 3000", ": ping"} {
		if !strings.Contains(got, want) {
			t.Fatalf("mounted stream started with %q, want %q in it", got, want)
		}
	}
}

func TestMountedAgentHasItsOwnEventFeed(t *testing.T) {
	// Two producers, two streams: an event pushed by the mounted agent must not
	// appear on the primary's stream. This is what makes two agents on one hub
	// honest instead of "whatever the first watcher sent".
	primaryW := make(chan proto.Event, 1)
	mountedW := make(chan proto.Event, 1)
	primary := &watchAdapter{fakeAdapter: &fakeAdapter{}, ch: primaryW}
	mounted := &watchAdapter{fakeAdapter: &fakeAdapter{}, ch: mountedW}

	s, err := New(Backend{Sessions: primary, Transcript: primary, Sender: primary, Watch: primary}, Options{
		Token: testToken, PrimaryName: "hermes", Heartbeat: 50 * time.Millisecond,
		Agents: map[string]Backend{"herdr": {
			Sessions: mounted, Transcript: mounted, Sender: mounted, Watch: mounted,
		}},
	})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	srv := httptest.NewServer(s)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/agents/herdr/events?token="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer resp.Body.Close()

	// Let the subscription attach before pushing, so the event is not dropped by
	// a feed that had no client yet.
	time.Sleep(150 * time.Millisecond)
	primaryW <- proto.Event{Type: "status", SessionID: "from-primary"}
	mountedW <- proto.Event{Type: "status", SessionID: "from-mounted"}

	body := readUntil(t, resp.Body, "from-mounted", 3*time.Second)
	if strings.Contains(body, "from-primary") {
		t.Fatalf("the mounted stream carried the primary's event:\n%s", body)
	}
	// A stream is not a list: neither feed may have called List.
	for name, f := range map[string]*fakeAdapter{"primary": primary.fakeAdapter, "mounted": mounted.fakeAdapter} {
		f.mu.Lock()
		calls := len(f.listCalls)
		f.mu.Unlock()
		if calls != 0 {
			t.Errorf("%s feed listed sessions %d times", name, calls)
		}
	}
}

// watchAdapter is fakeAdapter with a Watch whose channel the test owns.
type watchAdapter struct {
	*fakeAdapter
	ch chan proto.Event
}

func (w *watchAdapter) Watch(ctx context.Context) (<-chan proto.Event, error) {
	out := make(chan proto.Event)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-w.ch:
				out <- ev
			}
		}
	}()
	return out, nil
}

// readUntil reads the stream until want shows up, and returns everything read.
func readUntil(t *testing.T, body interface{ Read([]byte) (int, error) }, want string, within time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(within)
	var sb strings.Builder
	buf := make([]byte, 1024)
	for time.Now().Before(deadline) {
		n, err := body.Read(buf)
		if n > 0 {
			sb.Write(buf[:n])
			if strings.Contains(sb.String(), want) {
				return sb.String()
			}
		}
		if err != nil {
			break
		}
	}
	t.Fatalf("stream never showed %q; got:\n%s", want, sb.String())
	return sb.String()
}

func TestNewRejectsBadAgentNames(t *testing.T) {
	ok := func() Backend { f := &fakeAdapter{}; return Backend{Sessions: f, Transcript: f, Sender: f} }
	refused := []string{"", "Hermes", "her dr", "-x", "a/b", "agents", strings.Repeat("a", 33)}
	for _, name := range refused {
		_, err := New(ok(), Options{Token: testToken, Agents: map[string]Backend{name: ok()}})
		if err == nil {
			t.Errorf("agent name %q was accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "not a URL-safe name") {
			t.Errorf("agent name %q error = %v", name, err)
		}
	}

	// The primary and a mounted agent cannot share a name: two surfaces would
	// answer the same path.
	if _, err := New(ok(), Options{Token: testToken, PrimaryName: "hermes",
		Agents: map[string]Backend{"hermes": ok()}}); err == nil {
		t.Error("primary/mounted name clash was accepted")
	}

	// A mounted backend must answer what every agent must answer, and the
	// message names which one is incomplete.
	_, err := New(ok(), Options{Token: testToken, Agents: map[string]Backend{"herdr": {Sessions: &fakeAdapter{}}}})
	if err == nil {
		t.Fatal("an incomplete mounted backend was accepted")
	}
	for _, want := range []string{"agent herdr:", "TranscriptReader is required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q in it", err, want)
		}
	}

	// No agents at all is still valid: a one-agent hub is unchanged.
	if _, err := New(ok(), Options{Token: testToken}); err != nil {
		t.Fatalf("single-agent hub: %v", err)
	}
}

// TestAgentsListNamesTheRuntime is M152-C4 on the wire: a hub that serves both
// herdr runtimes (the TUI's socket and the `hc` core) is two channels behind one
// address, and a client can only tell them apart if the hub says which runtime
// each adapter is. The word is the adapter's own (agent.RuntimeNamer); a hub that
// derived it from the name would be inventing a fact.
func TestAgentsListNamesTheRuntime(t *testing.T) {
	tui := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	core := &fakeAdapter{sessions: []proto.Session{{ID: "c1"}}}
	s, err := New(Backend{Sessions: tui, Transcript: tui, Sender: tui, Runtime: "tui"},
		Options{Token: testToken, PrimaryName: "herdr", Agents: map[string]Backend{
			"herdr-core": {Sessions: core, Transcript: core, Sender: core, Runtime: "core"},
			// An adapter that is the only runtime of its kind says nothing, and
			// the key is then absent rather than an empty string a client would
			// have to filter.
			"claude": {Sessions: core, Transcript: core},
			// A named agent that could not be opened has no adapter to ask.
			"codex": Unavailable(errors.New("codex: no sessions directory")),
		}})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)

	var body struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	want := map[string]string{"herdr": "tui", "herdr-core": "core"}
	for _, a := range body.Agents {
		name, _ := a["name"].(string)
		got, present := a["runtime"]
		if exp, ok := want[name]; ok {
			if !present || got != exp {
				t.Errorf("%s runtime = %v (present %v), want %q; body %s", name, got, present, exp, rec.Body.String())
			}
			continue
		}
		if present {
			t.Errorf("%s carries a runtime %v the adapter never named", name, got)
		}
	}
}
