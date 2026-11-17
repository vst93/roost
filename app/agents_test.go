package main

// M20-H11: the window reads one of several agents a hub serves.
//
// The hub has served more than one adapter since M19-H10 (bare /api/v1/* for the
// primary, /api/v1/agents/{name}/… for the rest), but the window kept reading the
// primary: a hub started with `--agent codex --agent herdr` showed codex's
// sessions and no way to see herdr's. These tests are the two halves of closing
// that — the source follows the path prefix (①), and the sidebar switches agent
// with everything that belonged to the old one (②, ③) — plus the case that must
// not regress: one agent is no selector at all (④).

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// newAgentHubServer serves a hub with a named primary and one mounted agent per
// map entry. The mounted fixtures are returned so a test can look at what was
// sent to the right one.
func newAgentHubServer(t *testing.T, primary *hubFake, primaryName, token string, mounted map[string]*hubFake) *httptest.Server {
	t.Helper()
	agents := make(map[string]hub.Backend, len(mounted))
	for name, fake := range mounted {
		agents[name] = agentBackend(fake)
	}
	srv, err := hub.New(
		agentBackend(primary),
		hub.Options{Token: token, Version: "test", PrimaryName: primaryName, Agents: agents},
	)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	return server
}

// agentBackend is what a hubFake offers the hub. The capability bits are wired
// the way internal/cli does it (a type assertion per capability), so a test can
// give two agents *different* answers — which is the only way the per-agent
// half of a capability can be observed (M60-B9: "/api/v1/agents" is per agent).
func agentBackend(f *hubFake) hub.Backend {
	b := hub.Backend{Sessions: f, Transcript: f}
	// M94-S11: Sender is gated the same way internal/cli now gates it.
	if !f.sendless {
		b.Sender = f
	}
	if f.interruptable {
		b.Interrupter = f
	}
	if f.searchable {
		b.Searcher = f
	}
	if f.cutsToolText {
		b.Expander = f
	}
	// M96-S13: herdr does have an event subscription, so the mounted adapter in
	// these tests does too — the window then keeps its feed after the switch.
	if f.pushes {
		b.Watch = f
	}
	return b
}

// mountedFixture pushes like the herdr adapter it stands for (M6-H3 gives it a
// Watch), so switching to it does not silently cost the window its feed.
//
// mountedFixture is a second adapter with one session of its own, so a swapped
// list is recognisable by its contents and not only by its length.
func mountedFixture() *hubFake {
	at := time.Now().Add(-time.Minute)
	return &hubFake{
		pushes: true,
		sessions: []proto.Session{
			{ID: "h1", Agent: "herdr", Title: "herdr session", Source: "tui", UpdatedAt: &at, Status: proto.StatusWorking},
		},
		events: map[string][]proto.Event{
			"h1": {{ID: 1, Type: proto.EventUserMessage, Role: "user", Text: "from herdr", Timestamp: at}},
		},
	}
}

// TestHTTPSourceAgentPrefix is ①: a source built for a mounted agent reads that
// agent's paths, and the primary is untouched by it.
func TestHTTPSourceAgentPrefix(t *testing.T) {
	primary := hubFixture()
	mounted := map[string]*hubFake{"herdr": mountedFixture()}
	server := newAgentHubServer(t, primary, "codex", "tok", mounted)
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	list, err := src.Agents(ctx)
	if err != nil {
		t.Fatalf("Agents: %v", err)
	}
	if len(list) != 2 || list[0].Name != "codex" || !list[0].Primary || list[1].Name != "herdr" || list[1].Primary {
		t.Fatalf("agents = %+v, want codex primary then herdr", list)
	}

	// The primary: unchanged, two sessions.
	if got, err := src.Sessions(ctx); err != nil || len(got) != 2 {
		t.Fatalf("primary sessions = %d, %v; want 2", len(got), err)
	}
	// The mounted agent: its own one session, and its own transcript.
	herdr := src.forAgent("herdr")
	if herdr.agent != "herdr" || src.agent != "" {
		t.Fatalf("forAgent mutated the original: %q / %q", herdr.agent, src.agent)
	}
	got, err := herdr.Sessions(ctx)
	if err != nil {
		t.Fatalf("mounted sessions: %v", err)
	}
	if len(got) != 1 || got[0].Title != "herdr session" {
		t.Fatalf("mounted sessions = %+v, want the herdr one", got)
	}
	events, err := herdr.Transcript(ctx, "h1")
	if err != nil || len(events) != 1 || events[0].Text != "from herdr" {
		t.Fatalf("mounted transcript = %+v, %v", events, err)
	}
	// A turn on the mounted agent runs there, not on the primary.
	res, err := herdr.Send(ctx, SendRequest{SessionID: "h1", Text: "go"})
	if err != nil {
		t.Fatalf("mounted send: %v", err)
	}
	if res.SessionID != "h1" {
		t.Fatalf("mounted send answered %q", res.SessionID)
	}
	if turns := mounted["herdr"].turns(); len(turns) != 1 || turns[0].Text != "go" {
		t.Fatalf("herdr turns = %+v, want one", turns)
	}
	if turns := primary.turns(); len(turns) != 0 {
		t.Fatalf("primary got %d turns, want none", len(turns))
	}
	// The mounted transcript of an id the primary owns is a 404, not a fallback.
	if _, err := herdr.Transcript(ctx, "s1"); err == nil {
		t.Fatal("the mounted agent answered the primary's session id")
	}
}

