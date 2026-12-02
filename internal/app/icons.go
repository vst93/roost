// Package app's icon set: sixteen-pixel line drawings, embedded as SVG.
//
// They are roost's own drawings rather than a library's, so they follow this
// window's rules: a 16-point grid, a live area that keeps 2 points of air on
// every side, one 1.5-point stroke, round caps and joins, and no second tone.
// That is the same restraint the palette asks for — one accent, no shadows, no
// decoration — expressed in lines.
//
// Every icon is `currentColor` and takes its colour from the text around it, so
// an icon in the sidebar's muted grey and the same icon in the composer's white
// are the same file. Element.Icon sizes it with FontSize, as text is sized.
//
// Icon-only buttons carry a Label, never a tooltip alone: the glyph is a
// decoration to assistive technology, and a button whose name is a drawing has
// no name at all.
package app

import (
	"embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed icons/*.svg
var iconFS embed.FS

// iconSet parses each drawing once, on first use. Parsing on every frame would
// re-read and re-triangulate the same paths sixty times a second.
var iconSet = sync.OnceValue(func() map[string]*ui.SVG {
	names := []string{
		"gear", "help", "plus", "close",
		"chevron-left", "chevron-right", "chevron-down",
		"arrow-left", "arrow-right", "arrow-up", "arrow-down",
		"search", "refresh", "more",
		"star-outline", "star-filled",
		"send", "stop", "copy",
		"nest", "queue", "sessions", "chat", "bookmark",
		"alert", "check",
	}
	set := make(map[string]*ui.SVG, len(names))
	for _, name := range names {
		data, err := iconFS.ReadFile("icons/" + name + ".svg")
		if err != nil {
			// A missing file is a build error: the set is embedded, so this
			// can only mean a name was added to the list and not shipped.
			panic("app: icon " + name + " is not embedded")
		}
		set[name] = ui.MustParseSVG(data)
	}
	return set
})

// icon returns one drawing by name. An unknown name is a programming error, not
// a runtime condition, and panics rather than drawing a blank button.
func icon(name string) *ui.SVG {
	svg, ok := iconSet()[name]
	if !ok {
		panic("app: no icon named " + name)
	}
	return svg
}

// iconButton is a button whose content is a drawing rather than a word. The
// accessible name stays a string: `label` is what assistive technology reads and
// what a test clicks by, so an icon-only control is never nameless.
//
// Size is the drawing's, not the button's: the caller keeps the hit area at
// headerActionSize or larger, because a 16-point drawing with a 16-point touch
// target is a coin toss on a phone.
func iconButton(c *ui.Context, name, label string) ui.Element {
	b := ui.Button(c, "")
	b.Label(label)
	return b.Children(func() {
		ui.Icon(c, icon(name)).Size(16, 16)
	})
}

// iconSquare is iconButton in a square hit area of `size` on both axes.
//
// It exists because a button's height otherwise comes from its content, so an
// icon-only button that was given only a Width came out 30 tall beside the rest
// of a 34-point toolbar — a row of squares that were not square. Setting both
// axes here keeps every cluster of icon controls on one grid.
func iconSquare(c *ui.Context, name, label string, size float32) ui.Element {
	return iconButton(c, name, label).Width(size).Height(size)
}

// bareIconSquare is iconSquare with no face of its own.
//
// A button built by the toolkit paints the theme's Surface and draws a border
// round it. That is right for a button standing on a page, and wrong for one
// laid on a pane of glass: four of them in a row put four rectangles on the
// glass and the group they were supposed to merge into never appears. This one
// keeps the role, the name, the hit area and the hover/press feedback, and
// paints nothing until it is hovered — the same treatment the toolkit gives a
// button inside its own Toolbar.
func bareIconSquare(c *ui.Context, name, label string, size float32) ui.Element {
	b := ui.ButtonBase(c)
	b.Label(label)
	b.Width(size).Height(size).Radius(RadiusPill).Center()
	b.Children(func() {
		ui.Icon(c, icon(name)).Size(16, 16)
	})
	return b
}

// wordedIconButton is an icon followed by its word, as one button.
//
// The button is built with an empty label and given its name explicitly, because
// Button's own label *is* its accessible name: building it with the word and
// then adding a Text element of the same word makes assistive technology read
// the name twice ("Add a source Add a source"), which is what this replaces.
func wordedIconButton(c *ui.Context, name, label string, size float32) ui.Element {
	b := ui.Button(c, "")
	b.Label(label)
	return b.Children(func() {
		ui.Icon(c, icon(name)).Size(size, size)
		ui.Text(c, label).FontSize(size).SingleLine()
	})
}
