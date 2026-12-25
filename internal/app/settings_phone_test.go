package app

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func phoneSettingsPageFixture(t *testing.T, page settingsPage) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	a.screen.Set(ScreenSettings)
	a.settingsSection = settingsRemote
	a.settingsPage = page
	a.settingsRoot = false
	a.settingsSources = false
	a.form = newSettingsForm()
	return a
}

func phoneSettingsPixelIs(t *testing.T, got color.RGBA, want style.Color, tol int, what string) {
	t.Helper()
	delta := absInt(int(got.R)-int(want.R)) + absInt(int(got.G)-int(want.G)) + absInt(int(got.B)-int(want.B))
	if delta > tol {
		t.Fatalf("%s pixel = %v, want canvas %v (delta %d)", what, got, want, delta)
	}
}

// A phone preference page groups only the rows that belong together: the gap
// between two groups is the page canvas, not a single white card wrapping the
// whole page.
func TestPhonePreferencePageUsesGroupedCards(t *testing.T) {
	for _, dark := range []bool{true, false} {
		a := phoneSettingsPageFixture(t, settingsGeneralPage)
		if dark {
			a.pal = Dark()
		} else {
			a.pal = Light()
		}
		a.theme = a.pal.Theme(dark)
		tt := ui.NewTester(a.View, 390, 844)
		tt.SetInsets(24, 0, 28, 0)
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()
		heading, ok := tt.Find(S("herdr.guideSettingsTitle"))
		if !ok {
			t.Fatal("second preference group heading missing")
		}
		img := tt.Image()
		canvas := a.pal.conversationCanvas()
		between := img.RGBAAt(195, int(heading.Y-Space8))
		phoneSettingsPixelIs(t, between, canvas, 3, "gap between groups")

		language, ok := tt.Find(S("settings.language"))
		if !ok {
			t.Fatal("language row missing")
		}
		card := img.RGBAAt(195, int(language.Y-Space4))
		delta := absInt(int(card.R)-int(canvas.R)) + absInt(int(card.G)-int(canvas.G)) + absInt(int(card.B)-int(canvas.B))
		if delta <= 3 {
			t.Fatalf("group card blends into the canvas: card %v canvas %v", card, canvas)
		}
		tt.Close()
	}
}

// The phone Appearance page keeps only what a phone can use: the reading
// width and sidebar module settings describe the desktop layout.
func TestPhoneAppearanceOmitsDesktopOnlySettings(t *testing.T) {
	a := phoneSettingsPageFixture(t, settingsAppearancePage)
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	for _, label := range []string{S("settings.readingWidth"), S("settings.sidebar"), S("settings.hideLogo")} {
		if _, ok := tt.Find(label); ok {
			t.Errorf("phone Appearance still shows the desktop-only %q setting", label)
		}
	}
	if _, ok := tt.Find(S("settings.theme")); !ok {
		t.Fatal("phone Appearance lost the theme setting")
	}
	tt.Close()
}

// The phone source editor is a flat form on the canvas now; only its action
// bar is lifted.
func TestPhoneSourceEditorDoesNotWrapTheWholeForm(t *testing.T) {
	a := phoneSettingsPageFixture(t, settingsSourcePage)
	a.form.editing = &core.Source{Kind: core.KindHermes, Remote: true}
	a.form.name.Set("Original name")
	a.form.addr.Set("https://fixture.invalid")
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	section, ok := tt.Find(S("settings.sectionConnection"))
	if !ok {
		t.Fatal("connection heading missing")
	}
	if _, ok := tt.Find(S("settings.name")); !ok {
		t.Fatal("name label missing")
	}
	img := tt.Image()
	y := int(section.Y - Space4)
	got := img.RGBAAt(195, y)
	phoneSettingsPixelIs(t, got, a.pal.conversationCanvas(), 3, "source form canvas")
	tt.Close()
}

