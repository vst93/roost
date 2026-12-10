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
	// A conversation with no pending question: the first one asks for an answer,
	// and a send is refused until it has one.
	_, other := twoSessions(t, a)
	a.open(other)
	waitLoad(t, a)
	// A frame first, so the list has a geometry to draw into.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	const text = "make the upload test deterministic"
	a.composer = text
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
