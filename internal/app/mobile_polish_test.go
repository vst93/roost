package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The phone tab bar is a floating glass dock with visible labels, not a flat
// full-width desktop strip, and its selected pill stays inside the safe area.
func TestPhoneTabBarIsAFloatingLabelledDock(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{S("tab.sessions"), S("tab.chat"), S("tab.settings")} {
		info, ok := tt.AccessByRole(ui.RoleButton, want)
		if !ok {
			t.Fatalf("tab %q missing", want)
		}
		if info.Bounds.X <= 0 || info.Bounds.X+info.Bounds.W >= 390 {
			t.Errorf("tab %q spans x=%g..%g, want it inset inside the floating dock", want, info.Bounds.X, info.Bounds.X+info.Bounds.W)
		}
		if !tt.HasText(want) {
			t.Errorf("tab %q has no visible label: %v", want, tt.Texts())
		}
	}
}

// Opening a phone conversation starts a short page fade instead of swapping
// the whole screen in one frame.
func TestPhonePageNavigationFadesIn(t *testing.T) {
	a := phoneApp(t, "ios")
	a.showSessionList()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	row := sidebarSessionRows(a.sidebarFeed.Peek())[0].Session.Key()
	tt.ClickAt(rowCenter(a, row))
	tt.Frame()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening a conversation on a phone did not start a page transition")
	}
	first := cloneImage(tt.Image())
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the phone page transition never settled")
	}
	if changedRatio(first, tt.Image(), 4) == 0 {
		t.Fatal("the opened conversation looked the same on its first frame and after settling")
	}
}

// A phone dialog rises from the bottom edge instead of scaling from the middle
// of the screen, and carries a visible sheet grabber.
func TestPhoneSheetSlidesUpFromTheBottom(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	a.openShortcutHelp()
	tt.Frame()
	if _, ok := tt.AccessNamed(S("help.title")); !ok {
		t.Fatal("sheet did not open")
	}
	if !tt.Animating() {
		t.Fatal("opening a phone sheet did not start its arrival")
	}
	tt.Frame()
	first := cloneImage(tt.Image())
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the phone sheet arrival never settled")
	}
	if changedRatio(first, tt.Image(), 4) == 0 {
		t.Fatal("the phone sheet looked identical on arrival and at rest")
	}
	settled, _ := tt.AccessNamed(S("help.title"))
	if settled.Bounds.W != 390 {
		t.Errorf("phone sheet width = %g, want the full window", settled.Bounds.W)
	}
}

// The phone's settings index uses grouped glass cards with taller rows and an
// icon tile, while keeping the page navigation and 44-point targets intact.
func TestPhoneSettingsIndexUsesGroupedCards(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	sources, ok := tt.AccessByRole(ui.RoleButton, S("settings.sources"))
	if !ok {
		t.Fatal("settings index has no sources row")
	}
	if sources.Bounds.H < 56 {
		t.Errorf("sources row is %g high, want a roomy settings row", sources.Bounds.H)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("settings.appearance")); !ok {
		t.Fatal("settings index has no appearance row")
	}
	// Selecting a row still pushes the page.
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settingsRoot || a.settingsPage != settingsAppearancePage {
		t.Fatalf("settings row did not open its page: root=%v page=%v", a.settingsRoot, a.settingsPage)
	}
}

func rowCenter(a *App, k core.SessionKey) ui.Point {
	b := a.sidebarRows[k].Bounds()
	return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
}
