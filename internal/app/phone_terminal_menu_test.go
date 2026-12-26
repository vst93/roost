package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// openPhoneTerminalMenu taps the header's overflow button on a phone terminal
// page, where pane switcher, display settings and terminal actions live.
func openPhoneTerminalMenu(t *testing.T, tt *ui.Tester) {
	t.Helper()
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatalf("phone header has no overflow menu: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
}

// openPhoneTerminalStage opens the pane switcher from the overflow menu.
func openPhoneTerminalStage(t *testing.T, tt *ui.Tester) {
	t.Helper()
	openPhoneTerminalMenu(t, tt)
	if err := tt.Click(S("terminal.panes")); err != nil {
		t.Fatalf("overflow menu has no pane switcher: %v", err)
	}
	tt.Frame()
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
}

// openPhoneTerminalDisplay opens the quick display settings from the overflow.
func openPhoneTerminalDisplay(t *testing.T, tt *ui.Tester) {
	t.Helper()
	openPhoneTerminalMenu(t, tt)
	if err := tt.Click(S("terminal.display")); err != nil {
		t.Fatalf("overflow menu has no display settings: %v", err)
	}
	tt.Frame()
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
}

// The phone header's right cluster is the same on the chat and terminal pages:
// the overflow button then the desktop-style chat/terminal switch, which stays
// at the right edge with the same box in both modes.
func TestPhoneHeaderRightClusterIsStableAcrossChatAndTerminal(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	measure := func() (more, chat, term ui.Rect, width float32) {
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		tt.Frame()
		m, _ := tt.AccessByRole(ui.RoleButton, S("header.more"))
		c, _ := tt.AccessByRole(ui.RoleRadio, S("tab.chat"))
		tr, _ := tt.AccessByRole(ui.RoleRadio, S("tab.terminal"))
		return m.Bounds, c.Bounds, tr.Bounds, 390
	}
	more, chat, term, w := measure()
	// The switch is last: nothing sits to its right.
	if term.X+term.W > w-Space12+0.5 {
		t.Errorf("switch right edge %g, want at the window's right inset %g", term.X+term.W, w-Space12)
	}
	if more.X >= chat.X {
		t.Errorf("overflow at x=%g is not left of the switch at x=%g", more.X, chat.X)
	}
	// No stray per-page header keys: the pane switcher and display settings are
	// in the overflow menu, not header keys of their own.
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, gone := range []string{S("terminal.panes"), S("terminal.display")} {
		if _, ok := tt.AccessByRole(ui.RoleButton, gone); ok {
			t.Errorf("%q is still a visible header key on the chat page", gone)
		}
	}
	a.openTerminal()
	waitTerminal(t, a)
	moreT, chatT, termT, _ := measure()
	if moreT != more || chatT != chat || termT != term {
		t.Fatalf("right cluster moved between chat and terminal: chat=%v/%v/%v terminal=%v/%v/%v", more, chat, term, moreT, chatT, termT)
	}
}
