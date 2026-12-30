// Package app is the window: it draws roost, and it is the only package that
// imports the UI toolkit.
//
// Everything below it (core, view, client, adapter) is toolkit-free, so the
// interface's rules are tested without a window and the toolkit can be upgraded
// in one place.
package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Palette is roost's own colors, kept apart from the toolkit's theme so the
// design tokens are readable in one place.
//
// The scale is macOS Vibrancy: exactly three depths of grey, layered by
// lightness rather than by borders — Bg deepest (window and sidebar), Panel
// mid (content and list rows), Elevated the lightest (toolbar, composer,
// floating panels). There are no gradients and no glassy highlight blobs; the
// sense of depth comes from those three steps and a single translucent
// material behind the sidebar and overlays.
type Palette struct {
	// Bg, Panel and Elevated are the three depths. Nothing in the window is
	// darker than Bg or lighter than Elevated except text.
	Bg       s.Color
	Panel    s.Color
	Elevated s.Color
	// Hover and Selected are the row states: white at 8% and system blue at
	// 18%, composited onto the surface they sit on so they read as one opaque
	// value (the toolkit's theme wants opaque source colours).
	Hover    s.Color
	Selected s.Color
	// Hairline is the one genuine rule the window still draws: the seam
	// between the sidebar and the content, the divider beside the terminal,
	// and a Markdown blockquote's bar. It is not a box outline. Every box that
	// used to be outlined — fields, cards, popups, chips, the composer, all
	// twelve dialogs — now gets a lift from Elevation or a translucent Stroke
	// instead, because a 1px grey rectangle round everything is what made the
	// window read as a table of panels.
	Hairline s.Color
	// Stroke is the 1px white line that separates translucent layers.
	Stroke s.Color

	Text  s.Color
	Text2 s.Color
	Text3 s.Color

	// Accent is the macOS system blue, used for selection, links and the one
	// primary action. AccentFill is the same colour deep enough that white
	// label text on it clears 4.5:1; OnAccent is that label's colour.
	Accent      s.Color // graphics: focus ring, 1px marks, icon tints
	AccentFill  s.Color // filled controls, with OnAccent on top
	AccentHover s.Color // AccentFill under the pointer
	AccentText  s.Color
	OnAccent    s.Color
	// AccentTint is the 18% blue a selected row carries.
	AccentTint s.Color

	Working s.Color
	Blocked s.Color
	Done    s.Color
	Unknown s.Color
	// WorkingLED, BlockedLED and DoneLED are the status marks' light. The
	// text status colours above are tuned to clear contrast as sentences,
	// which makes them muddy as a glowing diode — especially on the light
	// palette, where a brown working colour reads as an unlit LED. These are
	// the saturated hues a diode emits, with the halo carrying the glow.
	// DoneLED is a cool blue, apart from working's green and blocked's red,
	// so a finished turn waiting to be read is not mistaken for a running one.
	WorkingLED s.Color
	BlockedLED s.Color
	DoneLED    s.Color

	Bubble s.Color
	Code   s.Color
	Danger s.Color

	// ScreenTones are the colours assigned to split-screen groups (herdr tabs)
	// so their left rails and part badges can be matched across groups. They
	// are graphic marks first and the dark/light values are tuned separately to
	// stay legible on the sidebar glass.
	ScreenTones [8]s.Color

	// Shadow is the soft lift under a surface that genuinely floats over the
	// window — a menu, a popup, a dialog. Nothing that sits in the flow gets
	// one: a row, a card or a list with a shadow under it is a web page's card
	// grid, not a window's list.
	Shadow s.Color
}

func (p Palette) isLight() bool { return p.Panel.R > p.Text.R }

// conversationCanvas is the window's one background. The sidebar, the
// transcript and the floating chrome all sit on it: a different tone under the
// sidebar drew a seam down the middle of the window, and the lens above it lost
// the backdrop it is meant to tint.
func (p Palette) conversationCanvas() s.Color {
	if p.isLight() {
		return s.Hex("#e9edf3")
	}
	return p.Panel
}

