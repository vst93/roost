package app

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// A row's status is a mark, not a word.
//
// The list is scanned, not read: what a person wants from it is "which of these
// wants me" and "which is moving", and both are answerable by a shape. The word
// "working" beside a dot said the same thing twice and took the width a title
// needed.
//
// Three states, three behaviours:
//
//   - waiting on a person: a filled dot in the blocked ink, still. It is not moving
//     because nothing is; it is the one mark that should feel like it is looking back.
//   - working: a ring that breathes. The animation is the message — a still mark
//     cannot distinguish "busy right now" from "finished" — and it is one value
//     animated, at a period slow enough to read as breathing rather than as a
//     spinner. A spinner says "wait"; this says "alive".
//   - idle: a hollow dot in the quiet ink. Present, so the column does not jump, and
//     clearly not asking for anything.
//
// Every mark is six points in a twelve-point box, so a row's title never shifts as a
// status changes.

// statusMarkSize is the box a row's status mark occupies, whatever its state.
const statusMarkSize float32 = 12

// statusMark draws a row's state.
func (a *App) statusMark(c *ui.Context, status core.Status, pending int) {
	// A count of waiting requests is the loudest thing a row can say, and a number
	// is the whole of it: a sentence beside a dot made the row jump as it changed.
	if pending > 0 {
		ui.Text(c, itoa(pending)).FontSize(FontLabel).FixedLineHeight(14).Bold().
			TextColor(a.pal.Bg).Background(a.pal.Blocked).
			Padding(0, Space4).Radius(RadiusPill).Shrink(0).
			Label(S("status.waiting")).Tooltip(S("status.waiting"))
		return
	}
	box := ui.Box(c).Size(statusMarkSize, statusMarkSize).Center().Shrink(0)
	switch core.BucketOf(status) {
	case core.BucketNeedsYou:
		box.Children(func() {
			ui.Box(c).Size(6, 6).Radius(RadiusPill).Background(a.pal.Blocked)
		})
		box.Label(S("status.blocked"))
	case core.BucketWorking:
		// The pulse is drawn, not built.
		//
		// A mark that breathes has to change every frame, and a change made while
		// the view builds rebuilds the view: the whole list is laid out again for
		// a dot's opacity, which is the one thing in this window that should never
		// cost a layout. DrawOver runs in the paint, so the dot's ring moves and
		// nothing else in the window knows.
		box.DrawOver(func(p *ui.Painter, r ui.Rect) {
			grow := float32(.5 + .5*math.Sin(pulsePhase(c)))
			center := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
			p.Fill(ui.Rect{X: center.X - 5, Y: center.Y - 5, W: 10, H: 10},
				a.pal.Working.Alpha(.30+.40*grow), 5)
			inner := float32(2) + 2*grow
			p.Fill(ui.Rect{X: center.X - inner, Y: center.Y - inner, W: inner * 2, H: inner * 2},
				a.pal.Working.Alpha(.75+.25*grow), inner)
		})
		box.Label(S("status.working"))
	default:
		box.Children(func() {
			ui.Box(c).Size(6, 6).Radius(RadiusPill).Border(1.5, a.pal.DotColor(int(view.RoleOf(status))))
		})
	}
}

// pulsePhase is where the working breath is, from the window's clock.
//
// It is read from the frame time rather than from state this window increments: a
// pulse that advanced once per build would stop whenever the view was not rebuilt,
// and one advanced per paint would run at whatever rate the window happens to paint.
func pulsePhase(c *ui.Context) float64 {
	ms := float64(c.Now().UnixMilli())
	// A breath every 2.4 seconds: slow enough to be a pulse and not a spinner, and
	// slow enough that six working rows do not read as a strobe.
	return ms / 2400 * 2 * math.Pi
}