// TestAppSwitchesAgent is ② at the UI level: the sidebar lists the hub's agents,
// and pressing one switches the window to it — list, transcript and selection.
func TestAppSwitchesAgent(t *testing.T) {
	primary := hubFixture()
	mounted := map[string]*hubFake{"herdr": mountedFixture()}
	server := newAgentHubServer(t, primary, "codex", "tok", mounted)

	// newApp with a config whose hub is known: the source is built from it, so
	// the window starts on the primary exactly as a saved hub does.
	cfg := webConfig(getenvFrom(map[string]string{
		"ROOST_HUB":   server.URL,
		"ROOST_TOKEN": "tok",
	}), &fakeStore{})
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	// The agent list is a second request: the sessions landing first is normal.
	a.WaitFor(agentsLabel)
	a.Expect("Fix the build", "codex", "herdr")

	// The old agent's session was on screen; it must not be after the switch.
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	// Text typed for the primary must not survive the switch: it would be one
	// press away from being sent to another agent.
	a.Type(placeholder, "meant for codex")
	a.Tap("herdr")
	a.WaitFor("herdr session")
	if got := fieldText(t, a); got != "" {
		t.Errorf("the field after switching agent = %q, want empty", got)
	}
	a.Expect("1 session")
	a.ExpectNo("Fix the build", "Ship it", "why is it red")

	// The channels in play: same hub, same token, and the mounted agent's data.
	// M152-C4: the tag names which of the two adapters is on screen, because a
	// hub serving `herdr` and `herdr-core` is two channels behind one address
	// and the sidebar that says so is collapsed on a phone.
	a.Expect(hubLabelPrefix + endpointAddr(server.URL) + agentSeparator + "herdr")
	a.Tap("herdr session")
	a.WaitFor("from herdr")

	// Back to the primary: the list is the primary's again, and so is the tag.
	a.Tap("codex")
	a.WaitFor("2 sessions")
	a.Expect("Fix the build", "Ship it")
	a.Expect(hubLabelPrefix + endpointAddr(server.URL) + agentSeparator + "codex")
}

// TestAppOneAgentHasNoSelector is ④: a hub with one adapter shows no switch. Its
// name is not a control when it is the only thing there is.
func TestAppOneAgentHasNoSelector(t *testing.T) {
	backend := hubFixture()
	srv, err := hub.New(
		hub.Backend{Sessions: backend, Transcript: backend, Sender: backend},
		hub.Options{Token: "tok", Version: "test", PrimaryName: "hermes"},
	)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)

	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})
	var s *state
	a := uitest.Mount(t, func() ui.Node { s = newState(appConfig{src: src}); return s.view() },
		uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	// The selector's absence is only a fact once the hub has answered the agent
	// list: the section is hidden for a list of one, not for a list not yet read.
	waitAgentCount(t, a, s, 1)
	a.WaitFor("2 sessions")
	a.ExpectNo(agentsLabel, "hermes")
}

