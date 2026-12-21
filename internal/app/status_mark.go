package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A row's state is a small matrix of light-emitting diodes, at the row's right
// edge and centred on its height.
//
// It used to be a lens sitting on the second line. That put the loudest thing
// about a row — whether its agent is working or waiting on a person — in the
// middle of its metadata, where it read as one more grey fact beside the age.
// The right edge is where a list puts the state of its things, and centring it
// on the row's height makes it a mark for the whole row rather than for its
// second line.
//
// The mark is a 3×3 grid of LEDs:
//
//   - working: a green wave travels diagonally through the grid. Each diode
//     flashes as the crest reaches it and fades behind it, so the matrix reads
//     as one thing moving rather than nine things blinking.
//   - waiting on a person: the whole grid breathes in the blocked colour, all
//     together and slowly. Nothing is running, so the motion is a call rather
//     than a flow.
//   - finished and not read yet: the whole grid is lit steadily in a cool done
//     colour, at full brightness. Nothing is running, so nothing moves; the
//     light stays on until the person opens the row and reads the reply.
//   - finished and read: the same steady grid, dimmed. The turn is over and
//     nothing needs the person, so the mark is a quiet fact rather than a call.
//   - stopped with nothing to say (idle, unknown): nothing at all. A mark that
//     means "no news" is a mark a person learns to read past, and a row with
//     nothing to say says nothing — not even a reserved box.
//
// Each diode is a glowing core inside a soft halo, so the grid reads as light
// on the row's surface rather than as nine flat dots. The mark is painted, not
// built: a state that changes every frame must not lay the list out again.

const (
	// statusMarkSize is the box a row's state occupies, whatever it is.
	statusMarkSize float32 = 12
	// statusLEDGrid is how many diodes the matrix has on a side.
	statusLEDGrid = 3
	// statusLEDPitch is the distance between two diodes' centres.
	statusLEDPitch float32 = 4
	// statusLEDCore is the radius of the lit diode itself.
	statusLEDCore float32 = 1.25
	// statusLEDGlow is how far the halo reaches from the diode's centre.
	statusLEDGlow float32 = 2.5
)

// statusMarkKind is what a row's matrix is saying.
type statusMarkKind int

const (
	markWorking statusMarkKind = iota
	markBlocked
	markDoneUnread
	markDone
)

// statusMark draws a row's state, or nothing when there is nothing to say.
func (a *App) statusMark(status core.Status, pending, unread int) {
	// A count of waiting requests is the loudest thing a row can say, and a number is
	// the whole of it.
	if pending > 0 {
		ui.Text(itoa(pending)).Style(s.FontSize(FontLabel), s.FixedLineHeight(14), s.FontWeight(s.Bold), s.TextColor(a.pal.Bg), s.Background(a.pal.Blocked), s.Padding(0, Space4), s.Radius(RadiusPill), s.NoShrink(true)).
			Label(S("status.waiting")).Tooltip(S("status.waiting"))
		return
	}
	kind, ok := statusMarkKindFor(status, unread)
	if !ok {
		return
	}
	ink := a.pal.WorkingLED
	switch kind {
	case markBlocked:
		ink = a.pal.BlockedLED
	case markDoneUnread, markDone:
		ink = a.pal.DoneLED
	}
	box := ui.Box().Style(s.Width(statusMarkSize), s.Height(statusMarkSize), s.NoShrink(true))
	// The mark is painted in the paint, not built: a state that changes every frame
	// would otherwise lay the whole list out again for a few pixels of light.
	box.DrawOver(func(p *ui.Painter, r ui.Rect) {
		a.paintLEDMatrix(p, r, ink, kind)
	})
	switch kind {
	case markBlocked:
		box.Label(S("status.blocked"))
	case markDoneUnread:
		box.Label(S("status.doneUnread"))
	case markDone:
		box.Label(S("status.done"))
	default:
		box.Label(S("status.working"))
	}
}

