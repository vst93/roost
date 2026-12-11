package app

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A row's state is a piece of glass, not a dot.
//
// The window's material is light through a pane: a tint that takes its colour from
// what is behind it, a rim that catches the light on one edge, and a body that is
// never quite flat. A row's state belongs to that language rather than sitting on top
// of it as a coloured circle — so each state is drawn as a small lens, and what
// differs between them is what the light in it is doing.
//
//   - idle: nothing at all. A mark that means "no news" is a mark a person learns to
//     read past, and a column that is sometimes empty and sometimes not moves the
//     title as a turn starts. A row with nothing to say says nothing.
//   - waiting on a person: a still lens with a slow ring leaving it. Nothing inside
//     is moving because nothing is running, so the only motion is the one thing that
//     is true — it is calling out. One ring, every 2.8 seconds, faint enough that six
//     of them do not read as a light show.
//   - working: a lens with a highlight travelling round its rim, and a body that
//     fills and empties as it goes. This is the one that has to be alive, and the
//     motion is light moving through glass rather than a spinner turning: a spinner
//     says "wait", and a highlight running the inside of a rim says "something is
//     happening in here".
//
// All three occupy the same twelve-point box, so a title never shifts as a state
// changes, and all three are painted rather than built: a mark that changes every
// frame must not rebuild the list around it.

// statusMarkSize is the box a row's state occupies, whatever it is.
const statusMarkSize float32 = 12

// The lens itself: a disc that fills most of the box, so a row's second line starts
// on a predictable column.
const statusLensRadius float32 = 5

