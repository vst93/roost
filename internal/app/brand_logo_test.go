package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

func brandCenterLuma(t *testing.T, tt *ui.Tester) int {
	t.Helper()
	r, ok := tt.Find("roost")
	if !ok {
		t.Fatalf("brand missing: %v", tt.Texts())
	}
	x, y := int(r.X+r.W/2), int(r.Y+r.H/2)
	return luma(tt.Image().RGBAAt(x, y))
}

// The brand tile flips its inks with the theme: navy glass under cream rings
// in the dark, clear glass under navy rings in the light. Hiding it through
// the setting removes the brand completely, with no wordmark left behind.
func TestSidebarBrandFollowsThemeAndHides(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "roost"); !ok {
		t.Fatal("sidebar brand is not the logo tile by default")
	}
	dark := brandCenterLuma(t, tt)

	a.setSettings(func(s *store.Settings) { s.Theme = "light" })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "roost"); !ok {
		t.Fatal("light theme lost the logo tile")
	}
	light := brandCenterLuma(t, tt)
	if dark >= light {
		t.Fatalf("logo center luma dark=%d light=%d; the tile does not change with the theme", dark, light)
	}

	a.setSettings(func(s *store.Settings) { s.HideLogo = true })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "roost"); ok {
		t.Fatal("logo tile is still drawn after HideLogo")
	}
	if tt.HasText("roost") {
		t.Fatalf("a wordmark is still drawn after hiding the logo: %v", tt.Texts())
	}

	a.setSettings(func(s *store.Settings) { s.HideLogo = false })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "roost"); !ok {
		t.Fatal("turning HideLogo off did not bring the tile back")
	}
}

// One visible module has no switch, so the identity row disappears with the
// logo rather than leaving a lone emblem over the list.
func TestSingleModuleDropsTheBrandRow(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	before, ok := tt.Find(S("header.search"))
	if !ok {
		t.Fatal("search field missing with several modules")
	}
	_, hasBrand := tt.AccessByRole(ui.RoleImage, "roost")
	if !hasBrand {
		t.Fatal("brand missing with several modules")
	}
	a.setSettings(func(s *store.Settings) {
		s.InventoryHidden = []string{"herdr", "history"}
	})
	tt.Frame()
	if _, ok := tt.Find("roost"); ok {
		t.Fatal("brand still drawn with one module visible")
	}
	after, ok := tt.Find(S("header.search"))
	if !ok {
		t.Fatal("search field missing with one module")
	}
	if after.Y >= before.Y-2 {
		t.Fatalf("search row stayed at y=%g (was %g): the identity row did not disappear", after.Y, before.Y)
	}
	if _, ok := tt.AccessByRole(ui.RoleImage, "roost"); ok {
		t.Fatal("sidebar logo survived the one-module row collapse")
	}
}

// Appearance owns the Hide logo switch, writes the setting, and the chat page
// follows it on return.
func TestAppearanceOffersHideLogo(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsAppearancePage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := S("settings.hideLogo")
	sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("Appearance has no %q switch: %v", label, tt.Texts())
	}
	if sw.Checked {
		t.Fatal("hide logo is on by default")
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if !a.settings.Get().HideLogo {
		t.Fatal("the switch did not write HideLogo")
	}
	a.closeSettings()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "roost"); ok {
		t.Fatal("the sidebar kept the logo after hiding it in Appearance")
	}
	if tt.HasText("roost") {
		t.Fatalf("a wordmark replaced the hidden logo: %v", tt.Texts())
	}
}

// The phone settings page still carries the switch in a compact card: it fits
// the minimum phone width and its touch target is a full control.
func TestPhoneAppearanceHidesLogoFits(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.platform = "ios"
	a.openSettings()
	tt := ui.NewTester(a.View, 320, 568)
	tt.Frame()
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	sw, ok := tt.AccessByRole(ui.RoleSwitch, S("settings.hideLogo"))
	if !ok {
		t.Fatalf("phone Appearance has no %q switch: %v", S("settings.hideLogo"), tt.Texts())
	}
	if sw.Bounds.X < 0 || sw.Bounds.X+sw.Bounds.W > 320 || sw.Bounds.W < TouchTarget || sw.Bounds.H < TouchTarget {
		t.Fatalf("phone hide-logo switch is clipped or too small: %+v", sw.Bounds)
	}
}
