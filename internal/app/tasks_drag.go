package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// taskMoveAllowed reports whether the board and list accept dropping a ticket
// from one stage onto another. The server still decides; refusing early lets
// the palette say why instead of posting a request that bounces.
func taskMoveAllowed(from, to tasks.State) bool {
	if from == to || to == "" {
		return false
	}
	switch from {
	case tasks.StateBacklog:
		return to == tasks.StateQueued || to == tasks.StateCanceled
	case tasks.StateQueued:
		return to == tasks.StateBacklog || to == tasks.StateCanceled
	case tasks.StateRunning, tasks.StateIntegrating:
		return to == tasks.StateCanceled
	case tasks.StateReview, tasks.StateBlocked:
		return to == tasks.StateDone || to == tasks.StateQueued || to == tasks.StateBacklog
	case tasks.StateDone:
		return to == tasks.StateReview
	}
	return false
}

// noteTaskDropSlot records the rectangle of one drop target as it is painted,
// so a drag can ask which stage sits under the pointer.
func (a *App) noteTaskDropSlot(st tasks.State, r ui.Rect) {
	if a.taskDropRect == nil {
		a.taskDropRect = map[tasks.State]ui.Rect{}
	}
	a.taskDropRect[st] = r
}

// noteTaskCardRect records where each card was painted, so the drop
// placeholder can sit after the cards already in the target stage.
func (a *App) noteTaskCardRect(id string, r ui.Rect) {
	if a.taskCardRect == nil {
		a.taskCardRect = map[string]ui.Rect{}
	}
	a.taskCardRect[id] = r
}

// taskDropTargetAt returns the stage whose drop rectangle holds the point.
func (a *App) taskDropTargetAt(x, y float32) tasks.State {
	for st, r := range a.taskDropRect {
		if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return st
		}
	}
	return ""
}

// taskDragPointer is the drag gesture on a card: press, move past a small
// slop, then release over another stage to move the ticket there.
func (a *App) taskDragPointer(t *tasksOverview, tk tasks.Task) func(ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if a.phone() {
			// A finger drag on a card fights the list's scroll; phones move
			// tickets from the card menu instead.
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			a.taskDragID = tk.ID
			a.taskDragFrom = tk.State
			a.taskDragStartX = ev.Window.X
			a.taskDragStartY = ev.Window.Y
			a.taskDragActive = false
			a.taskDragTarget = ""
		case ui.PointerMove:
			if a.taskDragID != tk.ID {
				return
			}
			if !a.taskDragActive {
				if abs32(ev.Window.X-a.taskDragStartX) < 8 && abs32(ev.Window.Y-a.taskDragStartY) < 8 {
					return
				}
				a.taskDragActive = true
				a.taskDragHint = ""
			}
			target := a.taskDropTargetAt(ev.Window.X, ev.Window.Y)
			if target != a.taskDragTarget {
				a.taskDragTarget = target
				a.refresh()
			}
		case ui.PointerRelease, ui.PointerCancel:
			if a.taskDragID != tk.ID {
				return
			}
			id, from, active, target := a.taskDragID, a.taskDragFrom, a.taskDragActive, a.taskDragTarget
			a.taskDragID = ""
			a.taskDragActive = false
			a.taskDragTarget = ""
			if !active {
				return
			}
			// A drag that ends on the same card still lands as a click, so
			// remember when one finished and let the card ignore that click.
			a.taskDragEndAt = time.Now()
			a.refresh()
			if target == "" || target == from {
				return
			}
			if !taskMoveAllowed(from, target) {
				a.showTaskDragHint(S("tasks.drag.blocked"))
				return
			}
			a.runTaskMove(id, string(target))
		}
	}
}

// showTaskDragHint flashes a one-line hint for a moment, then clears it.
func (a *App) showTaskDragHint(msg string) {
	a.taskDragHint = msg
	a.taskDragHintSeq++
	seq := a.taskDragHintSeq
	time.AfterFunc(1600*time.Millisecond, func() {
		a.updateQuiet(func() {
			if a.taskDragHintSeq == seq {
				a.taskDragHint = ""
				a.refresh()
			}
		})
	})
	a.refresh()
}

// taskDropBackground is the wash a stage shows while a dragged card hangs over
// it: the accent when the drop would be accepted, a soft danger when not.
func (a *App) taskDropBackground(st tasks.State) (s.Color, bool) {
	if !a.taskDragActive || a.taskDragTarget != st {
		return s.Color{}, false
	}
	if st == a.taskDragFrom {
		// The stage the card came from is where it already is: hovering it
		// is a no-op, not a refused drop, so it stays plain.
		return s.Color{}, false
	}
	if taskMoveAllowed(a.taskDragFrom, st) {
		return a.pal.AccentTint, true
	}
	return a.pal.Danger.Alpha(.14), true
}