// Dark is the default palette: three depths of macOS greys, one system blue,
// and status colours that clear 4.5:1 on every surface they are written on —
// including the 18% blue selected row, which is the darkest of them.
func Dark() Palette {
	return Palette{
		Bg:       s.Hex("#1c1c1e"),
		Panel:    s.Hex("#2c2c2e"),
		Elevated: s.Hex("#3a3a3c"),

		Hover:    s.Hex("#3d3d3f"), // white 8% over Panel
		Selected: s.Hex("#263c54"), // system blue 18% over Panel
		Hairline: s.Hex("#45454a"), // white 12% over Panel
		Stroke:   s.RGBA(255, 255, 255, 0.10),

		Text:  s.Hex("#f2f2f4"),
		Text2: s.Hex("#c4c4c6"),
		Text3: s.Hex("#bbbcc2"),

		// The system blue is #0a84ff, but as a 1px mark it lands at 2.97:1 on
		// the hovered row and 2.78:1 on the sidebar's glass. Two steps brighter
		// keeps the colour recognisably the system's and clears 3:1 as a
		// graphic on every surface, glass included (3.19:1 at worst).
		//
		// Accent is therefore graphics only — the focus ring, a 1px mark, an
		// icon. Text and filled controls use AccentFill below, which is dark
		// enough that white on it is 4.63:1.
		Accent:     s.Hex("#3d9dff"),
		AccentFill: s.Hex("#0072e5"), // white label: 4.63:1
		// Hover of the filled button: black 12% over AccentFill, so the white
		// label goes up to 5.71:1 rather than down to 3.2:1.
		AccentHover: s.Hex("#0064ca"),
		AccentText:  s.Hex("#8fc6ff"), // blue as text: clears 4.5:1 on glass too
		OnAccent:    s.Hex("#ffffff"),
		AccentTint:  s.Hex("#263c54"),

		// Status colours are also written as sentences on the sidebar's glass,
		// whose lightest composite is #49494b (the material over a white
		// desktop). These values keep 4.5:1 there as well as on every opaque
		// surface; the system orange/red/green as shipped did not.
		Working: s.Hex("#ffb340"),
		Blocked: s.Hex("#ffa39b"),
		Done:    s.Hex("#4be07a"),
		Unknown: s.Hex("#9a9aa3"), // dot only: 3.2:1 on the same glass
		// A diode's own light: green for working, red for waiting on a
		// person, cool blue for a finished turn not read yet, so the three
		// states are unmistakable beside each other.
		WorkingLED: s.Hex("#3ddc84"),
		BlockedLED: s.Hex("#ff5d4d"),
		DoneLED:    s.Hex("#59b8ff"),

		// A user message is the one thing in the transcript that is *yours*,
		// so it carries the accent's tint rather than a fourth grey: the three
		// depths stay three, and the bubble reads as a distinct object without
		// a border. It is measured against the canvas, not chosen by eye.
		Bubble: s.Hex("#2b4a6e"),
		Code:   s.Hex("#1c1c1e"),
		Danger: s.Hex("#ff8a80"),

		ScreenTones: [8]s.Color{
			s.Hex("#57a9ff"), s.Hex("#b58cff"), s.Hex("#3fd0c9"), s.Hex("#f0c95c"),
			s.Hex("#ff7fb3"), s.Hex("#7fd86a"), s.Hex("#ff9d5c"), s.Hex("#ff8f7a"),
		},

		Shadow: s.RGBA(0, 0, 0, 0.36),
	}
}

