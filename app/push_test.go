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
//	watch:false  close the stream the startup connect already opened, open no
//	             other, and say `(no push)` on the channel tag so the frozen
//	             statuses are explained rather than mysterious
//
// The startup order matters and is real: applyConfig starts the feed before
// /api/v1/agents is asked, so a no-push channel does open one connection first
// and closes it when the answer lands. That one request is the price of not
// making the feed wait on an answer that a hub older than M19-H10 may never
// give; what must not happen is staying on it.

import (
	"strings"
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
				waitUntil(t, "the feed to connect", func() bool { return events() >= 1 })
				a.Expect(tag)
				a.ExpectNo(tag + noPushSuffix)
				if st := liveWindow.Load(); st == nil || st.pushOff.Peek() {
					t.Fatal("a channel whose adapter pushes was marked as not pushing")
				}
				return
			}

			// The answer arrives after the startup connect, so the judgement is
			// "the stream is closed once the window knows", plus "no other one
			// was opened afterwards".
			waitUntil(t, "the hub's watch:false to close the feed", func() bool {
				st := liveWindow.Load()
				if st == nil || !st.pushOff.Peek() {
					return false
				}
				done := st.liveStopped()
				if done == nil {
					return true // nothing was ever opened, which is also fine
				}
				select {
				case <-done:
					return true
				default:
					return false
				}
			})
			a.Expect(tag + noPushSuffix)

			// The window is now quiet: no reconnect, no second attempt. This is
			// the half that a merely-cosmetic suffix would fail — a feed left
			// running would not add a request here either, which is why the
			// closed-stream judgement above is the load-bearing one.
			opened := events()
			time.Sleep(300 * time.Millisecond)
			if got := events(); got != opened {
				t.Fatalf("the window opened %d stream(s) then %d more on a channel with no push feed", opened, got-opened)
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

// waitUntil is a bounded poll for a fact that has no text on screen (a request
// that must not be made, a goroutine that must end).
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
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
