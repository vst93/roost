package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// A terminal copy says so, in the same place every other transient message
// does: centred near the bottom, above the composer.
//
// The terminal is where it matters most. A drag selects, and whether that also
// copied is invisible — the selection looks identical either way. Ghostty's
// app-notifications=clipboard-copy exists for the same reason.
func TestACopyInTheTerminalSaysSo(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)

	a.noteTerminalCopy("some selected output")
	if len(a.toasts) != 1 {
		t.Fatalf("a copy left %d messages, want one", len(a.toasts))
	}
	if got := a.toasts[0].text; got != S("toast.copied") {
		t.Errorf("the message is %q, want %q", got, S("toast.copied"))
	}
	if a.toasts[0].err {
		t.Error("a successful copy is drawn as a failure")
	}

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	r, ok := tt.Find(S("toast.copied"))
	if !ok {
		t.Fatal("the copy message was not drawn")
	}
	// Near the bottom, not at the top: it belongs with the composer, where a
	// person's eyes already are after selecting text.
	if mid := r.Y + r.H/2; mid < 820/2 {
		t.Errorf("the copy message sits at y=%.0f, in the upper half of an 820-point window", mid)
	}
	if bottom := r.Y + r.H; bottom > 820 {
		t.Errorf("the copy message ends at %.0f, past the window", bottom)
	}
}

// An empty copy is not a copy. Programs clear the clipboard with an empty
// OSC 52 write, and reporting that would tell a person they copied nothing.
func TestAnEmptyCopySaysNothing(t *testing.T) {
	a := newTest(t)
	a.noteTerminalCopy("")
	a.noteTerminalCopy("   \n\t ")
	if len(a.toasts) != 0 {
		t.Errorf("an empty copy produced %d messages: %+v", len(a.toasts), a.toasts)
	}
}

// Every copy reports, not only the selection one: the keys and the context menu
// are copies a person asked for, and silence there is the same silence.
func TestEveryCopySourceReports(t *testing.T) {
	a := newTest(t)
	// The hook ignores its CopySource on purpose — that is the point — so this
	// pins the decision rather than the plumbing: one call, one message, no
	// branch on how it happened.
	a.noteTerminalCopy("one")
	a.noteTerminalCopy("two")
	if len(a.toasts) != 2 {
		t.Errorf("%d copies produced %d messages, want one each", 2, len(a.toasts))
	}
}
