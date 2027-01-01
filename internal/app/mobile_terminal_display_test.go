package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The phone terminal accepts text smaller than the desktop used to allow, and
// packs cells by their real advance instead of rounding each one up to a whole
// DIP. Together with a tight padding preset that raises the rendered cols×rows
// resolution on the same narrow screen.
func TestPhoneTerminalSmallFontAndCompactPaddingRaiseResolution(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	cols0, rows0 := a.term.mobile.gridSize()
	if cols0 <= 0 || rows0 <= 0 {
		t.Fatalf("initial grid = %dx%d", cols0, rows0)
	}

	openPhoneTerminalDisplay(t, tt)
	fontSlider, ok := tt.AccessByRole(ui.RoleSlider, S("terminal.fontSize"))
	if !ok {
		t.Fatalf("font size slider missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: fontSlider.Bounds.X + 3, Y: fontSlider.Bounds.Y + fontSlider.Bounds.H/2})
	tt.Frame()
	padSlider, ok := tt.AccessByRole(ui.RoleSlider, S("terminal.padding"))
	if !ok {
		t.Fatalf("padding slider missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: padSlider.Bounds.X + 3, Y: padSlider.Bounds.Y + padSlider.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	waitMobileCondition(t, a, "compact grid resize", func() bool {
		cols, rows := a.term.mobile.gridSize()
		return cols > cols0 && rows > rows0
	})
	st := a.settings.Get()
	if st.TerminalFontSize != 6 || st.TerminalPaddingX != 0 || st.TerminalPaddingY != 0 {
		t.Fatalf("display settings = font:%g padding:%g×%g, want 6 and 0×0", st.TerminalFontSize, st.TerminalPaddingX, st.TerminalPaddingY)
	}
	cols, rows := a.term.mobile.gridSize()
	if cols < 80 {
		t.Fatalf("phone grid = %dx%d, want at least 80 columns at the smallest font", cols, rows)
	}
}

// Cell metrics are fractional and tighter than the old ceil(advance) grid, so
// the same font size fits more columns and rows.
func TestMobileTerminalMetricsPackTighter(t *testing.T) {
	if got := mobileTermFontSize(5); got != mobileTermMinFont {
		t.Fatalf("mobileTermFontSize(5) = %g, want min %d", got, mobileTermMinFont)
	}
	if got := mobileTermFontSize(7); got != 7 {
		t.Fatalf("mobileTermFontSize(7) = %g, want 7", got)
	}
	m := mobileMetricsFor(10)
	if m.cellW >= 7 {
		t.Fatalf("10-DIP cell width = %g, still rounded up from the advance", m.cellW)
	}
	if m.cellH >= 14 {
		t.Fatalf("10-DIP cell height = %g, want the tighter line box", m.cellH)
	}
}

func TestTerminalDisplayPresetsHaveSmallValues(t *testing.T) {
	sizes := terminalFontSizeLabels()
	foundSmall := false
	for i, label := range sizes {
		if terminalFontSizePresets[i] <= 8 {
			foundSmall = true
		}
		if label == "" {
			t.Fatal("empty font size label")
		}
	}
	if !foundSmall {
		t.Fatalf("font size presets %v have no small size for phones", sizes)
	}
	if terminalPaddingPresetIndex(0, 0) != 0 || terminalPaddingLabels()[0] != "0 × 0" {
		t.Fatalf("smallest padding preset = %v", terminalPaddingLabels())
	}
}