// Light is the same tokens with values for a white window. Status colours are
// darker until each clears 4.5:1 against the lightest surface it is written on.
func Light() Palette {
	return Palette{
		Bg:       s.Hex("#ffffff"),
		Panel:    s.Hex("#f5f5f7"),
		Elevated: s.Hex("#ebebef"),

		// The sidebar panel sits a step below the window, so a 6% lift over
		// Panel lands within 1.03 of it and the hover disappears. This is the
		// same 1.10 step dark mode takes.
		Hover:    s.Hex("#d5d9e2"), // black 8% over the sidebar panel
		Selected: s.Hex("#c3d8f2"), // system blue 18% over Elevated
		Hairline: s.Hex("#d8d8dd"),
		Stroke:   s.RGBA(0, 0, 0, 0.08),

		// A near-black at 16:1 reads as a slab on a light canvas. This is
		// still AAA for body text (13:1) and takes the glare off a long
		// transcript without greying the ink.
		Text:  s.Hex("#1f1f24"),
		Text2: s.Hex("#4f4f56"),
		Text3: s.Hex("#4a4a52"),

		Accent:      s.Hex("#0058b0"),
		AccentFill:  s.Hex("#0058b0"), // white label: 6.95:1
		AccentHover: s.Hex("#004d99"), // white label: 7.55:1
		AccentText:  s.Hex("#004d99"),
		OnAccent:    s.Hex("#ffffff"),
		AccentTint:  s.Hex("#c3d8f2"),

		Working: s.Hex("#6f4700"),
		Blocked: s.Hex("#94140d"),
		Done:    s.Hex("#1a522d"),
		Unknown: s.Hex("#565660"),
		// Saturated enough to glow on a white window, and still distinct:
		// green for working, red for waiting on a person, cool blue for a
		// finished turn not read yet.
		WorkingLED: s.Hex("#12a150"),
		BlockedLED: s.Hex("#dc2f26"),
		DoneLED:    s.Hex("#0b69c7"),

		// The light palette's bubble is the same decision in the other
		// direction: a blue-tinted surface a clear step off the canvas, so a
		// message stays distinct without borrowing a grey from the toolbar.
		Bubble: s.Hex("#b9d2f0"),
		Code:   s.Hex("#ffffff"),
		Danger: s.Hex("#a8180f"),

		ScreenTones: [8]s.Color{
			s.Hex("#0058b0"), s.Hex("#6b3fbf"), s.Hex("#00766e"), s.Hex("#7a5600"),
			s.Hex("#a62b66"), s.Hex("#2c6b1f"), s.Hex("#a34400"), s.Hex("#a3341c"),
		},

		// On white, the same lift has to be lighter to read as a lift at all
		// and not as a dirty edge.
		Shadow: s.RGBA(0, 0, 0, 0.14),
	}
}

// The layout's fixed numbers, in DIPs. They are tokens, not constants scattered
// through the view: a 52-point conversation row gives the title and its compact
// type/status line enough air to read as navigation rather than a data table.
const (
	// RadiusPanel is the largest radius: composer, sheets, floating panels.
	RadiusPanel float32 = 20
	// RadiusCard is for cards and code blocks.
	RadiusCard float32 = 14
	// RadiusControl is for buttons, inputs and rows.
	//
	// It used to be 6, which is the corner of a dialog box: at this row
	// height a 6-point radius reads as a hard rectangle with a nick taken out
	// of it. Ten is the point where a row still reads as a row rather than as
	// a pill, and the corner stops being the thing the eye lands on.
	RadiusControl float32 = 10
	// RadiusPill is the capsule radius: badges, chips, segmented controls, and
	// every button that floats on the toolbar or the composer.
	RadiusPill float32 = 999

	// SidebarWidth is the default desktop navigation column. It is deliberately
	// wider than a compact utility rail: conversation titles need room to read
	// without turning metadata into a second paragraph. The column can be
	// dragged between SidebarMinWidth and SidebarMaxWidth while the reading
	// pane keeps MainPaneMinWidth.
	SidebarWidth float32 = 320
	// SidebarMinWidth and SidebarMaxWidth bound the draggable navigation column.
	SidebarMinWidth float32 = 260
	SidebarMaxWidth float32 = 480
	// MainPaneMinWidth is the room the conversation keeps when the sidebar grows.
	MainPaneMinWidth float32 = 520
	// ToolbarHeight is the window toolbar's height.
	ToolbarHeight float32 = 46
	// RowHeight fits the title and one line of metadata above the touch floor.
	RowHeight float32 = 48
	// SectionHeaderHeight is a group heading's block. It is deliberately
	// shorter than a row: a heading is a label for the rows below it, not an
	// entry beside them, and a block the height of a row made the two read as
	// siblings. A phone still gets TouchTarget from the tapMin floor.
	SectionHeaderHeight float32 = 28
	// TouchTarget is the smallest tappable control on a phone.
	TouchTarget float32 = 44

	// PhoneDockRoom is the bottom inset for a phone settings page: the fixed
	// module dock plus breathing room, not a spacing step.
	PhoneDockRoom float32 = 130

	// Space4 … Space32 are the spacing scale. Every gap is one of these.
	Space4  float32 = 4
	Space8  float32 = 8
	Space12 float32 = 12
	Space16 float32 = 16
	Space24 float32 = 24
	Space32 float32 = 32

	// FollowSlack is how far from the end still counts as the end, for
	// following a conversation: roughly two lines of body text. A person who
	// scrolled back and stopped a line short meant the bottom, not a position
	// they want preserved.
	FollowSlack float32 = Space32
)

