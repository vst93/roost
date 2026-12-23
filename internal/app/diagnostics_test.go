package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// An agent error row folds like a tool call row: the line is there, the body
// opens on a click, and the disclosure mode folds or opens it with the rest.
func TestErrorEventFoldsLikeToolRow(t *testing.T) {
	a := focusTestApp(t)
	e := core.Event{ID: "err", Kind: core.EventError, Role: core.RoleSystem, Text: "Error reading response: malformed server-sent event JSON."}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		ui.Dynamic(func() {
			a.rev.Get()
			a.eventRow(e, core.Event{}, a.proseWidth())
		})
	}, 390, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(S("event.error")) {
		t.Fatal("the error row is not shown in the transcript")
	}
	if tt.HasText("malformed server-sent event JSON") {
		t.Fatal("the error body is open before the row was clicked")
	}
	if err := tt.Click(S("event.error")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("malformed server-sent event JSON") {
		t.Fatal("opening the error row did not show its message")
	}
}

// The user's disclosure choice reaches error rows too: opening every detail
// shows the body without a click, and folding every detail closes it again.
func TestErrorEventFollowsDisclosureMode(t *testing.T) {
	a := focusTestApp(t)
	e := core.Event{ID: "err-mode", Kind: core.EventError, Role: core.RoleSystem, Text: "provider returned 521"}
	var tt *ui.Tester
	tt = ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		ui.Dynamic(func() {
			a.rev.Get()
			a.eventRow(e, core.Event{}, a.proseWidth())
		})
	}, 390, 820)
	tt.Frame()
	tt.Frame()
	a.contentMode = 1
	a.rev.Set(a.rev.Peek() + 1)
	tt.Frame()
	if !tt.HasText("provider returned 521") {
		t.Fatal("opening every detail did not open the error body")
	}
	a.contentMode = -1
	a.rev.Set(a.rev.Peek() + 1)
	tt.Frame()
	if tt.HasText("provider returned 521") {
		t.Fatal("folding every detail did not close the error body")
	}
}

// A long error message stays readable too: its body is clamped and scrollable
// instead of being folded into an empty header.
func TestLongErrorEventStillShowsBody(t *testing.T) {
	a := focusTestApp(t)
	text := "failure at startup\n" + stringsRepeat("detail line\n", 20)
	e := core.Event{ID: "err-long", Kind: core.EventError, Role: core.RoleSystem, Text: text}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		ui.Dynamic(func() {
			a.rev.Get()
			a.eventRow(e, core.Event{}, a.proseWidth())
		})
	}, 390, 820)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(S("event.error")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("failure at startup") {
		t.Fatal("the long error body is not visible after opening the row")
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}
