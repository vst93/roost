// Package app is the window: it draws roost, and it is the only package that
// imports the UI toolkit.
//
// Everything below it (core, view, client, adapter) is toolkit-free, so the
// interface's rules are tested without a window and the toolkit can be upgraded
// in one place.
package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Palette is roost's own colors, kept apart from the toolkit's theme so the
// design tokens are readable in one place: near-black greys, one hairline,
// and status colors that only ever mean one thing.
type Palette struct {
	Bg       ui.Color
	Panel    ui.Color
	Elevated ui.Color
	Hover    ui.Color
	Selected ui.Color
	Hairline ui.Color
	Text     ui.Color
	Text2    ui.Color
	Text3    ui.Color
	Accent   ui.Color
	OnAccent ui.Color
	Working  ui.Color
	Blocked  ui.Color
	Done     ui.Color
	Unknown  ui.Color
	Bubble   ui.Color
	Code     ui.Color
	Danger   ui.Color
}

// Dark is the default palette: the Codex-like near-black scale.
func Dark() Palette {
	return Palette{
		Bg:       ui.Hex("#0B0B0C"),
		Panel:    ui.Hex("#111113"),
		Elevated: ui.Hex("#17171A"),
		Hover:    ui.Hex("#1C1C20"),
		Selected: ui.Hex("#232327"),
		Hairline: ui.Hex("#26262B"),
		Text:     ui.Hex("#EDEDEF"),
		Text2:    ui.Hex("#A0A0A8"),
		Text3:    ui.Hex("#8C8C94"),
		Accent:   ui.Hex("#EDEDEF"),
		OnAccent: ui.Hex("#0B0B0C"),
		Working:  ui.Hex("#D9A441"),
		Blocked:  ui.Hex("#E06C75"),
		Done:     ui.Hex("#6BAF7B"),
		Unknown:  ui.Hex("#6C6C74"),
		Bubble:   ui.Hex("#1D1D21"),
		Code:     ui.Hex("#141417"),
		Danger:   ui.Hex("#E06C75"),
	}
}

// Light is the same scale inverted, with the status colors darkened until each
// clears 4.5:1 against the surface it is written on.
func Light() Palette {
	return Palette{
		Bg:       ui.Hex("#FFFFFF"),
		Panel:    ui.Hex("#FAFAFA"),
		Elevated: ui.Hex("#F2F2F2"),
		Hover:    ui.Hex("#EFEFEF"),
		Selected: ui.Hex("#E8E8E8"),
		Hairline: ui.Hex("#E6E6E6"),
		Text:     ui.Hex("#111111"),
		Text2:    ui.Hex("#5C5C63"),
		Text3:    ui.Hex("#66666E"),
		Accent:   ui.Hex("#111111"),
		OnAccent: ui.Hex("#FFFFFF"),
		Working:  ui.Hex("#8F5C00"),
		Blocked:  ui.Hex("#B22C1F"),
		Done:     ui.Hex("#276B43"),
		Unknown:  ui.Hex("#84848B"),
		Bubble:   ui.Hex("#F4F4F5"),
		Code:     ui.Hex("#F6F6F7"),
		Danger:   ui.Hex("#B22C1F"),
	}
}

// Theme builds the toolkit theme from a palette, so the widgets roost does not
// draw itself (fields, scroll bars, focus rings) use the same colors.
func (p Palette) Theme(dark bool) *ui.Theme {
	base := ui.LightTheme()
	if dark {
		base = ui.DarkTheme()
	}
	t := *base
	t.Dark = dark
	t.Background = p.Bg
	t.Surface = p.Elevated
	t.SurfaceHover = p.Hover
	t.SurfacePressed = p.Selected
	t.Border = p.Hairline
	t.Text = p.Text
	t.TextMuted = p.Text3
	t.Accent = p.Text
	t.AccentHover = p.Text2
	t.AccentPressed = p.Text2
	t.AccentText = p.Bg
	t.InactiveAccent = p.Text3
	t.Danger = p.Danger
	t.Warning = p.Working
	t.Success = p.Done
	t.Selection = p.Selected
	t.Focus = p.Text2
	t.Inverse = p.Text
	t.InverseText = p.Bg
	t.Scrollbar = p.Text3
	t.ScrollbarWidth = 8
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = 13.5
	return &t
}

// StatusColor is the one place a status becomes a color.
func (p Palette) StatusColor(s ui.Color) ui.Color { return s }

// DotColor maps a semantic role to the palette's color for it.
func (p Palette) DotColor(role int) ui.Color {
	switch role {
	case 1:
		return p.Working
	case 2:
		return p.Blocked
	case 3:
		return p.Done
	case 4:
		return p.Unknown
	}
	return p.Unknown
}

// markdownTheme keeps the rendered Markdown on the same scale as the rest of
// the window: 14.5 body text, a code block that is a shade darker than the
// transcript rather than a light box in a dark window, and headings that do
// not shout.
func (a *App) markdownTheme() *markdown.Theme {
	p := a.pal
	return &markdown.Theme{
		FontSize:         14.5,
		LineHeight:       1.62,
		CodeLineHeight:   1.5,
		Text:             p.Text,
		Muted:            p.Text3,
		Link:             p.Text,
		Strong:           p.Text,
		Code:             p.Text,
		CodeFont:         "monospace",
		CodeSize:         0.9,
		CodeBlockPadding: 0.85,
		BlockSpacing:     0.85,
		TableMaxColumn:   20,
		TableStripe:      p.Panel,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.5, Weight: 600, Top: 1.1, Bottom: 0.5},
			{Size: 1.3, Weight: 600, Top: 1, Bottom: 0.45},
			{Size: 1.15, Weight: 600, Top: 0.9, Bottom: 0.4},
			{Size: 1.05, Weight: 600, Top: 0.8, Bottom: 0.35},
			{Size: 1, Weight: 600, Top: 0.75, Bottom: 0.3},
			{Size: 1, Weight: 600, Top: 0.75, Bottom: 0.3},
		},
		CodeBackground:      p.Code,
		CodeBlockBackground: p.Code,
		CodeBlockBorder:     p.Hairline,
		CodeBlockRadius:     10,
		Rule:                p.Hairline,
		TableBorder:         p.Hairline,
		TableHeader:         p.Elevated,
		QuoteBar:            p.Hairline,
		QuoteText:           p.Text2,
		Mark:                p.Selected,
	}
}
