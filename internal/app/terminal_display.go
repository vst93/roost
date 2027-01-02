package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The terminal's display presets are shared by the settings page and the
// phone's quick display sheet. The phone needs smaller text and tighter
// margins than a desktop window: on a narrow screen, every DIP saved from a
// cell is another column or row the terminal can render, and a smaller font is
// what lets a TUI lay out at a useful width there.
var terminalFontSizePresets = [...]float32{6, 7, 8, 9, 10, 11, 12, 13, 14, 16, 18, 20, 22, 24}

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

func terminalPaddingLabel(x, y float32) string {
	return fmt.Sprintf("%g × %g", x, y)
}

func terminalFontSizeValue(size int) string {
	return fmt.Sprintf("%d pt", size)
}

func terminalPaddingPresetValue(i int) string {
	if i < 0 || i >= len(terminalPaddingPresets) {
		return ""
	}
	p := terminalPaddingPresets[i]
	return terminalPaddingLabel(p.x, p.y)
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

// terminalDisplayLook reads the terminal display settings for the preview.
// It reads rev so a reactive style or text that calls it follows every change.
func (a *App) terminalDisplayLook() (size, padX, padY float32, cursor string) {
	if a.rev != nil {
		a.rev.Get()
	}
	if a.settings == nil {
		return FontCode, 16, 12, "bar"
	}
	st := a.settings.Get()
	size = mobileTermFontSize(st.TerminalFontSize)
	padX = mobilePaddingClamp(st.TerminalPaddingX, 16)
	padY = mobilePaddingClamp(st.TerminalPaddingY, 12)
	cursor = st.TerminalCursor
	if cursor == "" {
		cursor = "bar"
	}
	return size, padX, padY, cursor
}

func terminalCursorGlyph(cursor string) string {
	switch cursor {
	case "underline":
		return "_"
	case "block":
		return "█"
	default:
		return "|"
	}
}

// terminalDisplayPreview shows sample terminal lines at the chosen font size,
// inner padding and cursor, so the display controls can be judged while they
// move and before leaving the page.
func (a *App) terminalDisplayPreview() ui.Element {
	fontSize := func() float32 {
		size, _, _, _ := a.terminalDisplayLook()
		return size
	}
	lineHeight := func() float32 { return fontSize() * 1.25 }
	mono := style.Font(MonoCode)
	line := func(text string, ink style.Color) ui.Element {
		return ui.Text(text).Style(
			mono,
			style.FontSize(func() float32 { return fontSize() }),
			style.FixedLineHeight(func() float32 { return lineHeight() }),
			style.TextColor(ink),
			style.SingleLine(true), style.MaxLines(1), style.Ellipsis("…"),
		)
	}
	preview := ui.Column().Key("terminal-display-preview").Style(
		style.Width(style.Fill),
		style.MinHeight(func() float32 {
			_, _, padY, _ := a.terminalDisplayLook()
			return 3*lineHeight() + 2*padY
		}),
		style.Padding(func() style.Edges {
			_, padX, padY, _ := a.terminalDisplayLook()
			return style.Pad(padY, padX)
		}),
		style.Gap(0),
		style.Radius(RadiusCard),
		style.BorderWidth(1),
		style.BorderColor(a.pal.Stroke),
		style.Background(a.pal.Panel),
		style.Overflow(style.Clip),
	)
	preview.Children(func() {
		line("$ Roost status", a.pal.Accent)
		line("● connected · 3 sessions", a.pal.Text)
		ui.Row().Style(style.Gap(func() float32 { return fontSize() * .25 }), style.Align(style.Center)).Children(func() {
			line("$", a.pal.Text2)
			ui.Text(func() string {
				_, _, _, cursor := a.terminalDisplayLook()
				return terminalCursorGlyph(cursor)
			}).Style(
				mono,
				style.FontSize(func() float32 { return fontSize() }),
				style.FixedLineHeight(func() float32 { return lineHeight() }),
				style.TextColor(a.pal.Accent),
				style.SingleLine(true),
			)
		})
	})
	return preview
}
