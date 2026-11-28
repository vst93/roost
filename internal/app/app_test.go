package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// TestDraftsAreKeptPerSource is the rule that a draft typed against one
// connection never appears against another, even when both serve the same
// session id.
func TestDraftsAreKeptPerSource(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	aA := core.SessionKey{Source: "a", ID: "same"}
	aB := core.SessionKey{Source: "b", ID: "same"}

	a.selected, a.hasSel = aA, true
	a.composer = "half a reply for a"
	a.saveDraft()

	a.selected = aB
	a.restoreDraft(aB)
	if a.composer != "" {
		t.Fatalf("b saw a's draft: %q", a.composer)
	}
	a.composer = "b's own"
	a.saveDraft()

	a.selected = aA
	a.restoreDraft(aA)
	if a.composer != "half a reply for a" {
		t.Errorf("a's draft = %q", a.composer)
	}
	a.selected = aB
	a.restoreDraft(aB)
	if a.composer != "b's own" {
		t.Errorf("b's draft = %q", a.composer)
	}
}

// TestNewSessionStartsAndOpens checks the one write that is not a reply.
func TestNewSessionStartsAndOpens(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	before := len(a.client.Sessions())

	a.openNewChat()
	if !a.newChat.open {
		t.Fatal("the panel did not open on a source that can create")
	}
	if len(a.newChat.sources) == 0 {
		t.Fatal("no source offered")
	}
	a.newChat.text = "hello"
	a.newChat.cwd = "/tmp/x"
	a.startNewChat()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !a.newChat.open && a.hasSel {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a.newChat.open {
		t.Fatalf("the panel stayed open: %v", a.newChat.err)
	}
	if !a.hasSel {
		t.Fatal("the new session was not opened")
	}
	if got := len(a.client.Sessions()); got <= before {
		t.Errorf("sessions = %d, want more than %d", got, before)
	}
}

// TestNewSessionIsNotOfferedWithoutCapability keeps the entry honest.
func TestNewSessionIsNotOfferedWithoutCapability(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.Limited = core.CapList | core.CapRead })
	waitSessions(t, a)
	if got := a.client.Creatable(); len(got) != 0 {
		t.Errorf("a read-only source offered to start a session: %v", got)
	}
	a.openNewChat()
	if a.newChat.open {
		t.Error("the panel opened with no source that can create")
	}
}

// TestAFinishedReplyReplacesTheStreamedOne is the rule that a delta and the
// message.complete ending the same reply arrive under different ids, so
// matching on the id alone would show the answer twice.
func TestAFinishedReplyReplacesTheStreamedOne(t *testing.T) {
	a := newTest(t)
	a.hasSel = true
	a.selected = core.SessionKey{Source: "demo", ID: "s1"}

	// Three deltas, each with its own frame id, then the complete frame.
	for i, part := range []string{"Found ", "it: ", "a race."} {
		a.mergeEventLocked(core.Event{
			ID: "s1#1" + string(rune('0'+i)), Kind: core.EventMessage,
			Role: core.RoleAssistant, Text: part, Streaming: true,
		})
	}
	if len(a.transcript) != 1 {
		t.Fatalf("deltas made %d events, want 1", len(a.transcript))
	}
	if got := a.transcript[0].Text; got != "Found it: a race." {
		t.Errorf("streamed text = %q", got)
	}

	a.mergeEventLocked(core.Event{
		ID: "s1#99", Kind: core.EventMessage, Role: core.RoleAssistant,
		Text: "Found it: a race.", Streaming: false,
		Tokens: &core.Tokens{In: 10, Out: 5},
	})
	if len(a.transcript) != 1 {
		t.Fatalf("the complete frame appended a second reply: %d events", len(a.transcript))
	}
	got := a.transcript[0]
	if got.Streaming {
		t.Error("the reply is still marked streaming")
	}
	if got.Text != "Found it: a race." {
		t.Errorf("text = %q", got.Text)
	}
	if got.Tokens == nil || got.Tokens.Out != 5 {
		t.Errorf("tokens = %+v", got.Tokens)
	}
}

// TestAToolCallBetweenRepliesIsItsOwnEvent keeps the fold from swallowing a
// tool line into the reply above it.
func TestAToolCallBetweenRepliesIsItsOwnEvent(t *testing.T) {
	a := newTest(t)
	a.hasSel = true
	a.selected = core.SessionKey{Source: "demo", ID: "s1"}

	a.mergeEventLocked(core.Event{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "one", Streaming: true})
	a.mergeEventLocked(core.Event{ID: "e2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Text: "x"})
	a.mergeEventLocked(core.Event{ID: "e3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "two", Streaming: true})

	if len(a.transcript) != 3 {
		t.Fatalf("events = %d, want 3", len(a.transcript))
	}
	if a.transcript[0].Text != "one" || a.transcript[2].Text != "two" {
		t.Errorf("replies merged across the tool call: %q / %q", a.transcript[0].Text, a.transcript[2].Text)
	}
}

// TestReadingPositionIsRemembered is the rule that leaving a long conversation
// and coming back lands where the person was, not at the bottom.
func TestReadingPositionIsRemembered(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected, a.hasSel = k, true

	// Enough events that the transcript really scrolls: a list that fits has
	// nothing to keep a position in.
	for i := 0; i < 40; i++ {
		a.transcript = append(a.transcript, core.Event{
			ID: "e" + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			Kind: core.EventMessage, Role: core.RoleAssistant,
			Text: strings.Repeat("a line of the conversation. ", 4),
		})
	}
	// The list only knows where it is once it has laid out a frame, and a
	// scroll takes one more frame to land.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(1, ui.Start)
	tt.Frame()
	tt.Frame()
	a.saveReading()

	st := a.local.Get(k)
	if st.ScrollID == "" {
		t.Error("no reading position was kept")
	}
	if st.Follow {
		t.Error("a person who scrolled up is not following the end")
	}
}

// TestFollowingTheEndIsRemembered: a person who never scrolled up comes back at
// the end, which is where a chat belongs.
func TestFollowingTheEndIsRemembered(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected, a.hasSel = k, true
	a.transcript = []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "x"}}
	a.following = true
	a.list.FollowEnd = true
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.saveReading()
	if st := a.local.Get(k); !st.Follow {
		t.Error("following the end was not remembered")
	}
}