// The type scale, in DIPs.
//
// The three serif sizes (24/32/40) are the reference's display scale, used on
// the one surface that is a statement rather than a control: the empty-state
// pane. Everything else is the desktop's 11–15.
const (
	FontDisplay float32 = 40
	FontHeading float32 = 32
	FontTitle   float32 = 24
	FontSubhead float32 = 17
	FontBody    float32 = 15
	// FontInput is what a person types into the composer and reads in a
	// message: between body and body-small, because a 15-point editor is
	// tiring to write in and a 13-point reply is tiring to read.
	FontInput  float32 = 14
	FontBodySm float32 = 13
	FontLabel  float32 = 11
	FontCode   float32 = 13
)

// Tracking is letter-spacing, in DIPs, as the reference gives it in em: tight
// on a display serif, open on a small uppercase label. It is a function of the
// size because em is, and MyGo's LetterSpacing takes DIPs.
func Tracking(size float32) float32 { return -0.01 * size }

// TrackingLabel is the open tracking of an uppercase label, at 0.02em.
func TrackingLabel(size float32) float32 { return 0.02 * size }

// SerifDisplay is the family for window titles and large headings: the one
// humanist note in an otherwise system-grey window. It falls back to the
// platform's serif where Georgia is not installed.
const SerifDisplay = "Georgia, 'New York', 'Times New Roman', serif"

// The motion, in durations.
//
// Two speeds, one rule each. State changes — hover, selection, focus, a panel's
// colours — move nothing but colour, at MotionDuration. A surface that appears
// or leaves — a dialog, the palette — fades and scales a hair, at
// MotionOverlay, because a panel that only fades reads as a photograph of a
// panel being developed; two percent of scale is what tells the eye it is a
// thing being laid down. Nothing in the transcript, the lists or the toolbar
// moves: text that slides is a web page imitating a desktop app.
const (
	// OverlayBlur is the blur behind a dialog, in DIPs. Criterion 1 names 40,
	// and the glass plugin's Blur takes the radius as a number the way CSS's
	// blur() does, so this is the reference's figure rather than an
	// approximation of it.
	OverlayBlur float32 = 40

	// MotionDuration is every colour and opacity change: hover, selection,
	// focus.
	//
	// It was 200 ms, which is the right speed for a large surface settling and
	// the wrong one for a row answering the pointer: at 200 the row is still
	// arriving after the cursor has moved on, and a list of them reads as
	// sluggish rather than calm. 120 is the point where the change is visible
	// as a change and not as a delay.
	MotionDuration = 120 * time.Millisecond
	// MotionQuick is the disclosure that opens under a tool row: a small area,
	// and the shortest of the three, because it opens under the pointer that
	// just clicked it.
	MotionQuick = 100 * time.Millisecond
	// MotionOverlay is a floating surface appearing or leaving: it fades and
	// scales from OverlayScale, and nothing else about it moves.
	MotionOverlay = 180 * time.Millisecond
	// OverlayScale is how much smaller a surface is as it starts to appear.
	// Two percent: enough that the eye reads it as coming forward, far enough
	// from a bounce that it still reads as a window's dialog.
	OverlayScale float32 = 0.02
)

// SansUI is the body and control family. An empty string is the toolkit's
// system font, which is the right answer on every platform.
const SansUI = ""

