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
//
// M155-U2 moved the panel and elevated steps apart: a glass layer is the
// surface's own color at ~0.5–0.6 alpha composited over what is behind it, so
// two steps that are 5 levels apart (255 / 250) composite into one step — the
// contract's "白/灰主题下玻璃浅色叠层不能发灰发脏" (§2.2) would fail on the
// screen even though the raw hexes pass the unit test. The three steps are now
// 255 / 243 / 237, which stays ≥4 levels apart after compositing
// (TestGlassSurfacesStep).
var whitePalette = Palette{
	Bg:       hex("#FFFFFF"),
	Panel:    hex("#F3F3F4"),
	Elevated: hex("#EDEDEE"),
	Hover:    hex("#E9E9EB"),
	Selected: hex("#E2E2E5"),
	Hairline: hex("#DFDFE2"),

	Text:  hex("#111111"),
	Text2: hex("#5C5C63"),
	// Text3 is darker than the black theme's for the same reason the steps
	// moved: on a white surface the tertiary step has to hold 3:1 against the
	// *composited* card (242), not against pure white (M155-U2).
	Text3: hex("#84848B"),

	Accent:   hex("#111111"),
	OnAccent: hex("#FFFFFF"),

	Working: hex("#B8791A"),
	Blocked: hex("#C0392B"),
	Done:    hex("#2E7D4F"),
	Unknown: hex("#84848B"),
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
	// Shade is the fall-off at the layer's bottom edge: glass is lit from
	// above, so its lower half is a shade darker than its tint. It is what
	// makes a flat translucent fill read as a surface with a thickness
	// (M155-U2); without it the layer is a tinted rectangle.
	Shade ui.Color
	// Noise is the grain overlay's strength, 0..1. It is a token this round:
	// U2 draws it, because a flat translucent fill with no grain reads as
	// plastic rather than as glass.
	Noise float32
}

// The three layers, in the contract's numbers (°2.1). L3 is liquid: no blur,
// just the rim highlight and the refraction gradient a control gets when it is
// pressed (U2 draws it).
var (
	glassPane   = Glass{Material: ui.MaterialThick, Blur: 24, Alpha: 0.62, Radius: 16, Highlight: hex("#FFFFFF2E"), Shade: hex("#00000026"), Noise: 0.06}
	glassCard   = Glass{Material: ui.MaterialThin, Blur: 12, Alpha: 0.50, Radius: 12, Highlight: hex("#FFFFFF2E"), Shade: hex("#00000026"), Noise: 0.04}
	glassLiquid = Glass{Material: 0, Blur: 0, Alpha: 0.72, Radius: 16, Highlight: hex("#FFFFFF4A"), Shade: hex("#00000026"), Noise: 0}
)

// mixColor is b's color pulled towards a by t (0: b, 1: a), keeping b's alpha:
// the arithmetic a glass layer's rim and shade are made of. The alpha is kept
// because a glass layer is translucent by definition — a rim that mixed in an
// opaque color would also mix in its opacity, and the layer would stop being
// glass exactly where it is lit. Both colors must be RGBA (every palette token
// is); a semantic color, which a host resolves itself, is returned as is.
func mixColor(a, b ui.Color, t float32) ui.Color {
	ar, ag, ab, _, aok := a.RGBA()
	br, bg, bb, ba, bok := b.RGBA()
	if !aok || !bok {
		return b
	}
	mix := func(x, y uint8) uint8 {
		// t is how much of a is in the result: 0 keeps b, 1 is a.
		return uint8(float32(y) + (float32(x)-float32(y))*t + 0.5)
	}
	return colors.RGBA(mix(ar, br), mix(ag, bg), mix(ab, bb), ba)
}

// fill is a glass layer's background: a vertical gradient from the rim's light,
// through the layer's tint, to the shade at its bottom edge (M155-U2).
//
// The stops carry alpha (the layer's Alpha), so what is behind the layer shows
// through — that is the glass. On the web host the same tokens also set the
// layer's Material, which is what asks the browser for a real backdrop blur
// (platform/web/src/style.css: 8/14/30px per material); on Linux GTK a material
// is only a translucent surface, so there the tint is all a person sees and
// docs/M155-U2.md says so rather than claiming a blur.
func (g Glass) fill(tint ui.Color) *ui.Gradient {
	body := tint.Opacity(g.Alpha)
	rim := mixColor(hex("#FFFFFF"), body, float32(g.Highlight.Alpha())/255)
	low := body
	if g.Shade != 0 {
		low = mixColor(hex("#000000"), body, float32(g.Shade.Alpha())/255)
	}
	return &ui.Gradient{
		Colors:    []ui.Color{rim, body, body, low},
		Locations: []float32{0, glassRimEnd, 0.6, 1},
		Start:     ui.Point{X: 0, Y: 0},
		End:       ui.Point{X: 0, Y: 1},
	}
}

// liquidFill is a control's fill: a lit rim at the top and a shade at the
// bottom, no blur — the "顶缘折射渐变 + 内高光" of §1. Pressed, the rim brightens
// and the body lifts towards white, which is the "按下时的折射位移" drawn as
// light (nothing in the layout moves).
//
// Both ends are painted, not just the rim, because the one filled control is
// near-white in this design: a rim that is *lighter* than #EDEDEF has nowhere to
// go (255 is the ceiling), and a control lit only at the top would read flat.
// The shade is what makes a light control look like glass too.
//
// alpha is how much of the tint shows: 1 for the one filled control (the send
// circle is the accent, and a translucent accent over a dark window would be a
// gray disc — the control would stop reading as the filled one), glassLiquid's
// own alpha for a liquid *surface* like the selected row.
func liquidFill(g Glass, tint ui.Color, alpha float32, pressed bool) *ui.Gradient {
	body := tint.Opacity(alpha)
	top := float32(g.Highlight.Alpha()) / 255
	if pressed {
		top = min(top*1.8, 0.75)
		body = mixColor(hex("#FFFFFF"), body, 0.12)
	}
	rim := mixColor(hex("#FFFFFF"), body, top)
	low := mixColor(hex("#000000"), body, 0.14)
	return &ui.Gradient{
		Colors:    []ui.Color{rim, body, body, low},
		Locations: []float32{0, glassRimEnd, 0.62, 1},
		Start:     ui.Point{X: 0, Y: 0},
		End:       ui.Point{X: 0, Y: 1},
	}
}

// glassRimEnd is where the rim's light has fallen off to nothing, as a fraction
// of the layer's height (contract §1: "1px 顶部高光"). It is a fraction because
// that is what a gradient stop is, and it is this small because the layers are
// very different heights: 1.5% is about one point on a 130-point composer (the
// 1px rim the contract asks for) and about twelve on a window-high pane (an
// edge light, not a glow).
const glassRimEnd float32 = 0.015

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
