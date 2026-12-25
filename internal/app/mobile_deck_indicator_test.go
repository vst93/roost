package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// A split terminal deck shows a glass capsule with one dot per card at the
// left of the collapsed key dock row; the active card is a wide Accent pill.
// Switching cards moves it, expanding the dock hides it, and a single pane
// draws nothing.
func TestPhoneTerminalDeckIndicatorShowsCardPosition(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitDown)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	a.setTerminalKeysCollapsed(true)
	a.refresh()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()

	// The split focuses the new pane, the second card.
	ind, ok := tt.AccessNamed("2 / 2")
	if !ok {
		t.Fatalf("collapsed split dock has no deck indicator: %v", tt.AccessAll())
	}
	toggle, ok := tt.AccessNamed(S("terminal.keys"))
	if !ok {
		t.Fatal("collapsed dock lost its keyboard toggle")
	}
	// Same horizontal row: both centred on the same line.
	ic, tc := ind.Bounds.Y+ind.Bounds.H/2, toggle.Bounds.Y+toggle.Bounds.H/2
	if d := ic - tc; d < -2 || d > 2 {
		t.Errorf("indicator centre y=%g vs toggle y=%g, want within 2px", ic, tc)
	}
	// One wide pill (18) plus one dot (5) with Space4 gaps and Space8 padding.
	if want := float32(2*Space8 + 18 + Space4 + 5); ind.Bounds.W != want {
		t.Errorf("indicator width = %g, want %g for 2 dots", ind.Bounds.W, want)
	}

	a.switchMobileTerminalPane(1)
	a.refresh()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessNamed("1 / 2"); !ok {
		t.Fatalf("switching cards did not move the indicator: %v", tt.Texts())
	}

	a.setTerminalKeysCollapsed(false)
	a.refresh()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("1 / 2"); ok {
		t.Error("expanded key dock still shows the deck indicator")
	}
}

// A single-pane phone terminal has no deck indicator.
func TestPhoneTerminalWithoutSplitHasNoDeckIndicator(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	a.setTerminalKeysCollapsed(true)
	a.refresh()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("1 / 1"); ok {
		t.Error("single pane terminal shows a deck indicator")
	}
	if _, ok := tt.AccessNamed(S("terminal.keys")); !ok {
		t.Fatal("collapsed single pane dock lost its toggle")
	}
}