// The phone source form keeps the three connection kinds reachable in order:
// the glass multi-select sits under the transport row and the name field,
// every chip fits the 390pt viewport at touch height, and direct transport
// leaves the remote kinds visibly disabled.
func TestPhoneSourceFormUsesGlassKindMultiSelect(t *testing.T) {
	for _, platform := range []string{"ios", "android"} {
		a := phoneSettingsPageFixture(t, settingsSourcePage)
		a.platform = platform
		a.form.editing = &core.Source{Kind: core.KindHermes, Remote: true}
		tt := ui.NewTester(a.View, 390, 844)
		tt.SetInsets(24, 0, 28, 0)
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()

		kinds := []core.SourceKind{core.KindHermes, core.KindHerdrTUI, core.KindHerdrCore}
		rects := make([]ui.Rect, len(kinds))
		for i, kind := range kinds {
			info, ok := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(kind))
			if !ok {
				t.Fatalf("%s: kind %s chip missing", platform, kind)
			}
			rects[i] = info.Bounds
			if rects[i].X < 0 || rects[i].X+rects[i].W > 390 {
				t.Fatalf("%s: kind %s chip overflows the screen: %+v", platform, kind, rects[i])
			}
			if rects[i].H < 44 {
				t.Fatalf("%s: kind %s chip height = %.1f, want >= 44", platform, kind, rects[i].H)
			}
			if rects[i].Y < 0 || rects[i].Y+rects[i].H > 844 {
				t.Fatalf("%s: kind %s chip is off screen vertically: %+v", platform, kind, rects[i])
			}
			for j := 0; j < i; j++ {
				o, r := rects[j], rects[i]
				if r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H {
					t.Fatalf("%s: kind chips %s and %s overlap: %+v %+v", platform, kinds[j], kind, o, r)
				}
			}
		}

		transport, ok := tt.Find(S("remote.transport"))
		if !ok {
			t.Fatalf("%s: transport label missing", platform)
		}
		name, ok := tt.Find(S("settings.name"))
		if !ok {
			t.Fatalf("%s: name label missing", platform)
		}
		if transport.Y >= name.Y {
			t.Fatalf("%s: transport %.1f is not above name %.1f", platform, transport.Y, name.Y)
		}
		for i, kind := range kinds {
			if name.Y >= rects[i].Y {
				t.Fatalf("%s: name %.1f is not above kind %s %.1f", platform, name.Y, kind, rects[i].Y)
			}
		}

		if info, _ := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHermes)); info.Disabled {
			t.Fatalf("%s: Hermes is disabled on direct transport", platform)
		}
		for _, kind := range []core.SourceKind{core.KindHerdrTUI, core.KindHerdrCore} {
			if info, _ := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(kind)); !info.Disabled {
				t.Fatalf("%s: %s should be disabled on direct transport", platform, kind)
			}
		}

		herdr, _ := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHerdrTUI))
		tt.ClickAt(ui.Point{X: herdr.Bounds.X + herdr.Bounds.W/2, Y: herdr.Bounds.Y + herdr.Bounds.H/2})
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()
		if a.kindSelected(core.KindHerdrTUI) {
			t.Fatalf("%s: clicking disabled herdr on direct transport selected it", platform)
		}

		// Selected Hermes chip and unselected herdr-core chip must differ in fill.
		hermes, _ := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHermes))
		coreChip, _ := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHerdrCore))
		img := tt.Image()
		// Sample the left padding, clear of the check mark and label glyphs.
		selPx := img.RGBAAt(int(hermes.Bounds.X+6), int(hermes.Bounds.Y+hermes.Bounds.H/2))
		offPx := img.RGBAAt(int(coreChip.Bounds.X+6), int(coreChip.Bounds.Y+coreChip.Bounds.H/2))
		delta := absInt(int(selPx.R)-int(offPx.R)) + absInt(int(selPx.G)-int(offPx.G)) + absInt(int(selPx.B)-int(offPx.B))
		if delta == 0 {
			t.Fatalf("%s: selected and unselected chips share the same pixel %v", platform, selPx)
		}

		a.form.transport.Set(1)
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()
		herdr, _ = tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHerdrTUI))
		if herdr.Disabled {
			t.Fatalf("%s: herdr stays disabled after switching to SSH", platform)
		}
		tt.ClickAt(ui.Point{X: herdr.Bounds.X + herdr.Bounds.W/2, Y: herdr.Bounds.Y + herdr.Bounds.H/2})
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()
		if !a.kindSelected(core.KindHerdrTUI) {
			t.Fatalf("%s: clicking herdr on SSH transport did not select it", platform)
		}
		tt.Close()
	}
}
