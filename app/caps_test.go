package main

// M91-S8: the window asks the hub what the agent can do *before* offering the
// control, not after a press comes back 501.
//
// `M90-S7` made /api/v1/agents honest: a capability bit that is `false` means the
// adapter was asked and cannot, a missing bit means nobody got to ask. The window
// decoded all of them and read none — so over a hub it drew a search field and a
// Stop button because *the hub itself* implements those interfaces, whatever the
// agent behind it does. Two controls, one shape: the person learned the truth by
// pressing (type a query, get 501; press Stop, get 501) when the hub had already
// said it.
//
// These tests are the three sides of that: an answered `false` is applied before
// any press (and nothing is sent), silence is still not a no, and the old
// press-time path stays for a channel with no /agents to ask.

import (
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// TestSearchFieldKnowsBeforeThePress: same hub, same client, only the agent's
// `search` bit differs. The field is inert with the reason under it in one case
// and usable in the other — and in neither does a query leave the window before
// somebody types one.
func TestSearchFieldKnowsBeforeThePress(t *testing.T) {
	for _, tc := range []struct {
		name       string
		searchable bool
	}{
		{name: "an agent with an index", searchable: true},
		{name: "an agent whose adapter has none", searchable: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := searchFixture()
			backend.searchable = tc.searchable
			if !tc.searchable {
				backend.hits = nil
			}
			srv := newHubServer(t, backend, "tok")
			src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
			a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

			a.WaitFor("2 sessions")
			a.Expect(searchPlaceholder)

			if !tc.searchable {
				// The answer arrives with /api/v1/agents, which is not part of the
				// list's load: wait for the reason instead of racing it.
				a.WaitFor(searchOffText)
			}
			if got, want := a.Disabled(searchPlaceholder), !tc.searchable; got != want {
				t.Fatalf("field disabled = %v, want %v: the hub answered search=%v for this agent",
					got, want, tc.searchable)
			}
			if got := backend.asked(); len(got) != 0 {
				t.Fatalf("the index was asked %v before anyone typed: a capability bit is not a query", got)
			}
			if tc.searchable {
				a.ExpectNo(searchOffText)
				// And the answer did not break the field: a typed query still works.
				a.Type(searchPlaceholder, "build")
				a.Submit(searchPlaceholder)
				a.WaitFor("build log excerpt second line")
				return
			}
			// The reason, in the same words the 501 leaves behind: the fact is the
			// same, only the round trip is gone.
			a.Expect(searchOffText)
		})
	}
}

// TestStopFollowsTheHubsInterruptBit: a working session over a hub. Whether Stop
// is drawn is the agent's answer, not the hub's interface — the hub implements
// Interrupter for every adapter it mounts.
func TestStopFollowsTheHubsInterruptBit(t *testing.T) {
	for _, tc := range []struct {
		name          string
		interruptable bool
	}{
		{name: "an agent that can be stopped", interruptable: true},
		{name: "an agent that cannot", interruptable: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := hubFixture()
			backend.sessions[0].Status = proto.StatusWorking
			backend.interruptable = tc.interruptable
			srv := newHubServer(t, backend, "tok")
			src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
			a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

			a.WaitFor("2 sessions")
			a.Tap("Fix the build")
			a.WaitFor("why is it red")

			if tc.interruptable {
				a.WaitFor(stopLabel)
				return
			}
			a.ExpectNo(stopLabel)
			if got := backend.stopped(); len(got) != 0 {
				t.Fatalf("the adapter was asked to stop %v; the hub had already said it cannot", got)
			}
		})
	}
}

// TestComposerFollowsTheHubsSendBit (M94-S11): the same hub, the same window,
// only the agent's `send` bit differs. A read-only adapter (claude, whose own
// Capabilities() has no send bit) must be said to be read-only *before* anyone
// types: the field is there and inert, the reason is under it, and no turn left
// the window. A writable one still sends.
func TestComposerFollowsTheHubsSendBit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sendable bool
	}{
		{name: "an adapter that can run a turn", sendable: true},
		{name: "a read-only adapter", sendable: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := hubFixture()
			backend.sendless = !tc.sendable
			// Not an external session: this test is about the send capability, and
			// the two-press confirmation would be a second thing in the way.
			backend.sessions[0].Source = "roost"
			srv := newHubServer(t, backend, "tok")
			src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
			a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

			a.WaitFor("2 sessions")
			a.Tap("Fix the build")
			a.WaitFor("why is it red")

			if tc.sendable {
				a.ExpectNo(sendOffText)
				if a.Disabled(placeholder) {
					t.Fatal("the composer is inert over an agent the hub said can send")
				}
				a.Type(placeholder, "hello")
				a.Tap(sendLabel)
				// The send is a goroutine and the reply bubble is replaced by the
				// re-read that follows the turn, so the evidence is the turn itself:
				// poll until the adapter was asked (a DOM wait would race the source).
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					if len(backend.turns()) > 0 {
						break
					}
				}
				if got := backend.turns(); len(got) != 1 {
					t.Fatalf("the turn reached the adapter %d times, want 1 (%+v)", len(got), got)
				}
				return
			}

			// The answer arrives with /api/v1/agents, which is not part of the list's
			// load: wait for the reason instead of racing it.
			a.WaitFor(sendOffText)
			if !a.Disabled(placeholder) {
				t.Error("the field is usable over a channel the hub said cannot send")
			}
			if got := backend.turns(); len(got) != 0 {
				t.Fatalf("the adapter was asked to run %v; the hub had already said it cannot", got)
			}
		})
	}
}

