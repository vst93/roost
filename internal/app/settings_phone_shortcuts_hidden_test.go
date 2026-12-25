package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func phoneSettingsRootFixture(t *testing.T, platform string) *App {
	t.Helper()
	a := phoneSettingsPageFixture(t, settingsGeneralPage)
	a.platform = platform
	a.settingsRoot = true
	a.rev.Set(a.rev.Peek() + 1)
	return a
}

// The phone settings index lists each preference page once, without the
// desktop-only shortcuts page and without an orphaned divider where the row
// used to be.
func TestPhoneSettingsRootHidesShortcutsPage(t *testing.T) {
	for _, platform := range []string{"ios", "android"} {
		a := phoneSettingsRootFixture(t, platform)
		tt := ui.NewTester(a.View, 390, 844)
		tt.SetInsets(24, 0, 28, 0)
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()

		if _, ok := tt.Find(S("settings.shortcuts")); ok {
			t.Fatalf("%s: phone settings root still lists the shortcuts page", platform)
		}
		if _, ok := tt.Find(S("settings.shortcutsShort")); ok {
			t.Fatalf("%s: phone settings root still lists a shortcuts entry", platform)
		}
		general, ok := tt.Find(S("settings.general"))
		if !ok {
			t.Fatalf("%s: general page entry missing", platform)
		}
		appearance, ok := tt.Find(S("settings.appearance"))
		if !ok {
			t.Fatalf("%s: appearance page entry missing", platform)
		}
		if _, ok := tt.Find(S("settings.about")); !ok {
			t.Fatalf("%s: about page entry missing", platform)
		}
		// The row after the hidden page follows it directly in the same card:
		// appearance sits right under general, one row height and a divider
		// apart rather than an empty slot.
		gap := appearance.Y - general.Y
		if gap <= 0 || gap > 100 {
			t.Fatalf("%s: appearance row is %.1f below general, want one row apart", platform, gap)
		}
		tt.Close()
	}
}

// Desktops keep the shortcuts page in their settings navigation.
func TestDesktopSettingsNavigationKeepsShortcutsPage(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "linux"
	a.screen.Set(ScreenSettings)
	a.settingsRoot = false
	a.settingsSources = false
	a.form = newSettingsForm()
	a.settingsPage = settingsGeneralPage
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	if _, ok := tt.Find(S("settings.shortcuts")); !ok {
		t.Fatal("desktop settings navigation lost the shortcuts page")
	}
	tt.Close()
}