// statusMark draws a row's state, or nothing when there is nothing to say.
func (a *App) statusMark(status core.Status, pending int) {
	// A count of waiting requests is the loudest thing a row can say, and a number is
	// the whole of it.
	if pending > 0 {
		// TODO(mygo 1.0): .TextColor(a.pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(itoa(pending)).Style(s.FontSize(FontLabel), s.FixedLineHeight(14), s.FontWeight(s.Bold), s.TextColor(a.pal.Bg), s.Background(a.pal.Blocked), s.Padding(0, Space4), s.Radius(RadiusPill), s.NoShrink(true)).
			Label(S("status.waiting")).Tooltip(S("status.waiting"))
		return
	}
	bucket := core.BucketOf(status)
	if bucket != core.BucketNeedsYou && bucket != core.BucketWorking {
		// Idle has no mark. The space is still reserved, so a row's layout is the
		// same in every state and the list does not reflow as turns start and end.
		ui.Box().Style(s.Width(statusMarkSize), s.Height(statusMarkSize), s.NoShrink(true)).AccessHidden(true)
		return
	}
	box := ui.Box().Style(s.Width(statusMarkSize), s.Height(statusMarkSize), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	// The mark is painted in the paint, not built: a state that changes every frame
	// would otherwise lay the whole list out again for a few pixels of light.
	box.DrawOver(func(p *ui.Painter, r ui.Rect) {
		center := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		if bucket == core.BucketWorking {
			a.paintWorkingLens(p, center)
			return
		}
		a.paintWaitingLens(p, center)
	})
	if bucket == core.BucketWorking {
		box.Label(S("status.working"))
	} else {
		box.Label(S("status.blocked"))
	}
}

// paintWorkingLens is the working state: light running round a lens's rim.
//
// It is a conic gradient whose bright stop travels, over a body that is lit from the
// side the highlight is on. That is the whole trick — the rim is not a spinning
// arc, and the body is not a pulsing dot; it is one light source moving, and both
// the rim and the body follow it. A spinner turns a shape; this moves a light.
func (a *App) paintWorkingLens(p *ui.Painter, center ui.Point) {
	t := lensPhase(p.Now(), 1800)
	ink := a.pal.Working
	body := ui.Rect{
		X: center.X - statusLensRadius, Y: center.Y - statusLensRadius,
		W: statusLensRadius * 2, H: statusLensRadius * 2,
	}
	// The body: glass, so it takes the state's colour as a tint rather than as a
	// fill, with a radial sheen that sits where the highlight is.
	p.FillRadialGradient(body, ui.RadialGradient{
		Center: ui.Point{X: .5 + .30*float32(math.Cos(t)), Y: .5 + .30*float32(math.Sin(t))},
		Radius: statusLensRadius,
		Stops: []ui.GradientStop{
			{Color: ink.Alpha(.55), At: 0},
			{Color: ink.Alpha(.18), At: 1},
		},
	}, statusLensRadius)
	// The rim: bright where the light is, dim on the far side. A ring of short arcs,
	// each with the alpha its angle from the highlight deserves, because a painter
	// has no conic stroke — and arcs are the right primitive anyway: what a person
	// sees is a rim lit unevenly, not a gradient object.
	const segments = 24
	for i := 0; i < segments; i++ {
		// Each segment covers a slice of the circle, and its alpha falls off with the
		// distance from the travelling highlight.
		from := float64(i) / segments * 2 * math.Pi
		delta := math.Abs(math.Remainder(from-t, 2*math.Pi))
		lit := .10 + .85*math.Pow(math.Max(0, 1-delta/math.Pi), 3)
		a.arc(p, center, statusLensRadius, float32(from), float32(2*math.Pi/segments+0.02), 1.5, ink.Alpha(float32(lit)))
	}
	// A single point of light, riding the rim. Without it the ring is a gradient;
	// with it there is something to follow.
	light := float32(1.1)
	p.Fill(ui.Rect{
		X: center.X + float32(math.Cos(t))*statusLensRadius - light,
		Y: center.Y + float32(math.Sin(t))*statusLensRadius - light,
		W: light * 2, H: light * 2,
	}, ink.Alpha(.95), light)
}

// paintWaitingLens is the waiting state: a still lens with a ring leaving it.
//
// Nothing is running, so nothing inside moves. What moves is the one true thing about
// this state — it is calling out — and it says so once every 2.8 seconds, quietly.
func (a *App) paintWaitingLens(p *ui.Painter, center ui.Point) {
	ink := a.pal.Blocked
	t := lensPhase(p.Now(), 2800)
	// The lens: solid enough to be seen at a glance, with a rim so it belongs to the
	// same family as the working one.
	body := ui.Rect{
		X: center.X - statusLensRadius + 1, Y: center.Y - statusLensRadius + 1,
		W: (statusLensRadius - 1) * 2, H: (statusLensRadius - 1) * 2,
	}
	p.FillRadialGradient(body, ui.RadialGradient{
		Center: ui.Point{X: .35, Y: .3},
		Radius: statusLensRadius,
		Stops: []ui.GradientStop{
			{Color: ink.Alpha(.95), At: 0},
			{Color: ink.Alpha(.62), At: 1},
		},
	}, statusLensRadius-1)
	// The ring: one, expanding from the lens and fading as it goes. It is drawn from
	// the same phase every time, so it reads as a signal rather than as a pulse.
	grow := float32(t / (2 * math.Pi))
	if grow > .75 {
		// Three quarters of the cycle is the ring's life; the rest is the pause that
		// keeps it from becoming a heartbeat monitor.
		return
	}
	r := reach(statusLensRadius, grow)
	p.Border(ui.Rect{
		X: center.X - r, Y: center.Y - r, W: r * 2, H: r * 2,
	}, ink.Alpha(alpha(grow)), 1, r)
}

// lensPhase is where a mark's motion is, from the window's own clock.
//
// It is read from the paint's clock rather than from state this window increments: a
// mark that advanced once per build would freeze whenever the view was not rebuilt,
// and one advanced per paint would run at whatever rate the window happens to paint.
func lensPhase(now interface{ UnixMilli() int64 }, periodMs float64) float64 {
	return math.Mod(float64(now.UnixMilli()), periodMs) / periodMs * 2 * math.Pi
}

// arc paints one slice of a circle as a short straight stroke between its ends.
//
// At these sizes — a five-point radius — a chord and its arc differ by less than a
// tenth of a point, so the chord is the arc, and it costs one fill instead of a path.
func (a *App) arc(p *ui.Painter, center ui.Point, radius float32, from, sweep, width float32, c s.Color) {
	x0 := center.X + float32(math.Cos(float64(from)))*radius
	y0 := center.Y + float32(math.Sin(float64(from)))*radius
	x1 := center.X + float32(math.Cos(float64(from+sweep)))*radius
	y1 := center.Y + float32(math.Sin(float64(from+sweep)))*radius
	// A rectangle between the two points, grown by half the stroke width so the
	// segments meet rather than leaving a dotted rim.
	dx, dy := x1-x0, y1-y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length == 0 {
		return
	}
	// The midpoint, and the perpendicular the stroke is wide along.
	mid := ui.Point{X: (x0 + x1) / 2, Y: (y0 + y1) / 2}
	perp := ui.Point{X: -dy / length * width / 2, Y: dx / length * width / 2}
	p.Fill(ui.Rect{
		X: mid.X - length/2 - perp.Y, Y: mid.Y - width/2 - perp.X,
		W: length + width, H: width,
	}, c, width/2)
}

// reach is how far the waiting ring has travelled, from the lens outwards.
func reach(radius, grow float32) float32 {
	return radius * (.9 + 1.5*grow)
}

// alpha is how visible the waiting ring is: it fades as it goes, so it leaves rather
// than pulsing in place.
func alpha(grow float32) float32 {
	return .55 * (1 - grow/.75)
}
