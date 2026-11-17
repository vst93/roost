package main

// The visual language, in one place (docs/DESIGN.md §2–§4).
//
// Every color, radius, size, spacing step and font the views use is a token
// here: app/views.go never spells one out, so the whole look changes from this
// file (and the literals stay countable: `grep '#[0-9A-Fa-f]\{6\}' app/*.go`
// finds them only here).
//
// Three palettes share the same token names (blackPalette, whitePalette,
// grayPalette); the settings panel switches between them and the choice is
// saved in roost's own settings file (M154-U1). The glass layers (Glass, below)
// are tokens too: U2 is what paints them.

import (
	"math"
	"strings"

	"github.com/egoist/asuka/colors"
	"github.com/egoist/asuka/fonts"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
)

// Palette is one set of color tokens: the three surface steps (bg → panel →
// elevated), the three text steps, and the four status colors. Nothing else is
// allowed to color a view.
type Palette struct {
	// Surfaces, darkest to lightest: the window, a panel on it, a raised
	// block on that (composer, code block, card).
	Bg       ui.Color
	Panel    ui.Color
	Elevated ui.Color
	// Hover is a row or a button under the pointer; Selected is the row the
	// transcript belongs to.
	Hover    ui.Color
	Selected ui.Color
	// Hairline is the 1px rule: the only divider (no shadows, §1).
	Hairline ui.Color

	// Text is body copy, Text2 metadata, Text3 placeholders and tool lines.
	Text  ui.Color
	Text2 ui.Color
	Text3 ui.Color

	// Accent fills the one primary action (Send); OnAccent is what reads on
	// it. In this design the accent is the top text color, not a hue.
	Accent   ui.Color
	OnAccent ui.Color

	// The status dot: a session doing work, waiting on a human, finished, or
	// one we cannot say anything about.
	Working ui.Color
	Blocked ui.Color
	Done    ui.Color
	Unknown ui.Color
}

// themeID names one of the three palettes (docs/M154-U1.md): black (the
// default), white, gray. The string is the value in settings.json, so the names
// are part of the file format: renaming one silently resets that user's choice.
type themeID string

const (
	themeBlack themeID = "black"
	themeWhite themeID = "white"
	themeGray  themeID = "gray"
)

// themeOrder is the order the settings picker shows them in: the default first.
var themeOrder = []themeID{themeBlack, themeWhite, themeGray}

// themeIDFor reads a settings value: anything unknown is the default, because a
// hand-edited file must not leave the window with no colors at all.
func themeIDFor(raw string) themeID {
	switch themeID(strings.ToLower(strings.TrimSpace(raw))) {
	case themeWhite:
		return themeWhite
	case themeGray:
		return themeGray
	default:
		return themeBlack
	}
}

// paletteFor is the id → palette map.
func paletteFor(id themeID) Palette {
	switch id {
	case themeWhite:
		return whitePalette
	case themeGray:
		return grayPalette
	default:
		return blackPalette
	}
}

// themeIndex is an id's place in themeOrder (the picker's index, and what the
// state keeps).
func themeIndex(id themeID) int {
	for i, candidate := range themeOrder {
		if candidate == id {
			return i
		}
	}
	return 0
}

// themeAt is the inverse: an index (clamped) back to an id.
func themeAt(i int) themeID {
	if i < 0 || i >= len(themeOrder) {
		return themeBlack
	}
	return themeOrder[i]
}

// blackPalette is the black theme: docs/DESIGN.md §2's dark column, the default.
var blackPalette = Palette{
	Bg:       hex("#0B0B0C"),
	Panel:    hex("#111113"),
	Elevated: hex("#17171A"),
	Hover:    hex("#1C1C20"),
	Selected: hex("#232327"),
	Hairline: hex("#26262B"),

	Text:  hex("#EDEDEF"),
	Text2: hex("#A0A0A8"),
	Text3: hex("#6C6C74"),

	Accent:   hex("#EDEDEF"),
	OnAccent: hex("#0B0B0C"),

	Working: hex("#D9A441"),
	Blocked: hex("#E06C75"),
	Done:    hex("#6BAF7B"),
	Unknown: hex("#6C6C74"),
}

