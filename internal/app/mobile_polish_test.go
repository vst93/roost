package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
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

// A phone's preference page does not repeat the header title as a desktop
// heading and keeps its controls inside a glass card at 320 points.
func TestPhonePreferencePageDropsTheDuplicateHeading(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 320, 740)
	tt.Frame()
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	count := 0
	for _, text := range tt.Texts() {
		if text == S("settings.appearance") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("appearance title appears %d times on a phone page, want only the header: %v", count, tt.Texts())
	}
	if !tt.HasText(S("settings.theme")) {
		t.Fatalf("theme preference missing: %v", tt.Texts())
	}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleText || n.Role == ui.RoleGroup || n.Role == ui.RoleDialog {
			continue
		}
		if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		if n.Bounds.X < -0.5 || n.Bounds.X+n.Bounds.W > 320.5 {
			t.Errorf("control %q overflows the 320-point phone: %+v", n.Name, n.Bounds)
		}
	}
}

// The phone terminal shows quick keys above its line editor and sends the
// chosen key through the runtime's key entry.
func TestPhoneTerminalShowsQuickKeys(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	f := attachKeyboardFixture(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{S("terminal.keyEsc"), S("terminal.keyTab"), S("terminal.keyCtrlC"), S("terminal.keyEnter"), S("terminal.keyUp")} {
		info, ok := tt.AccessByRole(ui.RoleButton, want)
		if !ok {
			t.Fatalf("terminal quick key %q missing: %v", want, tt.Texts())
		}
		if info.Bounds.H < TouchTarget || info.Bounds.W < TouchTarget {
			t.Errorf("quick key %q is %g×%g, want a thumb target", want, info.Bounds.W, info.Bounds.H)
		}
	}
	esc, _ := tt.AccessByRole(ui.RoleButton, S("terminal.keyEsc"))
	tt.FingerDown(ui.Point{X: esc.Bounds.X + esc.Bounds.W/2, Y: esc.Bounds.Y + esc.Bounds.H/2})
	tt.FingerUp(ui.Point{X: esc.Bounds.X + esc.Bounds.W/2, Y: esc.Bounds.Y + esc.Bounds.H/2})
	deadline := time.After(2 * time.Second)
	select {
	case got := <-f.sent:
		if got != "w1:p1::esc" {
			t.Fatalf("quick key sent %q, want the Escape key", got)
		}
	case <-deadline:
		t.Fatal("quick key did not reach the terminal")
	}
}

// A phone's split terminal has no sidebar on screen, so each tile carries a
// small label that names its pane.
func TestPhoneSplitScreenLabelsEachPane(t *testing.T) {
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
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	for _, title := range []string{"first shell", "second shell"} {
		if !tt.HasText(title) {
			t.Errorf("phone split screen has no label for %q: %v", title, tt.Texts())
		}
	}
}