// statusMarkKindFor decides which matrix a row carries, if any. A finished
// turn always says so; one nobody has read yet is the brightest form of it.
// Idle and unknown rows have nothing to say.
func statusMarkKindFor(status core.Status, unread int) (statusMarkKind, bool) {
	switch core.BucketOf(status) {
	case core.BucketNeedsYou:
		return markBlocked, true
	case core.BucketWorking:
		return markWorking, true
	}
	if status == core.StatusDone {
		if unread > 0 {
			return markDoneUnread, true
		}
		return markDone, true
	}
	return markWorking, false
}

// paintLEDMatrix paints the grid: a wave for working, a breath for blocked,
// a steady light for finished.
func (a *App) paintLEDMatrix(p *ui.Painter, r ui.Rect, ink s.Color, kind statusMarkKind) {
	still := p.ReduceMotion() || kind == markDoneUnread || kind == markDone
	phase := 0.0
	if !still {
		period := 1500 * time.Millisecond
		if kind == markBlocked {
			period = 2200 * time.Millisecond
		}
		phase = float64(p.Now().UnixMilli()%period.Milliseconds()) / float64(period.Milliseconds())
		p.AnimationFrameRate(30)
	}
	hot := ink.Mix(s.RGBA(255, 255, 255, 1), .55)
	for row := range statusLEDGrid {
		for col := range statusLEDGrid {
			level := ledLevel(col, row, phase, kind, still)
			cx := r.X + statusLEDPitch*(float32(col)+.5)
			cy := r.Y + statusLEDPitch*(float32(row)+.5)
			// The halo: a soft bloom that fades to nothing, so an unlit diode
			// still leaves a ghost in the glass.
			p.FillRadialGradient(ui.Rect{
				X: cx - statusLEDGlow, Y: cy - statusLEDGlow,
				W: statusLEDGlow * 2, H: statusLEDGlow * 2,
			}, ui.RadialGradient{
				Center: ui.Point{X: .5, Y: .5},
				Radius: statusLEDGlow,
				Stops: []ui.GradientStop{
					{Color: ink.Alpha(.42 * level), At: 0},
					{Color: ink.Alpha(.14 * level), At: .55},
					{Color: ink.Alpha(0), At: 1},
				},
			}, statusLEDGlow)
			// The diode: a hot centre, brightest where the light source sits.
			p.FillRadialGradient(ui.Rect{
				X: cx - statusLEDCore, Y: cy - statusLEDCore,
				W: statusLEDCore * 2, H: statusLEDCore * 2,
			}, ui.RadialGradient{
				Center: ui.Point{X: .42, Y: .38},
				Radius: statusLEDCore,
				Stops: []ui.GradientStop{
					{Color: hot.Alpha(.30 + .70*level), At: 0},
					{Color: ink.Alpha(.22 + .78*level), At: 1},
				},
			}, statusLEDCore)
		}
	}
}

// ledLevel is how lit one diode is, from zero to one.
func ledLevel(col, row int, phase float64, kind statusMarkKind, still bool) float32 {
	switch kind {
	case markDoneUnread:
		// Finished and unread: the grid is fully lit and still. Nothing is
		// running, so no motion; the light stays on until the row is read.
		return .85
	case markDone:
		// Finished and read: the same still light, dimmed to a quiet fact.
		return .42
	}
	if still {
		if kind == markBlocked {
			return .85
		}
		return .75
	}
	if kind == markBlocked {
		// One slow breath of the whole grid: all together, because nothing is
		// running and the only thing true is that it is calling out.
		breath := .5 + .5*math.Cos(2*math.Pi*phase)
		return .30 + .70*float32(math.Pow(breath, 1.6))
	}
	// A diagonal wave: the crest reaches each diode a step after the one above
	// and to its left, and decays behind it. The diagonal offset is small
	// enough that every diode fires once per cycle.
	u := phase - float64(col+row)*.11
	u -= math.Floor(u)
	return .16 + .84*float32(math.Pow(1-u, 3))
}
