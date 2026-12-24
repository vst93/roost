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
	field, ok := tt.Find(S("settings.name"))
	if !ok {
		t.Fatal("name label missing")
	}
	img := tt.Image()
	y := int((section.Y + section.H + field.Y) / 2)
	got := img.RGBAAt(195, y)
	phoneSettingsPixelIs(t, got, a.pal.conversationCanvas(), 3, "source form canvas")
	tt.Close()
}
