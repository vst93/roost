package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// An agent error row must show its message in the conversation, not just a
// header or nothing at all.
func TestErrorEventShowsItsMessage(t *testing.T) {
	a := focusTestApp(t)
	e := core.Event{ID: "err", Kind: core.EventError, Role: core.RoleSystem, Text: "Error reading response: malformed server-sent event JSON."}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.eventRow(e, core.Event{}, a.proseWidth())
	}, 390, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("malformed server-sent event JSON") {
		t.Fatal("the error message is not visible in the transcript")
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
		a.eventRow(e, core.Event{}, a.proseWidth())
	}, 390, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("failure at startup") {
		t.Fatal("the long error body is not visible")
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}
