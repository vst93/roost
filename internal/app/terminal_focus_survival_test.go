package app

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func waitSent(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("sent %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("missing input %q", want)
	}
}

// A dialog over the terminal must give the keyboard back to the same grid when
// it closes. Readiness and overlay state used to remake the grid while the
// dialog was open, so the dialog's focus return pointed at a dead element and
// every later keystroke was lost.
func TestTerminalKeepsKeyboardAcrossAnOverlay(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachKeyboardFixture(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(p1)
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.term == nil || a.term.native == nil || !a.term.native.grid.Focused() {
		t.Fatalf("fresh terminal not focused: focusGrid=%v nativeFocused=%v", a.term.focusGrid, a.term.nativeFocused)
	}
	grid := a.term.native.grid
	tt.Type("a")
	tt.Frame()
	waitSent(t, f.sent, "w1:p1:a:")

	a.openShortcutHelp()
	tt.Frame()
	tt.Frame()
	if a.term.native.grid.ID() != grid.ID() || !grid.Valid() {
		t.Fatal("opening an overlay remade the terminal grid")
	}
	a.closeShortcutHelp()
	tt.Frame()
	tt.Frame()
	if !a.term.native.grid.Focused() {
		t.Fatalf("overlay close did not return the keyboard: focused=%v nativeFocused=%v focusGrid=%v", a.term.native.grid.Focused(), a.term.nativeFocused, a.term.focusGrid)
	}
	tt.Type("b")
	tt.Frame()
	waitSent(t, f.sent, "w1:p1:b:")

	// Error and connection readiness changes are grid state, not a remount.
	a.term.keyErr = errors.New("transient")
	a.refresh()
	tt.Frame()
	a.term.keyErr = nil
	a.refresh()
	tt.Frame()
	if a.term.native.grid.ID() != grid.ID() || !a.term.native.grid.Focused() {
		t.Fatalf("readiness change remade or unfocused the grid: valid=%v focused=%v", a.term.native.grid.Valid(), a.term.native.grid.Focused())
	}
	tt.Type("c")
	tt.Frame()
	waitSent(t, f.sent, "w1:p1:c:")
}

// The focused tile of a split screen keeps its grid through an overlay as
// well, and typing still reaches that tile when the dialog closes.
func TestSplitTerminalKeepsKeyboardAcrossAnOverlay(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	for _, id := range []string{"w1:p1", "w1:p2"} {
		key := core.SessionKey{Source: "herdr", ID: id}
		waitForApp(t, a, func() bool { return a.terms[key] != nil && !a.terms[key].readAt.IsZero() && a.terms[key].native != nil })
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	p2 := a.terms[core.SessionKey{Source: "herdr", ID: "w1:p2"}]
	if a.term != p2 || !p2.native.grid.Focused() {
		t.Fatalf("new pane not focused: term=%+v focused=%v", a.term, p2.native.grid.Focused())
	}
	gridID := p2.native.grid.ID()
	a.openShortcutHelp()
	tt.Frame()
	tt.Frame()
	a.closeShortcutHelp()
	tt.Frame()
	tt.Frame()
	if !a.terms[core.SessionKey{Source: "herdr", ID: "w1:p1"}].native.grid.Valid() ||
		p2.native.grid.ID() != gridID || !p2.native.grid.Focused() {
		t.Fatalf("split pane lost its grid or keyboard across the overlay: valid=%v focused=%v", p2.native.grid.Valid(), p2.native.grid.Focused())
	}
	tt.Type("z")
	tt.Frame()
	waitSent(t, f.sent, "w1:p2:z:")
}

// The phone's terminal is the same mounted TextClient across overlays; closing
// one keeps the soft keyboard on the terminal grid instead of leaving it dead.
func TestPhoneTerminalKeepsKeyboardAcrossAnOverlay(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("phone terminal grid missing")
	}
	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}
	tt.ClickAt(at)
	tt.Frame()
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); !st.Active {
		t.Fatal("double tapping the terminal did not focus it")
	}
	tt.Type("x")
	tt.Frame()
	waitMobileCondition(t, a, "typed before overlay", func() bool {
		return f.sentText() == "x"
	})
	term := a.term
	gridEl := term.mobile.grid
	a.openShortcutHelp()
	tt.Frame()
	tt.Frame()
	a.closeShortcutHelp()
	tt.Frame()
	tt.Frame()
	if a.term != term || term.mobile.grid.ID() != gridEl.ID() || !gridEl.Valid() {
		t.Fatal("phone overlay remade the terminal grid")
	}
	if st := tt.TextInputState(); !st.Active {
		t.Fatal("closing the overlay left the phone terminal unfocused")
	}
	tt.Type("y")
	tt.Frame()
	waitMobileCondition(t, a, "typed after overlay", func() bool {
		return f.sentText() == "xy"
	})
}
