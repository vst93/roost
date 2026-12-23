package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A split screen has no room for a second heading over each half, so the pane
// that owns the keyboard has to say so through its glass. The old answer was a
// flat accent border, which read as a drawn outline rather than as a surface
// closer to the reader. This instead treats the focused pane as a thicker slab
// of the same liquid glass: lit along its top edge, cooler at its lower lip, a
// soft shadow lifting it above the deck, and a veil over the panes it is not.
//
// The lift is state, not colour alone: a pointer resting on an unfocused half
// brings its rim and shadow partway up while its veil clears, so "where the
// click will go" is visible before the click, and focus moving between halves
// glides the light rather than snapping a border from one to the other.

// paneHoverFocus is how far a split pane comes toward the focused look while
// the pointer rests on it: enough to answer the pointer, well short of the
// pane that actually holds the keyboard.
const paneHoverFocus float32 = .34

// paneFocusVeil is the wash over a pane that is not focused. It is deliberately
// light: a terminal is dense text, and a heavy scrim would dim the half a
// person is reading while they work in the other.
func (p Palette) paneFocusVeil(k float32) s.Color {
	rest := float32(.17)
	if p.isLight() {
		rest = .075
	}
	return s.RGBA(0, 0, 0, rest*(1-clamp01(k)))
}

// paneFocusRim is the gradient of a pane's glass edge: the resting hairline
// mixed toward the lit rim of the focused pane by k. The light is strongest at
// the top lip, fades through the sides and gains a touch of the accent at the
// bottom lip, where the glass catches what is under it.
func (p Palette) paneFocusRim(k float32) ui.LinearGradient {
	k = clamp01(k)
	type pair struct{ rest, lit s.Color }
	var pairs [4]pair
	if p.isLight() {
		rim := p.glassRim()
		pairs = [4]pair{
			{s.RGBA(255, 255, 255, 0), s.RGBA(255, 255, 255, .92)},
			{rim.Alpha(.26), s.RGBA(255, 255, 255, .46)},
			{rim.Alpha(.20), rim.Alpha(.44)},
			{rim.Alpha(.28), p.Accent.Alpha(.26)},
		}
	} else {
		pairs = [4]pair{
			{s.RGBA(255, 255, 255, .12), s.RGBA(255, 255, 255, .58)},
			{s.RGBA(255, 255, 255, .07), s.RGBA(255, 255, 255, .20)},
			{s.RGBA(255, 255, 255, .05), p.Accent.Alpha(.10)},
			{s.RGBA(255, 255, 255, .08), p.Accent.Alpha(.24)},
		}
	}
	at := [4]float32{0, .30, .64, 1}
	stops := make([]ui.GradientStop, 0, len(pairs))
	for i, c := range pairs {
		stops = append(stops, ui.GradientStop{Color: c.rest.Mix(c.lit, k), At: at[i]})
	}
	return ui.LinearGradient{Stops: stops, Angle: 180}
}

// paneFocusShadow is the lift under a split pane: a soft drop shadow offset
// below it and, when focused, a faint bloom of the accent so the selected half
// warms the seam around it without drawing a coloured line. Shadows are empty
// at rest, so the unfocused deck stays flat.
func (p Palette) paneFocusShadow(active, hot bool) []s.BoxShadow {
	if p.isLight() {
		if active {
			return []s.BoxShadow{
				{Y: 4, Blur: 18, Spread: -2, Color: s.RGBA(0, 0, 0, .16)},
				{Blur: 14, Color: p.Accent.Alpha(.10)},
			}
		}
		if hot {
			return []s.BoxShadow{{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, .08)}}
		}
		return nil
	}
	if active {
		return []s.BoxShadow{
			{Y: 6, Blur: 24, Spread: -2, Color: s.RGBA(0, 0, 0, .46)},
			{Blur: 18, Color: p.Accent.Alpha(.16)},
		}
	}
	if hot {
		return []s.BoxShadow{{Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, .26)}}
	}
	return nil
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// roundedRectPath traces a rounded rectangle into path, its corners cubic as
// the toolkit's own radius draws them.
func roundedRectPath(path *ui.Path, r ui.Rect, radius float32) {
	radius = max(min(radius, min(r.W, r.H)/2), 0)
	if radius <= 0 {
		path.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
		return
	}
	const corner = .55228475
	k := radius * corner
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	path.Reset()
	path.MoveTo(x0+radius, y0).
		LineTo(x1-radius, y0).
		CubeTo(x1-radius+k, y0, x1, y0+radius-k, x1, y0+radius).
		LineTo(x1, y1-radius).
		CubeTo(x1, y1-radius+k, x1-radius+k, y1, x1-radius, y1).
		LineTo(x0+radius, y1).
		CubeTo(x0+radius-k, y1, x0, y1-radius+k, x0, y1-radius).
		LineTo(x0, y0+radius).
		CubeTo(x0, y0+radius-k, x0+radius-k, y0, x0+radius, y0).
		Close()
}

// paintPaneFocus draws the focus treatment over one split pane, inside its
// clipped glass, at k from 0 (resting) to 1 (focused).
func (a *App) paintPaneFocus(p *ui.Painter, r ui.Rect, k float32) {
	k = clamp01(k)
	if r.W < 2 || r.H < 2 {
		return
	}
	if veil := a.pal.paneFocusVeil(k); veil.A > 0 {
		p.Fill(r, veil, 0)
	}
	if k <= .005 {
		return
	}
	radius := min(RadiusPanel, min(r.W, r.H)/2)

	// A quiet sheen across the upper glass, gone before it reaches the text.
	sheen := float32(.06)
	if a.pal.isLight() {
		sheen = .12
	}
	if h := min(r.H*.26, 48); h > 0 {
		p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: s.RGBA(255, 255, 255, sheen*k), At: 0},
				{Color: s.RGBA(255, 255, 255, 0), At: 1},
			},
		}, 0)
	}

	// Light catching the inside of the top lip, and a faint accent bloom in
	// the glass around the edges: both stay inside the rim so the terminal
	// keeps its own colours.
	topLight := s.RGBA(255, 255, 255, .18)
	if a.pal.isLight() {
		topLight = s.RGBA(255, 255, 255, .62)
	}
	p.InsetShadow(r, radius, 0, 1, 4, 0, topLight.Alpha(k))
	bloom := a.pal.Accent.Alpha(.10)
	if a.pal.isLight() {
		bloom = a.pal.Accent.Alpha(.07)
	}
	p.InsetShadow(r, radius, 0, 0, 14, 0, bloom.Alpha(k))

	// The rim itself: a gradient stroke around the rounded edge, lit at the
	// top and cooling toward the bottom.
	const inset, width = float32(.75), float32(1.5)
	edge := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}
	if edge.W <= 0 || edge.H <= 0 {
		return
	}
	var path ui.Path
	roundedRectPath(&path, edge, max(min(radius-inset, min(edge.W, edge.H)/2), 0))
	p.StrokePathGradient(&path, width, a.pal.paneFocusRim(k))
}
