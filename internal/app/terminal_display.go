package app

import "fmt"

// The terminal's display presets are shared by the settings page and the
// phone's quick display sheet. The phone needs smaller text and tighter
// margins than a desktop window: on a narrow screen, every DIP saved from a
// cell is another column or row the terminal can render, and a smaller font is
// what lets a TUI lay out at a useful width there.
var terminalFontSizePresets = [...]float32{6, 7, 8, 9, 10, 11, 12, 13, 14, 16}

type terminalPaddingPreset struct {
	x, y float32
}

var terminalPaddingPresets = [...]terminalPaddingPreset{
	{0, 0}, {2, 2}, {4, 4}, {8, 6}, {12, 8}, {16, 12}, {20, 16}, {24, 20},
}

// terminalFontSize clamps a configured size into the range the terminal can
// render, falling back to FontCode when the value is out of range.
func terminalFontSize(size float32) float32 {
	if size >= mobileTermMinFont && size <= mobileTermMaxFont {
		return size
	}
	return FontCode
}

func terminalFontSizeLabels() []string {
	labels := make([]string, len(terminalFontSizePresets))
	for i, size := range terminalFontSizePresets {
		labels[i] = itoa(int(size))
	}
	return labels
}

func terminalFontSizePresetIndex(size float32) int {
	size = terminalFontSize(size)
	fallback := 0
	for i, preset := range terminalFontSizePresets {
		if preset == FontCode {
			fallback = i
		}
		if preset == size {
			return i
		}
	}
	return fallback
}

func terminalPaddingLabel(x, y float32) string {
	return fmt.Sprintf("%g × %g", x, y)
}

func terminalPaddingLabels() []string {
	labels := make([]string, len(terminalPaddingPresets))
	for i, preset := range terminalPaddingPresets {
		labels[i] = terminalPaddingLabel(preset.x, preset.y)
	}
	return labels
}

func terminalPaddingPresetIndex(x, y float32) int {
	fallback := 0
	for i, preset := range terminalPaddingPresets {
		if preset.x == 16 && preset.y == 12 {
			fallback = i
		}
		if preset.x == x && preset.y == y {
			return i
		}
	}
	return fallback
}
