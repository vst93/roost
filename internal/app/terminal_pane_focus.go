package app

import (
	"time"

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
//
// The treatment is drawn in cheap primitives — fills, a rounded border and
// short gradients — and moves in paneFocusDuration: a full-pane blur, a path
// mask or an animated wide shadow on every frame made the light feel heavier
// than the terminal it was pointing at.

// paneHoverFocus is how far a split pane comes toward the focused look while
// the pointer rests on it: enough to answer the pointer, well short of the
// pane that actually holds the keyboard.
const paneHoverFocus float32 = .34

// paneFocusDuration is the focus and hover glide on a split pane. Shorter than
// the general state change: the pane is large, and at 120 ms the light was
// still settling after the hand had already moved on.
const paneFocusDuration = 80 * time.Millisecond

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

// paneFocusRimColor is the one-pixel glass edge around a pane: the resting
// hairline mixed toward the lit rim of the focused pane by k.
func (p Palette) paneFocusRimColor(k float32) s.Color {
	k = clamp01(k)
	if p.isLight() {
		rim := p.glassRim()
		return rim.Alpha(.20).Mix(rim.Alpha(.40), k)
	}
	return s.RGBA(255, 255, 255, .08).Mix(s.RGBA(255, 255, 255, .24), k)
}

// paneFocusShadow is the lift under a split pane. One tight shadow instead of
// a wide blur and an accent bloom: enough to separate the focused slab without
// repainting a large blurred layer around all four sides.
func (p Palette) paneFocusShadow(active, hot bool) []s.BoxShadow {
	if p.isLight() {
		if active {
			return []s.BoxShadow{{Y: 2, Blur: 10, Spread: -2, Color: s.RGBA(0, 0, 0, .10)}}
		}
		if hot {
			return []s.BoxShadow{{Y: 1, Blur: 4, Color: s.RGBA(0, 0, 0, .05)}}
		}
		return nil
	}
	if active {
		return []s.BoxShadow{{Y: 3, Blur: 12, Spread: -2, Color: s.RGBA(0, 0, 0, .30)}}
	}
	if hot {
		return []s.BoxShadow{{Y: 1, Blur: 4, Color: s.RGBA(0, 0, 0, .16)}}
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

// paintPaneLineStyle draws the original split focus mark's inner highlight.
// The sheet itself carries the accent/hairline line border in this style.
func (a *App) paintPaneLineStyle(p *ui.Painter, r ui.Rect) {
	if r.W < 4 || r.H < 4 {
		return
	}
	rim := s.RGBA(255, 255, 255, .12)
	if a.pal.isLight() {
		rim = s.RGBA(255, 255, 255, .64)
	}
	p.Border(r, rim, 1, RadiusPanel-1)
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

	// Soft light across the upper glass, gone before it reaches the text: one
	// rectangle gradient rather than an inset blur around the whole pane.
	sheen := float32(.06)
	if a.pal.isLight() {
		sheen = .12
	}
	if h := min(r.H*.24, 40); h > 0 {
		p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: s.RGBA(255, 255, 255, sheen*k), At: 0},
				{Color: s.RGBA(255, 255, 255, 0), At: 1},
			},
		}, 0)
	}

	// The rim itself: a hairline all round, a crisp specular top lip and a
	// cooler accent-touched bottom lip. Parent clipping rounds the two strips
	// at the corners, so no path mask is needed for a lit edge.
	if rim := a.pal.paneFocusRimColor(k); rim.A > 0 {
		p.Border(r, rim, 1.2, radius)
	}
	topLip := s.RGBA(255, 255, 255, .55)
	bottomLip := a.pal.Accent.Alpha(.24)
	if a.pal.isLight() {
		topLip = s.RGBA(255, 255, 255, .90)
		bottomLip = a.pal.Accent.Alpha(.22)
	}
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1.4}, topLip.Alpha(k), 0)
	p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1.4, W: r.W, H: 1.4}, bottomLip.Alpha(k), 0)
}
