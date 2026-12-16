package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"testing"
	"time"
)

func TestQuickSettingsHoverKeepsPointerPathAndClickOpensSettings(t *testing.T) {
	a := newTestNoSource(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetVibrancy(true)
	tt.Frame()
	settings, ok := tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatal("settings button missing")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Queues"); ok {
		t.Fatal("queue shortcut is still next to settings")
	}
	x, y := settings.Bounds.X+settings.Bounds.W/2, settings.Bounds.Y+settings.Bounds.H/2
	tt.MoveTo(ui.Point{X: x, Y: y})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	light, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeLight"))
	if !ok || light.Bounds.Y < settings.Bounds.Y+settings.Bounds.H {
		t.Fatalf("appearance choices did not open below the gear: %+v", light.Bounds)
	}
	tt.MoveTo(ui.Point{X: x, Y: settings.Bounds.Y + settings.Bounds.H + 2})
	tt.MoveTo(ui.Point{X: light.Bounds.X + light.Bounds.W/2, Y: light.Bounds.Y + light.Bounds.H/2})
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(S("settings.themeLight")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	// The theme switch rebuilds the page, so the panel closes with it. Open
	// it again to pick the language.
	settings, ok = tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatal("settings button missing after the theme switch")
	}
	x, y = settings.Bounds.X+settings.Bounds.W/2, settings.Bounds.Y+settings.Bounds.H/2
	tt.MoveTo(ui.Point{X: x, Y: y})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("中文"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if s := a.settings.Get(); s.Theme != "light" || s.Lang != "zh-Hans" {
		t.Fatalf("quick choices did not persist: theme %q, language %q", s.Theme, s.Lang)
	}
	tt.MoveTo(ui.Point{X: 20, Y: 350})
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, "中文"); ok {
		t.Fatal("quick settings stayed open after the pointer left")
	}
	tt.ClickAt(ui.Point{X: x, Y: y})
	if a.screen.Get() != ScreenSettings {
		t.Fatal("gear click did not open the full settings page")
	}
}
func TestQuickSettingsKeyboardCanChooseAndDismiss(t *testing.T) {
	a := newTestNoSource(t)
	if err := a.settings.Update(func(s *store.Settings) {
		s.Theme = "system"
	}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	gear := S("header.settings")
	for i := 0; i < 20 && !tt.Focused(gear); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(gear) {
		t.Fatal("could not Tab to the settings button")
	}
	tt.Key(0, ui.KeyDown)
	if !tt.Focused(S("settings.themeSystem")) {
		t.Fatal("Down did not move focus to the selected theme")
	}
	tt.Key(0, ui.KeyEscape)
	if _, open := tt.AccessByRole(ui.RoleRadio, S("settings.themeLight")); open || !tt.Focused(gear) {
		t.Fatal("Escape did not close the panel and return focus to the gear")
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyRight)
	tt.Advance(time.Second)
	tt.Frame()
	if a.settings.Get().Theme != "light" {
		t.Fatal("keyboard selection did not persist the theme")
	}
	// The theme switch rebuilds the page; the panel stays open over the new
	// colours so the choice can be seen and another one made.
	if _, open := tt.AccessByRole(ui.RoleRadio, S("settings.themeLight")); !open {
		t.Fatal("the theme switch closed the quick settings panel")
	}
}

// Switching a quick choice must not scale or jump the popover: it stays the
// same size in the same place.
func TestQuickSettingsDoesNotScaleOnSwitch(t *testing.T) {
	a := newTestNoSource(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	gear, ok := tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatal("settings button missing")
	}
	tt.MoveTo(ui.Point{X: gear.Bounds.X + gear.Bounds.W/2, Y: gear.Bounds.Y + gear.Bounds.H/2})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	before, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeLight"))
	if !ok {
		t.Fatal("theme choices missing")
	}
	if err := tt.Click(S("settings.themeLight")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	after, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeLight"))
	if !ok {
		// The panel may have closed with the rebuild; open it again.
		gear, _ = tt.AccessByRole(ui.RoleButton, S("header.settings"))
		tt.MoveTo(ui.Point{X: gear.Bounds.X + gear.Bounds.W/2, Y: gear.Bounds.Y + gear.Bounds.H/2})
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		after, ok = tt.AccessByRole(ui.RoleRadio, S("settings.themeLight"))
		if !ok {
			t.Fatal("theme choices missing after switch")
		}
	}
	if abs32(after.Bounds.X-before.Bounds.X) > 1 || abs32(after.Bounds.Y-before.Bounds.Y) > 1 ||
		abs32(after.Bounds.W-before.Bounds.W) > 1 || abs32(after.Bounds.H-before.Bounds.H) > 1 {
		t.Fatalf("quick settings moved/scaled on switch: before=%+v after=%+v", before.Bounds, after.Bounds)
	}
}