// MonoCode is the family for code, paths and identifiers.
const MonoCode = "monospace"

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
	// The toolkit outlines every control it draws itself with this: a text
	// field, a select, a stepper, a toggle. It was the opaque hairline, which
	// put a 1px grey rectangle around every field on the settings page — the
	// exact "hard box" the window is moving away from. A stroke composites over
	// whatever the field is made of and reads as an edge without being a line
	// drawn on top of one, so it is the same answer the dialogs and the floating
	// chips now get. The palette's Hairline is still there for the two places a
	// genuine rule is wanted: the sidebar's seam and the divider in the split
	// view.
	t.Border = p.Stroke
	t.Text = p.Text
	t.TextMuted = p.Text3
	t.Accent = p.AccentFill
	t.AccentHover = p.AccentHover
	t.AccentPressed = p.AccentFill
	t.AccentText = p.OnAccent
	t.InactiveAccent = p.Text3
	t.Danger = p.Danger
	t.Warning = p.Working
	t.Success = p.Done
	t.Selection = p.Selected
	t.Focus = p.Accent
	t.Inverse = p.Text
	t.InverseText = p.Bg
	t.Scrollbar = p.Text3.Alpha(.46)
	t.ScrollbarWidth = 3
	t.ScrollbarStyle = ui.ScrollbarStyle{ThumbWidth: t.ScrollbarWidth, TrackWidth: Space8, Thumb: t.Scrollbar}
	t.Radius = RadiusControl
	t.Spacing = Space4
	t.FontSize = FontBodySm
	return &t
}

// Elevation lifts an element off the window: a soft shadow under it and
// nothing else.
//
// It replaces the 1px hairline that used to outline every floating surface —
// a menu, a popup, a toast, a chip. A border says "this box is drawn on top of
// that one"; a shadow says "this box is above that one", which is what is
// actually true, and it costs no line at all. The two do not stack: a panel
// with a shadow and a hairline has both a soft edge and a hard one, and the
// hard one wins.
//
// Only surfaces that genuinely float get this. A row, a card in the flow or a
// list section keeps no shadow: those sit on the surface, and a shadow under
// them turns a list into a stack of cards.
func (p Palette) Elevation(e ui.Element) ui.Element {
	return e.Style(s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: p.Shadow}))
}

// markdownTheme keeps the rendered Markdown on the same scale as the rest of
// the window: body text that matches the transcript, a code block a step below
// the surface it sits on, and headings that do not shout.
// codeBlock builds a code block in the transcript.
//
// It replaces MyGo's default for one reason: that one's copy button is 25 points
// tall, which is fine under a mouse and a miss under a thumb. Everything else is
// the default's arrangement — the language label, the rule, the scrolling body —
// so a code block still reads the same and keeps the vendor's copied-for-two-
// seconds feedback.
func (a *App) codeBlock(b *markdown.CodeBlockView) {
	// The block is built once and its code follows its own signal: a reply
	// arriving character by character reads its code in a binding.
	label := "Code"
	if b.Language != "" {
		label = "Code, " + b.Language
	}
	box := ui.Column().Style(s.Background(a.pal.Code), s.Radius(RadiusCard), s.AlignSelf(s.Stretch), s.Overflow(s.Clip))
	box.Role(ui.RoleGroup).Label(label)
	box.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Padding(Space4, Space4, 0, Space12)).Children(func() {
			ui.Text(b.Language).Style(s.FontSize(11), s.TextColor(a.pal.Text3)).Unselectable()
			ui.Spacer()
			// Icon only, with the claim as its accessible name: the criterion
			// lists copy among the controls that carry a drawing, not a word.
			// MyGo's own button pairs the icon with "Copy", which is the one
			// thing this cannot reuse.
			iconSquare("copy", S("action.copy"), a.tapSize(24)).OnClick(func() {
				a.writeClipboard(ui.Untrack(b.Code))
				a.toast(S("toast.copied"))
			})
		})
		b.Body()
	})
}

