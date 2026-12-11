package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// A segmented control whose choice is a travelling lens.
//
// This is not the header's switch. That one is a capsule of glass holding a row of
// labels, and the chosen one is a fill inside it — right for a control that sits in the
// header's own bar, where the material is what tells a person it is a control at all.
//
// A control inside a panel or a dialog is already on glass. Laying a track of it there
// was the same mistake twice over: the material says "this floats above the window", and
// a second pane of it inside a panel says nothing except that the window likes glass.
// Here the track is a flat tint — the thing a row of choices sits in — and the choice is
// the only piece of material on it.
//
// And the lens travels. When a person changes the choice, the lens does not blink from
// one place to the next: it slides, growing slightly at the start and settling at the end,
// so the eye follows the thing that moved rather than re-finding the new one. The motion is
// the whole effect — a still lens is just a rounded rectangle — so it is the one thing this
// control does not simplify away.

// lensTrack is the flat trough a lens control's choices sit in.
//
// Flat on purpose. See the comment above: a pane of material inside a panel says nothing,
// and it was what made these controls heavier than the header's.
func (a *App) lensTrack(c *ui.Context, track ui.Element) ui.Element {
	return track.FillEqually().Padding(Space4).Gap(Space4).Radius(RadiusPill).
		Background(a.pal.lensTrough())
}

// lensChoice is one label of a lens control, with its glass lens when chosen.
//
// The lens is drawn under the labels rather than on the chosen one, because it has to
// travel between them: an element that is part of one segment cannot be in the air between
// two.
func (a *App) lensChoice(c *ui.Context, parts ui.SegmentedParts, i, count, selected int, label string, glyph string, focusSelected bool) (ui.Element, bool) {
	segment := parts.Segment(i).Grow(1).Basis(0).MinHeight(a.actionSize()).
		Radius(RadiusPill).Label(label).Background(ui.Transparent)
	chosen := i == selected
	ink := a.pal.Text2
	switch {
	case chosen:
		ink = a.pal.Text
		if focusSelected {
			segment.Focus()
		}
	case segment.Hovered() || segment.Pressed():
		ink = a.pal.Text
	}
	focused := segment.FocusVisible()
	if focused {
		segment.FocusRing(true)
	}
	segment.Children(func() {
		if glyph != "" {
			ui.Icon(c, icon(glyph)).Size(Space16, Space16).TextColor(ink)
			return
		}
		ui.Text(c, label).FontSize(FontLabel).TextColor(ink).MaxLines(1)
	})
	return segment, focused
}

// lensGlass is the travelling choice, drawn on the track.
//
// Its position animates and its size follows the segment it is over, so it arrives exactly
// where the label is. The spring is Snappy rather than a curve: a lens that eased in would
// look like it was being dragged, and a lens with a little bounce looks like something with
// weight slid into place.
func (a *App) lensGlass(c *ui.Context, track ui.Element, index, count int) {
	position := float32(index)
	if c.Preferences().ReduceMotion {
		position = track.Jump("lens-position", position)
	} else {
		position = track.AnimateTo("lens-position", position, ui.Snappy)
	}
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		inset, gap := Space4, Space4
		width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
		left := r.X + inset + position*(width+gap)
		height := max(0, r.H-2*inset)
		lens := ui.Rect{X: left, Y: r.Y + inset, W: width, H: height}
		radius := height / 2
		// The lens is glass, and it is the only glass here: the trough under it is flat, so
		// this is the one thing on the control that catches the light.
		a.pal.lensGlass().PaintMaterial(p, lens, [4]float32{radius, radius, radius, radius})
	})
}

// lensGlass is the material of a travelling choice.
//
// It is brighter than a popover's chosen row, because it is the only piece of material in
// its control and it has to read as raised from a flat trough rather than as a tint on one.
func (p Palette) lensGlass() chromeGlass {
	surface := p.glassSurface(.72, .66)
	surface.rim = p.glassRim().Alpha(.26)
	return surface
}

// lensTrough is the flat tint a lens control's choices sit in.
//
// Not glass: this is the ground the lens moves over, and a ground made of the same material
// as the thing on it would leave the lens with nothing to be brighter than.
func (p Palette) lensTrough() ui.Color {
	if p.isLight() {
		return ui.RGBA(0, 0, 0, .05)
	}
	return ui.RGBA(255, 255, 255, .07)
}

// lensSettle is how long a lens takes to arrive, for callers that need to know when the
// motion is over — a panel that closes mid-slide should not leave a lens in the air.
const lensSettle = 500 * time.Millisecond

// lensSegmented is a whole lens control: a flat trough, a travelling lens, and the labels.
//
// It is the counterpart of glassSegmented, and the difference between them is where they
// are used rather than what they do. A control in the window's own chrome is glass, because
// that is what tells a person it is a control at all; a control inside a panel, a dialog or
// a popup is on glass already, and there the material belongs to the choice alone.
func (a *App) lensSegmented(c *ui.Context, selected *int, labels ...string) ui.Element {
	if len(labels) == 0 {
		return ui.Element{}
	}
	index := min(max(*selected, 0), len(labels)-1)
	parts := ui.SegmentedBase(c, selected, len(labels))
	track := a.lensTrack(c, parts.Track)
	a.lensGlass(c, track, index, len(labels))
	track.Children(func() {
		for i, label := range labels {
			a.lensChoice(c, parts, i, len(labels), index, label, "", false)
		}
	})
	return track
}