// taskDragPulse is the breathing value (0..1) a drop placeholder shows while
// a card hangs over a stage, and it asks for the next frame so the pulse keeps
// moving for as long as the drag lasts.
func (a *App) taskDragPulse(p *ui.Painter) float32 {
	if p.ReduceMotion() {
		return 1
	}
	const period = 900 * time.Millisecond
	u := float64(p.Now().UnixMilli()%period.Milliseconds()) / float64(period.Milliseconds())
	p.RepaintAfter(time.Second / 30)
	return float32(0.5 + 0.5*math.Sin(u*2*math.Pi))
}

// taskDropSlot is where the breathing placeholder sits inside a drop target:
// after the cards already in that stage, or right under the heading when the
// stage is empty, and never past the bottom of the stage.
func taskDropSlot(r ui.Rect, ids []string, cards map[string]ui.Rect, header float32, dropH float32) ui.Rect {
	if dropH <= 0 {
		dropH = 56
	}
	bottom := r.Y + header
	for _, id := range ids {
		if cr, ok := cards[id]; ok && cr.Y+cr.H > bottom {
			bottom = cr.Y + cr.H
		}
	}
	maxY := r.Y + r.H - Space8 - dropH
	if maxY < r.Y+header {
		maxY = r.Y + header
	}
	y := bottom + Space8
	if y > maxY {
		y = maxY
	}
	if y+dropH > r.Y+r.H-Space8 {
		dropH = r.Y + r.H - Space8 - y
	}
	return ui.Rect{X: r.X + Space8, Y: y, W: r.W - 2*Space8, H: dropH}
}

// taskDropPlaceholder paints the slot the dragged card would land in: a
// card-sized dashed hole that breathes while the drag is over the stage.
func (a *App) taskDropPlaceholder(p *ui.Painter, r ui.Rect, ids []string, header float32, ink s.Color) {
	slot := taskDropSlot(r, ids, a.taskCardRect, header, a.taskDragH)
	pulse := a.taskDragPulse(p)
	p.Fill(slot, ink.Alpha(.08+.10*pulse), RadiusCard)
	p.StrokeDashed(ui.Rect{X: slot.X + 1, Y: slot.Y + 1, W: slot.W - 2, H: slot.H - 2}, ink.Alpha(.45+.40*pulse), RadiusCard, 1.5)
}

// paintTaskDropTarget paints one stage while a card is dragged over it: the
// wash, and the breathing card-sized slot. A stage the drag may not reach
// turns red without a slot, so a refused drop is visible before the release.
func (a *App) paintTaskDropTarget(p *ui.Painter, r ui.Rect, st tasks.State, ids []string, header float32) {
	a.noteTaskDropSlot(st, r)
	if _, ok := a.taskDropBackground(st); !ok {
		return
	}
	ink := a.pal.AccentText
	if !taskMoveAllowed(a.taskDragFrom, st) {
		ink = a.pal.Danger
		p.Fill(r, ink.Alpha(.05), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.6), RadiusCard, 1.5)
		return
	}
	p.Fill(r, ink.Alpha(.04), RadiusCard)
	a.taskDropPlaceholder(p, r, ids, header, ink)
}

// paintTaskDropWash is the same wash for a stage that makes room for the
// dragged card itself: the list puts a placeholder element in its column, so
// the painter only tints the group and marks a stage the drag cannot reach.
func (a *App) paintTaskDropWash(p *ui.Painter, r ui.Rect, st tasks.State) {
	a.noteTaskDropSlot(st, r)
	if _, ok := a.taskDropBackground(st); !ok {
		return
	}
	ink := a.pal.AccentText
	if !taskMoveAllowed(a.taskDragFrom, st) {
		ink = a.pal.Danger
		p.Fill(r, ink.Alpha(.05), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.6), RadiusCard, 1.5)
		return
	}
	p.Fill(r, ink.Alpha(.04), RadiusCard)
}

// taskDropPlaceholderEl is the list's in-flow placeholder: a card-sized slot
// that breathes. It is a real child of the group, so the group grows to make
// room instead of the slot being painted across a card that is already there.
func (a *App) taskDropPlaceholderEl() ui.Element {
	h := a.taskDragH
	if h <= 0 {
		h = 44
	}
	el := ui.Box().Style(s.Width(s.Fill), s.Height(h), s.Radius(RadiusCard))
	el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		pulse := a.taskDragPulse(p)
		ink := a.pal.AccentText
		p.Fill(r, ink.Alpha(.08+.10*pulse), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.45+.40*pulse), RadiusCard, 1.5)
	})
	return el
}

// openTaskCard opens a card's detail unless the pointer was just dragging it:
// the click a card gets on release is part of the drag, not a request to open.
func (a *App) openTaskCard(id string) {
	if time.Since(a.taskDragEndAt) < 300*time.Millisecond {
		return
	}
	a.openTaskDetail(id)
}
