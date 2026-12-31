package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	roostversion "github.com/vst93/roost/internal/version"
)

// The phone settings header is the conversation header's blended top: the
// status bar and title row sit on one progressive blur over the canvas, with
// a single liquid-glass back key and no framed strip around the title. The
// page extends under it and scrolls through it instead of starting below a
// solid band.
func TestPhoneSettingsHeaderIsBlendedGlassTop(t *testing.T) {
	for _, dark := range []bool{true, false} {
		for _, platform := range []string{"ios", "android"} {
			a := phoneSettingsPageFixture(t, settingsGeneralPage)
			a.platform = platform
			a.settingsRoot = true
			if !dark {
				a.setSettings(func(s *store.Settings) { s.Theme = "light" })
			}
			const winW = 390
			tt := ui.NewTester(a.View, winW, 844)
			tt.SetInsets(24, 0, 28, 0)
			tt.Frame()
			tt.Advance(MotionDuration * 4)
			tt.Frame()

			title, ok := tt.Find(S("settings.title"))
			if !ok {
				t.Fatal("settings title missing")
			}
			back, ok := tt.AccessByRole(ui.RoleButton, S("settings.backToChat"))
			if !ok {
				back, ok = tt.AccessByRole(ui.RoleButton, S("settings.returnContent"))
			}
			if !ok {
				t.Fatal("back button missing")
			}
			version, ok := tt.Find("v" + roostversion.Current())
			if !ok {
				t.Fatal("version label missing")
			}
			titleY := title.Y + title.H/2
			backY := back.Bounds.Y + back.Bounds.H/2
			versionY := version.Y + version.H/2
			if absInt(int(titleY-backY)) > 2 || absInt(int(titleY-versionY)) > 2 {
				t.Fatalf("%s dark=%v: header items not on one row: title=%.1f back=%.1f version=%.1f", platform, dark, titleY, backY, versionY)
			}
			// The back key is a thumb-sized circular liquid-glass key at the
			// leading edge, clear of the status bar.
			if back.Bounds.W < TouchTarget || back.Bounds.H < TouchTarget {
				t.Fatalf("%s dark=%v: back key = %+v, want a thumb target", platform, dark, back.Bounds)
			}
			if back.Bounds.Y < 24 || back.Bounds.X > Space16 {
				t.Fatalf("%s dark=%v: back key at %+v ignores the safe area or gutter", platform, dark, back.Bounds)
			}

			img := tt.Image()
			canvas := a.pal.conversationCanvas()
			delta := func(x, y int) int {
				p := img.RGBAAt(x, y)
				return absInt(int(p.R)-int(canvas.R)) + absInt(int(p.G)-int(canvas.G)) + absInt(int(p.B)-int(canvas.B))
			}
			// The back key carries glass: its face reads against the canvas.
			keyX := int(back.Bounds.X + back.Bounds.W/2)
			if d := delta(keyX, int(back.Bounds.Y+6)); d <= 8 {
				t.Fatalf("%s dark=%v: back key is flat on the canvas (delta %d)", platform, dark, d)
			}
			// No framed strip behind the title: the middle of the header row is
			// the page's own top, not a solid band.
			if d := delta(winW/2, int(titleY)); d > 3 {
				t.Fatalf("%s dark=%v: header row is a band behind the title (delta %d)", platform, dark, d)
			}

			tt.Close()

			// A taller preference page scrolls under the blended top: a row
			// passes under the status bar while the title row stays put.
			b := phoneSettingsPageFixture(t, settingsGeneralPage)
			b.platform = platform
			b.settingsRoot = false
			if !dark {
				b.setSettings(func(s *store.Settings) { s.Theme = "light" })
			}
			ttb := ui.NewTester(b.View, winW, 844)
			ttb.SetInsets(24, 0, 28, 0)
			ttb.Frame()
			ttb.Advance(MotionDuration * 4)
			ttb.Frame()
			row, ok := ttb.Find(S("settings.language"))
			if !ok {
				t.Fatalf("%s dark=%v: language row missing", platform, dark)
			}
			ttb.Scroll(ui.Point{X: winW / 2, Y: 500}, 0, 240)
			ttb.Frame()
			ttb.Frame()
			scrolled, ok := ttb.Find(S("settings.language"))
			if !ok {
				t.Fatalf("%s dark=%v: language row left the tree while scrolling", platform, dark)
			}
			if scrolled.Y >= row.Y-40 {
				t.Fatalf("%s dark=%v: page did not scroll under the header: row y %.1f -> %.1f", platform, dark, row.Y, scrolled.Y)
			}
			if scrolled.Y >= 24 {
				t.Fatalf("%s dark=%v: scrolled row y=%.1f did not pass under the status bar", platform, dark, scrolled.Y)
			}
			if _, ok := ttb.Find(settingsGeneralPage.title()); !ok {
				t.Fatalf("%s dark=%v: page title missing", platform, dark)
			}
			ttb.Close()
		}
	}
}

// The header title still follows the pane: root settings shows its own title,
// the sources pane shows the sources heading.
func TestPhoneSettingsHeaderTitleFollowsPane(t *testing.T) {
	a := phoneSettingsPageFixture(t, settingsGeneralPage)
	a.settingsRoot = true
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	if _, ok := tt.Find(S("settings.title")); !ok {
		t.Fatal("root settings title missing")
	}
	tt.Close()

	b := phoneSettingsPageFixture(t, settingsSourcePage)
	ttb := ui.NewTester(b.View, 390, 844)
	ttb.SetInsets(24, 0, 28, 0)
	ttb.Frame()
	if _, ok := ttb.Find(S("settings.sources")); !ok {
		t.Fatal("sources page title missing")
	}
	ttb.Close()
}
