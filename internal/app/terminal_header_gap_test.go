package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The terminal glass sits just below the floating header, with no reserved
// status band pushing it down: the status line floats over the pane edge.
func TestTerminalPanelSitsBelowTheHeader(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	attachWorkspaceFixture(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || grid.Bounds.H <= 0 {
		t.Fatalf("terminal grid missing: %v", tt.Texts())
	}
	if limit := Space4 + ToolbarHeight + Space8; grid.Bounds.Y > limit {
		t.Errorf("terminal grid starts at y=%g, below the header limit %g: the gap returned", grid.Bounds.Y, limit)
	}
}
