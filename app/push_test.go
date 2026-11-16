package main

// The push feed's own capability bit (M96-S13).
//
// /api/v1/agents has said `watch` since M19-H10, and until this round nobody
// read it. `watch:false` is not a limitation of the hub — every hub has the
// same feed — it is the adapter behind it: codex and claude have no event
// subscription to offer (their Capabilities() have no watch bit), so the hub's
// /events for such an agent is a heartbeat and nothing else, for as long as the
// window cares to hold it open. The window held it open forever, and every
// status on screen froze while the stream looked perfectly healthy.
//
// The two cases below differ in exactly one thing: the bit. Same fixture, same
// hub, same window. The honest behaviours are opposite:
//
//	watch:true   subscribe, and say nothing extra on the tag
//	watch:false  open nothing at all, and say `(no push)` on the channel tag so
//	             the frozen statuses are explained rather than mysterious
//
// The answer decides whether the request is made, so it is read *before* the
// connection (M97-S14). applyConfig starts the feed and then asks
// /api/v1/agents; the start holds the connection until that answer lands, and a
// `watch:false` answer leaves /events unopened — the zero in the no-push case
// below is the whole point. A hub that never answers (an endpoint older than
// M19-H10) leaves the bit unknown, and the feed opens anyway: silence is not a
// no (TestFeedOpensOnAHubWithoutAgents).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/hub"
)

func TestNoPushChannelIsNotListenedTo(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pushes bool
	}{
		{name: "an adapter with an event subscription", pushes: true},
		{name: "an adapter with none", pushes: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := hubFixture()
			backend.pushes = tc.pushes
			srv, events := newHubServerCounting(t, backend, "tok", "/events", nil)
			src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})

			a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
			a.WaitFor("2 sessions")

			addr := strings.TrimPrefix(srv.URL, "http://")
			tag := "hub · " + addr

			if tc.pushes {
				// The stream is the subscription: it must be open, and the tag
				// must not carry a limitation the hub did not state.
				settleUntil(t, a, "the feed to connect", func() bool { return events() >= 1 })
				a.Expect(tag)
				a.ExpectNo(tag + noPushSuffix)
				if st := liveWindow.Load(); st == nil || st.pushOff.Peek() {
					t.Fatal("a channel whose adapter pushes was marked as not pushing")
				}
				return
			}

			// The answer arrives before any connection is made, so the judgement is
			// the strong one: no /events request ever came, and the tag says why.
			a.Until("the hub's watch:false to land", func() bool {
				st := liveWindow.Load()
				return st != nil && st.pushOff.Peek()
			})
			a.Expect(tag + noPushSuffix)
			if st := liveWindow.Load(); st != nil {
				if done := st.liveStopped(); done != nil {
					t.Fatalf("a channel whose adapter has no push feed opened a stream anyway (%d request(s) to /events)", events())
				}
			}

			// And it stays quiet: no reconnect, no late attempt.
			if got := events(); got != 0 {
				t.Fatalf("the window sent %d request(s) to /events on a channel it had been told does not push", got)
			}
			time.Sleep(300 * time.Millisecond)
			if got := events(); got != 0 {
				t.Fatalf("the window opened %d stream(s) after the answer said there was nothing to hear", got)
			}
		})
	}
}

// TestPushTagOnlyOnAWorkingChannel pins the stacking rule: a channel that
// cannot be read at all keeps its own suffix, because the push bit comes from
// /api/v1/agents and an offline hub never answered it (channel.go's pushTag).
func TestPushTagOnlyOnAWorkingChannel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		state  connState
		pushes bool
		want   string
	}{
		{name: "working, pushes", state: connOK, pushes: true, want: "hub · h:1"},
		{name: "working, no push", state: connOK, pushes: false, want: "hub · h:1" + noPushSuffix},
		{name: "failed answer, no push", state: connFailed, pushes: false, want: "hub · h:1" + noPushSuffix},
		{name: "nothing answered", state: connUnreachable, pushes: false, want: "hub · h:1" + offlineSuffix},
		{name: "token refused", state: connUnauthorized, pushes: false, want: "hub · h:1" + tokenSuffix},
		{name: "no channel", state: connOK, pushes: false, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			label := "hub · h:1"
			if tc.want == "" {
				label = ""
			}
			if got := pushTag(stateTag(label, tc.state), tc.state, tc.pushes); got != tc.want {
				t.Fatalf("tag = %q, want %q", got, tc.want)
			}
		})
	}
}

// settleUntil settles the window and polls for a fact that the app posts
// nothing about — a request that must be made, or must never be. a.Until waits
// on a *post*, so on such a fact it would sleep out its whole timeout and only
// pass on the last settle.
func settleUntil(t *testing.T, a *uitest.App, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.Settle()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("waited 10s for %s", what)
}

// The fixture must be the shape the hub wires, or the `watch` bit it produces
// would be about a different interface than the one the hub asks.
var _ hub.Watcher = (*hubFake)(nil)

// TestFeedWaitsForTheAgentAnswer is the ordering half (M97-S14): the feed is
// not a fire-and-forget connect any more, it waits for /api/v1/agents. The hub
// below holds that answer until the test releases it, so "no /events request
// yet" is a fact and not a race: nothing on screen may have opened a stream
// while the one bit that decides whether the stream means anything is still in
// flight.
func TestFeedWaitsForTheAgentAnswer(t *testing.T) {
	backend := hubFixture() // pushes: the fixture's agent does have a feed
	release := make(chan struct{})
	var once sync.Once
	var asked atomic.Bool
	srv, events := newHubServerCounting(t, backend, "tok", "/events", func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/agents") {
			asked.Store(true)
			<-release
		}
	})
	closeRelease := func() { once.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)

	src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions") // the list is read, so the window is mounted
	settleUntil(t, a, "the window to ask which agent the hub serves", asked.Load)
	time.Sleep(300 * time.Millisecond)
	if got := events(); got != 0 {
		t.Fatalf("the window opened %d stream(s) before the hub said which agent it serves", got)
	}
	if st := liveWindow.Load(); st == nil || !st.liveWanted {
		t.Fatal("the feed was neither open nor held back waiting for the agent answer")
	}

	closeRelease()
	settleUntil(t, a, "the feed to start once the answer lands", func() bool { return events() >= 1 })
	if st := liveWindow.Load(); st != nil && st.liveWanted {
		t.Fatal("the feed was released and is still waiting")
	}
}

// TestFeedOpensOnAHubWithoutAgents is the other side of that rule: a hub built
// before M19-H10 answers /api/v1/agents with 404, and its feed is real. The
// held connection opens on the failure, because silence about `watch` is not a
// "no" — the same rule the other capability bits follow (M60-B9, M90-S7).
func TestFeedOpensOnAHubWithoutAgents(t *testing.T) {
	backend := hubFixture()
	inner := hubHandler(t, backend, "tok")
	var mu sync.Mutex
	reads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/agents") {
			http.NotFound(w, r) // the endpoint did not exist yet
			return
		}
		if strings.HasSuffix(r.URL.Path, "/events") {
			mu.Lock()
			reads++
			mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	events := func() int {
		mu.Lock()
		defer mu.Unlock()
		return reads
	}

	src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")

	settleUntil(t, a, "the feed to open on a hub that cannot answer /agents", func() bool { return events() >= 1 })
	if st := liveWindow.Load(); st != nil && st.pushOff.Peek() {
		t.Fatal("a 404 on /agents was read as 'this channel does not push'")
	}
}
