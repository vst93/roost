package main

// The visual language, in one place (docs/DESIGN.md §2–§4).
//
// Every color, radius, size, spacing step and font the views use is a token
// here: app/views.go never spells one out, so the whole look changes from this
// file (and the literals stay countable: `grep '#[0-9A-Fa-f]\{6\}' app/*.go`
// finds them only here).
//
// Dark is the default. Light is a second palette with the same token names
// (lightPalette below): switching is `theme = lightPalette` before the first
// component builds — see docs/M3-H3.md §4 for the exact switch and for why it
// is not wired to a UI control this round.

import (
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

// darkPalette is docs/DESIGN.md §2's dark column: the default.
var darkPalette = Palette{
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

// lightPalette is §2's light column: the same token names, so `theme =
// lightPalette` is the whole switch. It is not reachable from the UI this
// round (docs/M3-H3.md §4).
var lightPalette = Palette{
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

// theme is the palette the views read. Dark is the default; a light build (or
// a future appearance setting) sets it to lightPalette before the first
// component builds.
var theme = darkPalette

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