// whitePalette is §2's light column: the same token names.
var whitePalette = Palette{
	Bg:       hex("#FFFFFF"),
	Panel:    hex("#FAFAFA"),
	Elevated: hex("#F2F2F2"),
	Hover:    hex("#EFEFEF"),
	Selected: hex("#E8E8E8"),
	Hairline: hex("#E6E6E6"),

	Text:  hex("#111111"),
	Text2: hex("#5C5C63"),
	Text3: hex("#8A8A90"),

	Accent:   hex("#111111"),
	OnAccent: hex("#FFFFFF"),

	Working: hex("#B8791A"),
	Blocked: hex("#C0392B"),
	Done:    hex("#2E7D4F"),
	Unknown: hex("#8A8A90"),
}

// grayPalette is the third theme (M154-U1): a mid-tone neutral. It is not a
// dimmed black or a dimmed white — its own column, checked by the same contrast
// test as the other two (app/theme_test.go).
var grayPalette = Palette{
	Bg:       hex("#2E2E32"),
	Panel:    hex("#35353A"),
	Elevated: hex("#3D3D42"),
	Hover:    hex("#3A3A3F"),
	Selected: hex("#43434A"),
	Hairline: hex("#4A4A50"),

	Text:  hex("#F2F2F5"),
	Text2: hex("#C6C6CD"),
	Text3: hex("#9A9AA2"),

	Accent:   hex("#F2F2F5"),
	OnAccent: hex("#2E2E32"),

	Working: hex("#E5B25A"),
	Blocked: hex("#FF8A93"),
	Done:    hex("#86C994"),
	Unknown: hex("#9A9AA2"),
}

// theme is the palette the views read. The root view derives it from the
// settings on every render (main.go's view), so a theme switch is one re-render
// — no restart (M154-U1).
var theme = blackPalette

// Glass is one of the three glass layers of the visual language (contract §1):
// L1 panes, L2 cards/rows/fields, L3 liquid controls.
//
// Asuka exposes the platform's *named* materials (ui.MaterialThin and friends),
// not a blur radius, and the Linux GTK host paints a material as a translucent
// surface without blurring what is behind it. So each layer carries the
// contract's number in Blur (what a host that takes one would use) *and* the
// nearest named material, and the honest limit — Linux GTK shows the tint, not a
// blurred backdrop — is written down in docs/M154-U1.md §3. No claim of a real
// blur where the host does not draw one.
type Glass struct {
	// Material is the platform's translucent backdrop for this layer.
	Material ui.Material
	// Blur is the contract's blur radius, in points, for a host that takes a
	// number; it is the number the contract's table names for the layer.
	Blur float32
	// Alpha is how much of the surface color the layer paints over what is
	// behind it (contract §2.1: L1 0.55–0.72, L2 0.40–0.60, mask 0.72).
	Alpha float32
	// Radius is the layer's corner radius: one of 8 / 12 / 16 / 20.
	Radius float32
	// Highlight is the 1px top edge light on the layer's rim.
	Highlight ui.Color
	// Noise is the grain overlay's strength, 0..1. It is a token this round:
	// U2 draws it, because a flat translucent fill with no grain reads as
	// plastic rather than as glass.
	Noise float32
}

// The three layers, in the contract's numbers (°2.1). L3 is liquid: no blur,
// just the rim highlight and the refraction gradient a control gets when it is
// pressed (U2 draws it).
var (
	glassPane   = Glass{Material: ui.MaterialThick, Blur: 24, Alpha: 0.62, Radius: 16, Highlight: hex("#FFFFFF2E"), Noise: 0.06}
	glassCard   = Glass{Material: ui.MaterialThin, Blur: 12, Alpha: 0.50, Radius: 12, Highlight: hex("#FFFFFF2E"), Noise: 0.04}
	glassLiquid = Glass{Material: 0, Blur: 0, Alpha: 0.72, Radius: 16, Highlight: hex("#FFFFFF2E"), Noise: 0}
)

// glassMaskAlpha is the scrim behind a sheet: the contract's 0.72.
const glassMaskAlpha float32 = 0.72

// relativeLuminance is WCAG 2.1's relative luminance of an opaque color.
func relativeLuminance(c ui.Color) float64 {
	r, g, b, _, ok := c.RGBA()
	if !ok {
		return 0
	}
	channel := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(b)
}

