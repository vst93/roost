package app

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// lensControl is the one way this window draws a row of choices that are not the header's.
//
// The header's segmented control is a capsule of glass with a fill inside it: there the
// material is what tells a person the thing is a control at all. Everywhere else — a panel,
// a dialog, a popover — the surface is already glass, so a second pane of it says nothing
// except that the window likes glass. Those get a flat trough, and the chosen option carries
// the only piece of material on the control: a lens.
//
// The lens travels. Changing the choice slides it on a spring rather than blinking it from
// one place to the next, so the eye follows the thing that moved instead of re-finding the
// new one. That is the whole effect — a still lens is only a rounded rectangle — so it is
// the part this control does not simplify away.
//
// It is also a slider: pressing and dragging across the track picks the option under the
// pointer as it goes, which is how a person expects a row of choices to behave once it has
// something that visibly moves. A control that only answers clicks makes its own motion look
// decorative.
//
// There is one implementation, so a facet in the filter panel, a preference in settings and
// a row in the quick-settings popover all behave the same — including the case that made
// this a component: a facet whose options are split across more than one line used to draw
// a lens per line, and a lens on a line with no choice in it had nothing to animate from.

// lensOption is one choice of a lens control.
type lensOption struct {
	// key identifies the option's element, so its focus and hover survive a redraw.
	key string
	// label is what the option says.
	label string
	// glyph, when set, is drawn instead of the label.
	glyph string
	// tooltip is the whole story of the option, for a glyph that cannot say it.
	tooltip string
}

// lensRow is one line of a lens control: the options that share a trough.
type lensRow struct {
	// key identifies the trough itself, which is what carries the lens's animation. It has
	// to be stable across redraws or the lens has nothing to travel from.
	key string
	// options are the choices on this line.
	options []lensOption
	// selected is which of them is chosen, or -1 when the choice is on another line.
	selected int
	// focusSelected puts the keyboard on the chosen option rather than on the row: a panel
	// whose first key press should land on the current value rather than on its first choice.
	focusSelected bool
}

// lensControl is a whole lens control: one trough per row, one lens on the chosen option.
//
// A row whose selected is -1 gets no lens. That is not a degenerate case to paper over: a
// facet can hold more choices than fit on one line, and a lens drawn on a line that holds
// none of them would be a lens over nothing — which is exactly what made the location facet
// flash instead of slide, since every row was drawing one.
func (a *App) lensControl(c *ui.Context, rows []lensRow, onPick func(row, option int)) (focused bool) {
	for i := range rows {
		row := rows[i]
		// SegmentedBase gives the row its arrows and its radio semantics; the look is this
		// window's, and the lens is drawn on the track rather than in a segment.
		selected := max(row.selected, 0)
		parts := ui.SegmentedBase(c.Key(row.key), &selected, len(row.options))
		track := parts.Track.Gap(Space4).Padding(Space4).Radius(RadiusPill).
			Background(a.pal.lensTrough())
		if row.selected >= 0 {
			a.lensOn(c, track, row.key, row.selected, len(row.options))
		}
		// Dragging picks as the pointer crosses: the options are buttons, so a press that
		// moves is still a press on one of them, and what a person means by dragging across
		// a row of choices is "this one now".
		// A press is reported every frame it is held, and a click lands once at the end of
		// one; both mean the same thing here, so the pick is taken from whichever arrives and
		// only once for the row.
		var picked = -1
		track.Children(func() {
			for j, option := range row.options {
				chosen := j == row.selected
				seg := ui.ButtonBase(c).Key(row.key+"/"+option.key).
					Label(option.label).Role(ui.RoleRadio).Checked(chosen).
					Grow(1).Basis(0).MinHeight(a.actionSize()).Radius(RadiusPill).Padding(0, Space4)
				ink := a.pal.Text2
				if chosen {
					ink = a.pal.Text
				} else if seg.Hovered() || seg.Pressed() {
					ink = a.pal.Text
				}
				if seg.FocusVisible() {
					seg.FocusRing(true)
				}
				if seg.Focused() {
					focused = true
				}
				if chosen && row.focusSelected {
					seg.Focus()
				}
				if option.tooltip != "" {
					seg.Tooltip(option.tooltip)
				}
				seg.Children(func() {
					if option.glyph != "" {
						ui.Icon(c, icon(option.glyph)).Size(Space16, Space16).TextColor(ink)
						return
					}
					text := ui.Text(c, option.label).FontSize(FontLabel).TextColor(ink).MaxLines(1)
					if chosen {
						text.Bold()
					}
				})
				if (seg.Pressed() || seg.Clicked()) && !chosen {
					picked = j
				}
			}
		})
		// A press that began on the chosen option still has to be able to drag away from it,
		// so the pick is taken from whichever option the pointer is on rather than from a
		// click alone. One call per frame: a press held over an option reports itself every
		// frame, and the choice it asks for is already set after the first.
		if picked >= 0 && picked != row.selected {
			onPick(i, picked)
		}
	}
	return focused
}