// TestAgentSilenceIsNotANo: the three shapes of "no answer" — a direct channel, a
// hub whose list has not landed, a hub that answered without this bit — all leave
// the optimistic state alone. Only a `false` moves a control, because only a
// `false` is something the hub said. This is the guard against absence collapsing
// into "cannot", which is the whole point of the tri-state wire (M90-S7).
func TestAgentSilenceIsNotANo(t *testing.T) {
	hub := newHTTPSource(hubConfig{URL: "http://127.0.0.1:1", Token: "tok"})

	t.Run("a direct channel", func(t *testing.T) {
		s := quietState(fixture())
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Search }); known || can {
			t.Errorf("agentBit = %v/%v, want silence", can, known)
		}
	})

	t.Run("a hub with no answer yet", func(t *testing.T) {
		s := quietState(hub)
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Search }); known || can {
			t.Errorf("agentBit = %v/%v, want silence", can, known)
		}
		// setSource put the field there (the hub implements Searcher); applying an
		// answer that never came must not make it inert.
		s.applyAgentCaps()
		if s.searchOff.Peek() {
			t.Error("silence made the field inert: an unknown answer is not a no")
		}
	})

	t.Run("a hub that omitted the bit", func(t *testing.T) {
		s := quietState(hub)
		s.agents.Set([]hubAgent{{Primary: true, Interrupt: boolPtr(true)}})
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Search }); known || can {
			t.Errorf("agentBit = %v/%v, want silence for the omitted search bit", can, known)
		}
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Interrupt }); !known || !can {
			t.Errorf("agentBit for the answered bit = %v/%v, want a true answer", can, known)
		}
	})
}

// quietState is a window's state with a source but nothing loaded: the
// capability answer is applied when a list lands, so this is exactly the silence
// case — and it needs no app loop, no network and no press.
func quietState(src Source) *state {
	s := newState(appConfig{})
	s.setSource(src)
	return s
}

// boolPtr is a tri-state bit's value in one word.
func boolPtr(v bool) *bool { return &v }

// TestCapabilitiesFollowTheAgentNotTheWindow (the M61-H31 lesson, applied to the
// other two bits): one hub whose two adapters disagree, one window pressing
// through codex → hermes → codex. The failure this exists to catch is a bit that
// latches — the current agent's answer applied to everyone, or an old answer
// that outlives the switch.
func TestCapabilitiesFollowTheAgentNotTheWindow(t *testing.T) {
	primary := searchFixture()  // codex-shaped: an index behind it
	mounted := mountedFixture() // herdr-shaped: no index, and a turn that cannot be stopped? it can
	mounted.searchable = false
	mounted.interruptable = false
	srv := newAgentHubServer(t, primary, "codex", "tok", map[string]*hubFake{"hermes": mounted})

	src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	a.WaitFor(agentsLabel)
	if a.Disabled(searchPlaceholder) {
		t.Fatal("the primary agent has an index; the field must be usable")
	}

	// The agent without one: inert before any press, with the reason.
	a.Tap("hermes")
	a.WaitFor("1 session")
	a.WaitFor(searchOffText)
	if !a.Disabled(searchPlaceholder) {
		t.Error("the field is usable over an agent the hub said has no index")
	}
	// And its working session gets no Stop, because the hub said it cannot stop.
	a.Tap("herdr session")
	a.WaitFor("from herdr")
	a.ExpectNo(stopLabel)

	// Back: the bits are the channel's, not the window's. No reload, no reconnect.
	a.Tap("codex")
	a.WaitFor("2 sessions")
	a.WaitGone(searchOffText)
	if a.Disabled(searchPlaceholder) {
		t.Error("the field stayed inert after switching back to an agent with an index")
	}
	a.ExpectNo(searchOffText)
}
