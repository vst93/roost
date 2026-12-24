package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func rectClose(a, b ui.Rect) bool {
	return abs32(a.X-b.X) < .5 && abs32(a.Y-b.Y) < .5 && abs32(a.W-b.W) < .5 && abs32(a.H-b.H) < .5
}

// A Mac window's traffic lights sit over the sidebar, not the conversation.
// They must not push the conversation header or the terminal down, and the
// sidebar's identity row moves beside them instead of below them when it fits.
// A title-bar change redraws immediately, including back to full screen.
func TestTrafficLightsKeepTheRightHeaderAndTerminalPut(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	action, ok := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll"))
	if !ok {
		t.Fatalf("header action missing: %v", tt.Texts())
	}
	brand, ok := tt.Find("roost")
	if !ok {
		t.Fatal("sidebar brand missing")
	}
	options, ok := tt.Find("Options")
	if !ok {
		t.Fatal("module switch missing")
	}
	bar := ui.TitleBar{Height: 32, Bottom: 28, Left: 76, ControlsLeft: 16}
	tt.SetTitleBar(bar)
	actionBar, ok := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll"))
	if !ok {
		t.Fatal("header action left after the title bar appeared")
	}
	if !rectClose(actionBar.Bounds, action.Bounds) {
		t.Fatalf("traffic lights moved the conversation header: %+v -> %+v", action.Bounds, actionBar.Bounds)
	}
	brandBar, ok := tt.Find("roost")
	if !ok {
		t.Fatal("sidebar brand left after the title bar appeared")
	}
	optionsBar, ok := tt.Find("Options")
	if !ok {
		t.Fatal("module switch left after the title bar appeared")
	}
	if abs32(brandBar.Y-brand.Y) > .5 || abs32(optionsBar.Y-options.Y) > .5 {
		t.Fatalf("sidebar identity row dropped below the traffic lights: brand %+v -> %+v, switch %+v -> %+v", brand, brandBar, options, optionsBar)
	}
	if brandBar.X < bar.Left+bar.ControlsLeft {
		t.Fatalf("brand starts at x=%g, inside the traffic lights (they end at %g)", brandBar.X, bar.Left+bar.ControlsLeft)
	}
	if optionsBar.X+optionsBar.W > SidebarWidth {
		t.Fatalf("module switch overflows the sidebar: %+v", optionsBar)
	}
	// Back to full screen: the row returns to the edge at once, with no click.
	tt.SetTitleBar(ui.TitleBar{})
	brandFull, ok := tt.Find("roost")
	if !ok {
		t.Fatal("sidebar brand missing after leaving full screen")
	}
	if abs32(brandFull.X-Space12) > .5 || abs32(brandFull.Y-brand.Y) > .5 {
		t.Fatalf("full screen did not restore the identity row immediately: %+v", brandFull)
	}
	if actionFull, ok := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll")); !ok || !rectClose(actionFull.Bounds, action.Bounds) {
		t.Fatalf("leaving full screen moved the conversation header: %+v -> %+v", action.Bounds, actionFull.Bounds)
	}
}

func TestTrafficLightsDoNotPushTerminalDown(t *testing.T) {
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
	tt.SetTitleBar(ui.TitleBar{Height: 32, Bottom: 28, Left: 76, ControlsLeft: 16})
	gridBar, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || gridBar.Bounds.H <= 0 {
		t.Fatalf("terminal grid missing after the title bar appeared: %v", tt.Texts())
	}
	if abs32(gridBar.Bounds.Y-grid.Bounds.Y) > .5 {
		t.Fatalf("traffic lights pushed the terminal down: grid y=%g -> %g", grid.Bounds.Y, gridBar.Bounds.Y)
	}
	if limit := Space4 + ToolbarHeight + Space8; gridBar.Bounds.Y > limit {
		t.Fatalf("terminal grid starts at y=%g, below the header limit %g", gridBar.Bounds.Y, limit)
	}
}

// At the minimum sidebar width the brand and switch no longer fit beside the
// traffic lights; they drop below them instead of overflowing.
func TestTrafficLightsDropTheIdentityRowAtTheMinimumSidebarWidth(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.setSidebarWidth(SidebarMinWidth)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	bar := ui.TitleBar{Height: 32, Bottom: 28, Left: 76, ControlsLeft: 16}
	tt.SetTitleBar(bar)
	brand, ok := tt.Find("roost")
	if !ok {
		t.Fatal("sidebar brand missing at the minimum width")
	}
	options, ok := tt.Find("Options")
	if !ok {
		t.Fatal("module switch missing at the minimum width")
	}
	if brand.Y < bar.Bottom || abs32(brand.X-Space12) > .5 {
		t.Fatalf("narrow sidebar did not drop the brand below the traffic lights: %+v", brand)
	}
	if options.X+options.W > SidebarMinWidth {
		t.Fatalf("module switch overflows the minimum sidebar: %+v", options)
	}
}

// Even with the identity row gone (one module), the toolbar must stay below
// the traffic lights rather than sliding under them.
func TestSingleModuleToolbarClearsTrafficLights(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.setSettings(func(s *store.Settings) {
		s.InventoryHidden = []string{"herdr", "history"}
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	bar := ui.TitleBar{Height: 32, Bottom: 28, Left: 76, ControlsLeft: 16}
	tt.SetTitleBar(bar)
	search, ok := tt.Find(S("header.search"))
	if !ok {
		t.Fatalf("search field missing: %v", tt.Texts())
	}
	if search.Y < bar.Bottom {
		t.Fatalf("toolbar starts at y=%g, under the traffic lights ending at %g", search.Y, bar.Bottom)
	}
}
