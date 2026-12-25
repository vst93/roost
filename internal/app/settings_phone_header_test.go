package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	roostversion "github.com/vst93/roost/internal/version"
)

// The phone settings header is one near-full-width strip of glass with card
// corners, not a centred pill capped to the desktop workspace width.
func TestPhoneSettingsHeaderIsFullWidthGlassStrip(t *testing.T) {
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

			// The strip is one horizontal band: find its top at the middle of the
			// screen and measure it from there.
			img := tt.Image()
			canvas := a.pal.conversationCanvas()
			delta := func(x, y int) int {
				p := img.RGBAAt(x, y)
				return absInt(int(p.R)-int(canvas.R)) + absInt(int(p.G)-int(canvas.G)) + absInt(int(p.B)-int(canvas.B))
			}
			top := -1
			for y := 0; y < 120; y++ {
				if delta(winW/2, y) > 8 {
					top = y
					break
				}
			}
			if top < 0 {
				t.Fatal("no header strip found")
			}
			mid := top + int(float32(a.actionSize())/2)
			left, right := -1, -1
			for x := 0; x < winW; x++ {
				if delta(x, mid) > 8 {
					left = x
					break
				}
			}
			for x := winW - 1; x >= 0; x-- {
				if delta(x, mid) > 8 {
					right = x
					break
				}
			}
			wantW := winW - 2*Space12
			if got := right - left + 1; got < int(wantW)-2 || got > int(wantW)+2 {
				t.Fatalf("%s dark=%v: header width = %d (x %d..%d), want ~%v", platform, dark, got, left, right, wantW)
			}
			// Card corners, not a pill: below the corner arc the strip starts at
			// the gutter, while the arc itself clips the very top of it.
			if leftGutterDelta := delta(int(Space12)+2, top+20); leftGutterDelta <= 8 {
				t.Fatalf("%s dark=%v: strip corner still round like a pill (delta %d)", platform, dark, leftGutterDelta)
			}
			if cornerDelta := delta(int(Space12)+2, top+1); cornerDelta > 8 {
				t.Fatalf("%s dark=%v: strip corner is square, not card-rounded (delta %d)", platform, dark, cornerDelta)
			}
			// Height is the action size, so the band is much wider than tall.
			stripH := 0
			for y := top; y < 844; y++ {
				hits := 0
				for x := left; x <= right; x++ {
					if delta(x, y) > 8 {
						hits++
					}
				}
				if hits < (right-left)/2 {
					break
				}
				stripH++
			}
			if d := stripH - int(float32(a.actionSize())); d < -3 || d > 10 {
				t.Fatalf("%s dark=%v: header strip height = %d, want action size %v", platform, dark, stripH, a.actionSize())
			}
			tt.Close()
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
