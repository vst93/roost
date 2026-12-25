package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// The phone settings index sits on the same canvas as the conversation and
// floats its groups as liquid glass cards: both themes must keep the card
// boundary visible, keep text readable, and leave 130pt of bottom room.
func TestPhoneSettingsRootUsesGlassOnTheConversationCanvas(t *testing.T) {
	for _, light := range []bool{false, true} {
		a := phoneSettingsPageFixture(t, settingsGeneralPage)
		a.platform = "ios"
		a.settingsRoot = true
		if light {
			a.setSettings(func(s *store.Settings) { s.Theme = "light" })
			a.pal = Light()
		} else {
			a.pal = Dark()
		}
		a.theme = a.pal.Theme(!light)
		tt := ui.NewTester(a.View, 390, 844)
		tt.SetInsets(24, 0, 28, 0)
		tt.Frame()
		tt.Advance(MotionDuration * 4)
		tt.Frame()

		img := tt.Image()
		canvas := a.pal.conversationCanvas()
		if got := img.RGBAAt(195, 836); absInt(int(got.R)-int(canvas.R))+absInt(int(got.G)-int(canvas.G))+absInt(int(got.B)-int(canvas.B)) > 3 {
			t.Fatalf("light=%v: root outer background = %v, want canvas %v", light, got, canvas)
		}

		row, ok := tt.Find(S("settings.general"))
		if !ok {
			t.Fatalf("light=%v: general row missing", light)
		}
		if row.H < 58 {
			t.Fatalf("light=%v: row height = %.1f, want >= 58", light, row.H)
		}
		// The tile sits at the row's left padding, clear of the centred glyph.
		tile := img.RGBAAt(int(row.X+Space12+4), int(row.Y+row.H/2))
		want := a.pal.AccentTint
		if absInt(int(tile.R)-int(want.R))+absInt(int(tile.G)-int(want.G))+absInt(int(tile.B)-int(want.B)) > 3 {
			t.Fatalf("light=%v: icon tile = %v, want AccentTint %v", light, tile, want)
		}
		// The card surface must read against the canvas in both themes.
		card := img.RGBAAt(195, int(row.Y+row.H))
		if absInt(int(card.R)-int(canvas.R))+absInt(int(card.G)-int(canvas.G))+absInt(int(card.B)-int(canvas.B)) <= 3 {
			t.Fatalf("light=%v: glass card blends into the canvas: card %v canvas %v", light, card, canvas)
		}
		// Text on the glass must clear 4.5:1; the opaque Elevated tone is the
		// conservative stand-in for the translucent card.
		if r := focusContrastRatio(a.pal.Text, a.pal.Elevated); r < 4.5 {
			t.Fatalf("light=%v: text on card contrast = %.2f, want >= 4.5", light, r)
		}
		if row.Y+row.H > 844-130 {
			t.Fatalf("light=%v: last row bottom = %.1f, want <= %d", light, row.Y+row.H, 844-130)
		}
		tt.Close()
	}
}

// Preference pages keep every row inside a glass card and leave the same 130pt
// bottom room under the last group.
func TestPhonePreferencePageLeavesBottomRoom(t *testing.T) {
	a := phoneSettingsPageFixture(t, settingsGeneralPage)
	a.platform = "ios"
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	row, ok := tt.Find(S("settings.language"))
	if !ok {
		t.Fatal("language row missing")
	}
	if row.Y+row.H > 844-130 {
		t.Fatalf("subpage row bottom = %.1f, want <= %d", row.Y+row.H, 844-130)
	}
	heading, ok := tt.Find(S("herdr.guideSettingsTitle"))
	if !ok {
		t.Fatal("second preference group heading missing")
	}
	img := tt.Image()
	canvas := a.pal.conversationCanvas()
	phoneSettingsPixelIs(t, img.RGBAAt(195, int(heading.Y-Space8)), canvas, 3, "subpage canvas")
	tt.Close()
}
