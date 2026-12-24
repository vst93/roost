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
// They get their own band above the sidebar identity row, which stays on the
// full-width row below them at every sidebar width; the conversation header
// and terminal stay at the window top. A title-bar change redraws immediately,
// including back to full screen.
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
	if brandBar.Y < bar.Bottom {
		t.Fatalf("sidebar brand shares the traffic-light band: brand=%+v controls end at %g", brandBar, bar.Bottom)
	}
	if abs32(brandBar.X-Space12) > .5 || abs32(optionsBar.X-(brandBar.X+brandBar.W+Space8)) > .5 {
		t.Fatalf("sidebar identity row lost its full-width layout: brand=%+v switch=%+v", brandBar, optionsBar)
	}
	if abs32(optionsBar.W-options.W) > .5 {
		t.Fatalf("sidebar switch narrowed under the traffic lights: %g -> %g", options.W, optionsBar.W)
	}
	if optionsBar.X+optionsBar.W > SidebarWidth {
		t.Fatalf("module switch overflows the sidebar: %+v", optionsBar)
	}
	// Back to full screen: the identity row returns to the top at once, with no click.
	tt.SetTitleBar(ui.TitleBar{})
	brandFull, ok := tt.Find("roost")
	if !ok {
		t.Fatal("sidebar brand missing after leaving full screen")
	}
	if abs32(brandFull.X-brand.X) > .5 || abs32(brandFull.Y-brand.Y) > .5 {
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

// The identity row has one shape at every sidebar width: always its own row
// below the controls, never squeezed beside them or switching layout midway.
func TestTrafficLightsUseOneIndependentRowAtEverySidebarWidth(t *testing.T) {
	for _, width := range []float32{SidebarMinWidth, SidebarWidth, SidebarMaxWidth} {
		a := newTest(t)
		t.Cleanup(a.client.Close)
		waitSessions(t, a)
		a.setSidebarWidth(width)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		bar := ui.TitleBar{Height: 32, Bottom: 28, Left: 76, ControlsLeft: 16}
		tt.SetTitleBar(bar)
		brand, ok := tt.Find("roost")
		if !ok {
			t.Fatalf("width %g: sidebar brand missing", width)
		}
		options, ok := tt.Find("Options")
		if !ok {
			t.Fatalf("width %g: module switch missing", width)
		}
		if brand.Y < bar.Bottom || abs32(brand.X-Space12) > .5 {
			t.Fatalf("width %g: identity row moved beside or into the controls: %+v", width, brand)
		}
		if options.X+options.W > width {
			t.Fatalf("width %g: module switch overflows the sidebar: %+v", width, options)
		}
	}
}

// Windows caption buttons share the top-right corner with the conversation
// header: both headers move below the caption band and stay aligned. Linux
// layouts that put GTK buttons on one side or both follow the same fields.
func TestRightSideCaptionButtonsKeepBothHeadersAligned(t *testing.T) {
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
	bar := ui.TitleBar{Height: 32, Right: 138, Bottom: 32}
	tt.SetTitleBar(bar)
	actionBar, ok := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll"))
	if !ok {
		t.Fatal("header action left after caption buttons appeared")
	}
	radio, ok := tt.AccessByRole(ui.RoleRadio, "Hermes")
	if !ok {
		t.Fatal("sidebar module switch missing after caption buttons appeared")
	}
	brand, ok := tt.Find("roost")
	if !ok {
		t.Fatal("sidebar brand missing after caption buttons appeared")
	}
	if actionBar.Bounds.Y < bar.Bottom || brand.Y < bar.Bottom {
		t.Fatalf("caption band not cleared: action=%+v brand=%+v band bottom=%g", actionBar.Bounds, brand, bar.Bottom)
	}
	if abs32(radio.Bounds.Y-actionBar.Bounds.Y) > .5 {
		t.Fatalf("sidebar switch and conversation actions are out of line: switch=%+v action=%+v", radio.Bounds, actionBar.Bounds)
	}
	if abs32(actionBar.Bounds.Y-(action.Bounds.Y+bar.Bottom)) > .5 {
		t.Fatalf("right header did not move exactly below the caption band: %g -> %g", action.Bounds.Y, actionBar.Bounds.Y)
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