// contrastRatio is WCAG 2.1's contrast ratio between two opaque colors, 1:1 to
// 21:1. The theme test (app/theme_test.go) is what holds the contract's
// 主文 ≥ 7:1 / 次文 ≥ 4.5:1 columns to this function, so a palette edit that
// dims body copy fails the build rather than the eyes.
func contrastRatio(a, b ui.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// hex parses a palette color, panicking on a typo: a wrong hex would otherwise
// show as black (the zero Color is "the platform's default").
func hex(s string) ui.Color {
	c, ok := colors.ParseHex(s)
	if !ok {
		panic("roost: bad theme color " + s)
	}
	return c
}

// Sizes, in points (§3).
const (
	sidebarWidth       = 264 // the session column, fixed
	headerHeight       = 44  // the transcript's title strip
	transcriptMaxWidth = 760 // the reading column, centred in a wide window
	wideWindow         = 900 // narrower than this: no centring, the column fills
	phoneWindow        = 700 // narrower than this: the sidebar is toggled away
	sessionRowHeight   = 52  // a session row: two lines
	statusDotSize      = 6   // the dot at a row's end
	selectionBarWidth  = 2   // the bar at a selected row's start
	sendButtonSize     = 32  // the one filled control
	codeMaxHeight      = 320 // an unfolded tool block scrolls past this
	composerMinHeight  = 96
	hairlineWidth      = 1
	blockGap           = 10 // between transcript blocks

	// Sub-ramp values the components need: the gap between a session row's
	// two lines, the vertical padding of a tool line, the padding of a ghost
	// button (§4 says 6/10), and the least height of the composer's field.
	lineGap        = 2
	toolPadV       = 3
	ghostPadV      = 6
	ghostPadH      = 10
	fieldMinHeight = 48

	// agentRowHeight is one row of the sidebar's agent section (M20-H11): a
	// single line, denser than a session row, because it is a switch rather
	// than a list to read.
	agentRowHeight = 22

	// M3-H6: the settings form's label column (so the two sections' fields line
	// up), and the width the connect guidance's command block may take. Both are
	// layout numbers, not new steps of the ramp: they do not appear in
	// docs/DESIGN.md, and no color, radius or font size is added by this
	// milestone.
	formLabelWidth  = 96
	connectMaxWidth = 560
)

// Radii, in points (§2).
const (
	radiusRow      = 8
	radiusCode     = 12
	radiusComposer = 18
	radiusPill     = 999 // a chip: a capsule at any size
	radiusBar      = 1   // the selected row's 2px bar
	radiusDot      = statusDotSize / 2
)

// The spacing ramp: 4 / 8 / 12 / 16 / 24 / 32 (§2). Views name the step, not
// the number.
const (
	space1 = 4
	space2 = 8
	space3 = 12
	space4 = 16
	space5 = 24
	space6 = 32
)

// The type scale (§2). Body 15, UI 13, metadata 11, display 34, monospace 12.5.
//
// The monospace face is the system's ("monospace": SF Mono on Apple's systems,
// Cascadia Mono on Windows, the desktop's on Linux, ui-monospace in a browser),
// not a bundled font: this round adds no font assets (docs/M3-H3.md §3).
var (
	fontBody    = fonts.System(15)
	fontUI      = fonts.System(13)
	fontMeta    = fonts.System(11)
	fontDisplay = fonts.System(34).Weighted(fonts.Medium)
	fontTitle   = fonts.System(13).Weighted(fonts.Semibold) // a session row's title
	fontHeader  = fonts.System(13).Weighted(fonts.Medium)   // the header's title
	fontButton  = fonts.System(13).Weighted(fonts.Medium)
	// fontNotice is D0's confirmation line (docs/M2-D0.md §3): 12px, one size
	// under the UI step, for a sentence that is a state, not body copy.
	fontNotice = fonts.System(12)
	// fontIcon is the one glyph that is not a word: the arrow (send) or the
	// square (stop) in the 32pt circle. A size above the button's, so the
	// character reads as an icon rather than as a letter (§4).
	fontIcon = fonts.System(15).Weighted(fonts.Medium)
	fontMono = fonts.Custom("monospace", fonts.System(12.5))
)

// statusColor is a status as the dot that shows it: the four status tokens,
// no others (§2). Idle reads as unknown — nothing is happening, and the list
// does not guess (PLAN.md D2).
func statusColor(s proto.Status) ui.Color {
	switch s {
	case proto.StatusWorking:
		return theme.Working
	case proto.StatusBlocked:
		return theme.Blocked
	case proto.StatusDone:
		return theme.Done
	default:
		return theme.Unknown
	}
}
