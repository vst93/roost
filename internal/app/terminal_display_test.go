package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The terminal page turns its font size and padding into sliders with a live
// preview: moving a slider writes the setting and the preview follows it.
func TestTerminalSettingsUseSlidersWithLivePreview(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsTerminalPage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	font, ok := tt.AccessByRole(ui.RoleSlider, S("settings.terminalFontSize"))
	if !ok {
		t.Fatalf("terminal font size is not a slider: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleSlider, S("settings.terminalPadding")); !ok {
		t.Fatalf("terminal padding is not a slider: %v", tt.Texts())
	}
	before, ok := tt.Find("$ Roost status")
	if !ok {
		t.Fatal("terminal preview is missing")
	}
	tt.ClickAt(ui.Point{X: font.Bounds.X + font.Bounds.W - 3, Y: font.Bounds.Y + font.Bounds.H/2})
	tt.Frame()
	if got := a.settings.Get().TerminalFontSize; got != mobileTermMaxFont {
		t.Fatalf("font size setting = %g, want %d", got, mobileTermMaxFont)
	}
	after, ok := tt.Find("$ Roost status")
	if !ok {
		t.Fatal("terminal preview disappeared after the font change")
	}
	if after.H <= before.H {
		t.Fatalf("preview line height %g did not grow with the font (was %g)", after.H, before.H)
	}
}
