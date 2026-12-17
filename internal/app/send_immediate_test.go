package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The message a person sends is on screen at once.
//
// The runtime reports it back on the next read, and that read can be a second
// later or more; a composer that only clears on the read looks like a key that did
// nothing, which is what made sending feel like waiting.
func TestASentMessageIsDrawnAtOnce(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	// A conversation that is not mid-turn: a send into a running turn is queued now,
	// which is a different path (see composer_queue_test.go).
	other := idleSession(t, a)
	a.open(other)
	waitLoad(t, a)
	// A frame first, so the list has a geometry to draw into.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	const text = "make the upload test deterministic"
	a.composer.Set(text)
	a.send()
	// The send is in flight; no read has returned it yet. Asked before a frame,
	// because a frame is what drains the read that would replace it.
	rows, _ := a.transcriptRows()
	for _, e := range rows {
		if e.ID == localSentID && e.Text == text {
			return
		}
	}
	t.Fatalf("the sent message is not drawn before the read returns; %d rows", len(rows))
}

// The read's own copy replaces the local one, whatever whitespace the runtime
// rewrote: keeping both would show the same words twice.
func TestTheLocalCopyIsRecognisedInTheRead(t *testing.T) {
	if !transcriptHasUserText([]core.Event{
		{ID: "a", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "sure"},
		{ID: "b", Kind: core.EventMessage, Role: core.RoleUser, Text: "hello   there"},
	}, "hello there") {
		t.Error("the read's copy was not recognised as the message that was sent")
	}
	if transcriptHasUserText([]core.Event{
		{ID: "b", Kind: core.EventMessage, Role: core.RoleUser, Text: "something else"},
	}, "hello there") {
		t.Error("an unrelated message was taken for the one that was sent")
	}
}

// idleSession is a conversation with nothing running, so a send goes out rather than
// waiting for a turn to end.
func idleSession(t *testing.T, a *App) core.SessionKey {
	t.Helper()
	for _, g := range a.groups() {
		for _, row := range g.Rows {
			k := row.Session.Key()
			if !a.turnBusy(k) && a.capsOf(k).Has(core.CapSend) && len(a.asksOf(k)) == 0 {
				return k
			}
		}
	}
	t.Fatal("the fixture has no idle conversation")
	return core.SessionKey{}
}

// A message sent in one conversation is drawn in that conversation and nowhere else.
//
// As one field on the window, a message sent in one conversation was drawn at the foot
// of every conversation opened before the read returned it — and if that read never
// came, the line stayed in all of them.
func TestASentMessageBelongsToItsConversation(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := idleSession(t, a)
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	const text = "this belongs to one conversation"
	a.composer.Set(text)
	a.send()

	// While the send is in flight, the message is in its own conversation.
	rows, _ := a.transcriptRows()
	found := false
	for _, e := range rows {
		if e.ID == localSentID && e.Text == text {
			found = true
		}
	}
	if !found {
		t.Fatal("the sent message is not in the conversation it was sent from")
	}

	// And not in any other. Opening another conversation must not show it.
	var other core.SessionKey
	for _, g := range a.groups() {
		for _, row := range g.Rows {
			if row.Session.Key() != k {
				other = row.Session.Key()
				break
			}
		}
		if other.ID != "" {
			break
		}
	}
	if other.ID == "" {
		t.Fatal("the fixture has only one conversation")
	}
	a.open(other)
	waitLoad(t, a)
	rows, _ = a.transcriptRows()
	for _, e := range rows {
		if e.ID == localSentID {
			t.Fatalf("the message sent in %v is drawn in %v", k, other)
		}
	}
}