func (a *App) markdownTheme() *markdown.Theme {
	p := a.pal
	rule := p.Text3.Mix(p.conversationCanvas(), .68)
	return &markdown.Theme{
		FontSize: FontBody,
		// Prose in a reading column wants a little more air than a form
		// label: 1.65 keeps long paragraphs from setting as a block.
		LineHeight:       1.65,
		CodeLineHeight:   1.5,
		Text:             p.Text,
		Muted:            p.Text3,
		Link:             p.AccentText,
		LinkWeight:       550,
		Strong:           p.Text,
		StrongWeight:     650,
		Code:             p.AccentText,
		CodeFont:         MonoCode,
		CodeSize:         0.9,
		CodeBlockPadding: 0.85,
		BlockSpacing:     0.95,
		ItemSpacing:      0.35,
		TableMaxColumn:   20,
		TableStripe:      p.Text3.Alpha(.06),
		TableCellPadding: [2]float32{.7, .46},
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.52, Weight: 650, Top: 1.4, Bottom: .6, Rule: true},
			{Size: 1.32, Weight: 650, Top: 1.3, Bottom: .55, Rule: true},
			{Size: 1.17, Weight: 650, Top: 1.2, Bottom: .5, Color: p.AccentText},
			{Size: 1.08, Weight: 650, Top: 1, Bottom: .45},
			{Size: 1, Weight: 650, Top: .9, Bottom: .4},
			{Size: 1, Weight: 650, Top: .9, Bottom: .4, Color: p.Text2},
		},
		CodeBackground:      p.Code,
		CodeBlockBackground: p.Code,
		// A code block is set into the page by being darker than it, not by
		// being outlined: the outline drew a rectangle around the one block in
		// the transcript that is already the only one with its own depth.
		CodeBlockBorder: s.Transparent,
		CodeBlockRadius: RadiusCard,
		Rule:            rule,
		TableBorder:     rule,
		TableHeader:     p.Selected.Alpha(.68),
		QuoteBar:        p.Hairline,
		QuoteText:       p.Text2,
		Checkbox:        p.AccentText,
		Mark: func() s.Color {
			if p.isLight() {
				return s.Hex("#ffd60a")
			}
			// Dark amber keeps light Markdown text readable while retaining
			// the yellow search treatment used elsewhere in the transcript.
			return s.Hex("#806600")
		}(),
	}
}

// timelineMarkdownTheme scales the transcript's Markdown theme down for the
// timeline's message previews: one body step smaller, tighter leading and
// compact headings, so an entry reads as a glance rather than a chapter.
func timelineMarkdownTheme(base *markdown.Theme) *markdown.Theme {
	if base == nil {
		return nil
	}
	th := *base
	th.FontSize = FontBodySm
	th.LineHeight = 1.55
	th.CodeLineHeight = 1.45
	th.CodeSize = 0.88
	th.CodeBlockPadding = 0.72
	th.BlockSpacing = 0.72
	th.ItemSpacing = 0.24
	th.Headings = [6]markdown.HeadingStyle{
		{Size: 1.32, Weight: 650, Top: 1.05, Bottom: .45, Rule: true},
		{Size: 1.22, Weight: 650, Top: 1.0, Bottom: .42, Rule: true},
		{Size: 1.12, Weight: 650, Top: .9, Bottom: .38, Color: base.Headings[2].Color},
		{Size: 1.05, Weight: 650, Top: .8, Bottom: .32},
		{Size: 1, Weight: 650, Top: .72, Bottom: .3},
		{Size: 1, Weight: 650, Top: .72, Bottom: .3, Color: base.Headings[5].Color},
	}
	return &th
}

// findHighlight and findInk are the find bar's literal-match mark. It stays
// the same bright yellow with dark ink in both themes: the mark sits inside
// running text, where the surrounding prose can already be either light or
// dark, and a mixed-contrast yellow keeps the matched word readable in both.
func (p Palette) findHighlight() s.Color { return s.Hex("#ffd60a") }
func (p Palette) findInk() s.Color       { return s.Hex("#1c1c1e") }

func (p Palette) lensTint() (s.Color, s.Color) {
	if p.isLight() {
		// A step darker than the chat canvas, mirroring dark mode: the glass
		// controls on this panel are light, so a panel as light as the window
		// leaves them nothing to be seen against.
		return s.RGBA(0, 0, 0, .05), s.RGBA(0, 0, 0, .03)
	}
	return p.Elevated.Alpha(.26), p.Bg.Alpha(.10)
}

func (p Palette) composerGlass() chromeGlass {
	return p.glassSurface(.62, .58)
}

func (p Palette) fieldFill() s.Color {
	if p.isLight() {
		return p.Bg.Alpha(.48)
	}
	return p.Bg.Alpha(.42)
}

func (p Palette) fieldRim() s.Color {
	return p.Hairline.Alpha(.72)
}