// lensOn draws the choice on a row.
//
// Still, it is a plain fill — the same flat capsule the header's segmented control uses.
// That is what a chosen thing looks like when nothing is happening.
//
// While it changes, it is not: it lifts off the trough, turns to glass, swells past the
// bounds it sits in, travels, and settles back into a fill at its new place. The lift is
// what makes it read as a thing rather than a highlight being moved, and the swell is what
// makes the flight visible at all in a control only a few points tall — a capsule that
// stayed inside the trough would have nothing to show for the distance it crossed.
//
// The curve is one bell: sin(πt) rises from nothing, peaks halfway and comes back. So the
// same value drives the lift, the swell and the opacity, and they cannot drift apart: the
// capsule is at its most glassy, most transparent and most oversized exactly when it is
// furthest from both ends, which is exactly when it is in the air.
func (a *App) lensOn(c *ui.Context, track ui.Element, key string, index, count int) {
	position := float32(index)
	if c.Preferences().ReduceMotion {
		position = track.Jump("lens-"+key, position)
	} else {
		position = track.AnimateTo("lens-"+key, position, ui.Snappy)
	}
	// How far the capsule is from the option it belongs on: 0 when it is there, 1 when it is
	// a whole option away. That distance is the whole flight — no separate animation to keep
	// in step with the position, and no way for the two to disagree about when it lands.
	offset := position - float32(index)
	if offset < 0 {
		offset = -offset
	}
	// The bell: rises to 1 halfway between two options and falls back to 0 on arrival, so
	// the capsule is at its most lifted, most transparent and most oversized exactly when it
	// is furthest from both ends.
	lift := float32(math.Sin(math.Pi * math.Min(1, float64(offset))))
	if c.Preferences().ReduceMotion {
		lift = 0
	}
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		inset, gap := Space4, Space4
		width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
		left := r.X + inset + position*(width+gap)
		height := max(0, r.H-2*inset)
		if lift < .02 {
			// At rest: the flat fill a chosen thing is.
			p.Fill(ui.Rect{X: left, Y: r.Y + inset, W: width, H: height},
				a.pal.lensChosen(), height/2)
			return
		}
		// In the air: it swells past the trough and rises clear of it, so the flight is
		// visible in a control only a few points tall.
		swell := height * .30 * lift
		box := ui.Rect{
			X: left - swell,
			Y: r.Y + inset - swell - lift*Space8,
			W: width + 2*swell,
			H: height + 2*swell,
		}
		radius := box.H / 2
		// Glass while it flies, with the fill fading back in as it lands.
		glass := a.pal.lensGlass()
		glass.tint = glass.tint.Alpha(.40 + .60*(1-lift))
		glass.PaintMaterial(p, box, [4]float32{radius, radius, radius, radius})
		p.Fill(box, a.pal.lensChosen().Alpha(1-lift), radius)
	})
}

// lensChosen is the fill of a chosen option at rest.
//
// The same solid capsule the header's segmented control uses: a choice is a fill, and the
// glass is what happens while it moves rather than what it is.
func (p Palette) lensChosen() ui.Color {
	if p.isLight() {
		return ui.RGBA(255, 255, 255, .92)
	}
	return ui.RGBA(255, 255, 255, .16)
}

// lensGlass is the material of a travelling choice.
//
// Brighter than a popover's chosen row, because it is the only piece of material in its
// control: it has to read as raised from a flat trough rather than as a tint on one.
func (p Palette) lensGlass() chromeGlass {
	surface := p.glassSurface(.72, .66)
	surface.rim = p.glassRim().Alpha(.26)
	return surface
}

// lensTrough is the flat tint a lens control's choices sit in.
//
// Not glass: this is the ground the lens moves over, and a ground of the same material as
// the thing on it would leave the lens with nothing to be brighter than.
func (p Palette) lensTrough() ui.Color {
	if p.isLight() {
		return ui.RGBA(0, 0, 0, .05)
	}
	return ui.RGBA(255, 255, 255, .07)
}