// waitAgentCount waits until the window holds n agents from the hub.
//
// It has to settle, not sleep (M72-B14): the agent list is posted back with
// ui.Post, and the fake host runs posted work only when the test settles or
// waits. A loop of `Peek()` + `Sleep` therefore cannot observe the arrival it
// is waiting for — it only passed when a previous WaitFor happened to drain the
// same post, which is exactly the runner flake of M71-D7
// ("the window holds 0 agents, want 1").
func waitAgentCount(t *testing.T, a *uitest.App, s *state, n int) {
	t.Helper()
	a.Until("the hub to list its agents", func() bool { return len(s.agents.Peek()) == n })
}

// TestAppWaitsForADelayedAgentList is that flake made reproducible: the hub
// answers the sessions read first and the agent list a second later, so the
// post lands *after* WaitFor("2 sessions") has settled. Without a waiting
// helper that settles, the agent list is never drained and the window holds no
// agent however long the test sleeps.
func TestAppWaitsForADelayedAgentList(t *testing.T) {
	backend := hubFixture()
	srv, err := hub.New(
		hub.Backend{Sessions: backend, Transcript: backend, Sender: backend},
		hub.Options{Token: "tok", Version: "test", PrimaryName: "hermes"},
	)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}

	// The delay is on the hub's side, after the sessions answer, because that
	// ordering is the whole point: a second is a hundred times the normal
	// settle time and a fifth of the deadline the broken helper used.
	const agentListDelay = time.Second
	var served sync.Once
	sessionsServed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sessions"):
			defer served.Do(func() { close(sessionsServed) })
		case strings.HasSuffix(r.URL.Path, "/agents"):
			select {
			case <-sessionsServed:
			case <-r.Context().Done():
				return
			}
			time.Sleep(agentListDelay)
		}
		srv.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})
	var s *state
	a := uitest.Mount(t, func() ui.Node { s = newState(appConfig{src: src}); return s.view() },
		uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	// The list must land late, or this test is not about the defect.
	if got := len(s.agents.Peek()); got != 0 {
		t.Fatalf("the agent list was already in before the wait: %d agent(s)", got)
	}
	waitAgentCount(t, a, s, 1)
	a.WaitFor("2 sessions")
	a.ExpectNo(agentsLabel, "hermes")
}

// TestAppHubWithoutAgentsEndpoint is the older-hub case: /api/v1/agents answers
// 404 (a roostd from before M19-H10). That is not a broken channel — the list
// loads, the window just has no agent to choose.
func TestAppHubWithoutAgentsEndpoint(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "tok") // no PrimaryName, no Agents
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.ExpectNo(agentsLabel, connectHubTitle)
}

// TestAgentFeedFollowsTheAgent is ③: a window reading a mounted agent listens to
// that agent's event stream. The hub gives every surface its own feed (M19-H10),
// so a primary's status frames must not be read as the mounted agent's.
func TestAgentFeedFollowsTheAgent(t *testing.T) {
	paths := make(chan string, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		paths <- r.URL.Path
		switch {
		case r.URL.Path == "/api/v1/agents":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"agents":[{"name":"codex","primary":true},{"name":"herdr"}],"count":2,"primary":"codex"}`)
		case strings.HasSuffix(r.URL.Path, "/sessions"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"sessions":[{"id":"h1","title":"herdr session","status":"working"}],"count":1}`)
		case strings.HasSuffix(r.URL.Path, "/events"):
			// A stream that says nothing and ends: the feed's reconnect loop is
			// not what this asserts, the path it connects to is.
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, ": ping\n\n")
		default:
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"}).forAgent("herdr")
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src, channel: channelHub, endpoint: server.URL}) },
		uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("1 session")

	deadline := time.After(3 * time.Second)
	events := ""
	for events == "" {
		select {
		case path := <-paths:
			// The one request outside the mounted agent's prefix is the list of
			// agents itself, which belongs to the hub and not to any agent.
			if path != "/api/v1/agents" && !strings.HasPrefix(path, "/api/v1/agents/herdr") {
				t.Fatalf("the window asked for %q, want the mounted agent's paths", path)
			}
			if strings.HasSuffix(path, "/events") {
				events = path
			}
		case <-deadline:
			t.Fatal("no event stream was opened for the mounted agent")
		}
	}
	if events != "/api/v1/agents/herdr/events" {
		t.Fatalf("events path = %q", events)
	}
}
