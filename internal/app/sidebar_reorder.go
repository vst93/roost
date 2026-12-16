package app

import (
	"context"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

type reorderState struct {
	key    core.SessionKey
	from   int
	to     int
	active bool
	// shifts is the vertical offset each row shows while a drag is over it:
	// rows between the source and the target slide one slot to open a gap,
	// and the dragged row snaps to the target slot's place.
	shifts     []float32
	dragOffset float32
	// pending press before the drag slop is crossed
	pressed     bool
	pressKey    core.SessionKey
	pressIndex  int
	pressY      float32
	pressRowY   float32
	slots       []float32
	rows        []view.Row
	suppressKey core.SessionKey
}

func (a *App) reorderable() bool {
	if a.inventory.Peek() != inventoryHerdr || a.sidebarNav.sort != orderDefault {
		return false
	}
	conn, ok := a.client.Conn(a.selected.Peek().Source)
	if !ok {
		for _, c := range a.inventoryConnections() {
			if _, ok := c.Adapter.(adapter.Reorderer); ok {
				return true
			}
		}
		return false
	}
	_, ok = conn.Adapter.(adapter.Reorderer)
	return ok
}

func (a *App) reorderBump() {
	if a.reorderSig != nil {
		a.reorderSig.Set(a.reorderSig.Peek() + 1)
	}
}

// reorderPointer drives a slot-based drag: the dragged row lifts, snaps to the
// target row's slot, and the rows it crosses slide aside to open that slot.
func (a *App) reorderPointer(s core.Session, rows []view.Row, index int, ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		a.reorder.pressed = true
		a.reorder.pressKey = s.Key()
		a.reorder.pressIndex = index
		a.reorder.pressY = ev.Window.Y
		a.reorder.rows = rows
		a.reorder.suppressKey = core.SessionKey{}
		// Measure the slots from the rows as drawn; off-screen rows fall back
		// to the row pitch from the dragged row's place.
		rowY := float32(0)
		if el, ok := a.sidebarRows[s.Key()]; ok {
			if b := el.Bounds(); b.H > 0 {
				rowY = b.Y
			}
		}
		a.reorder.pressRowY = rowY
		slots := make([]float32, len(rows))
		for i, row := range rows {
			y := rowY + float32(i-index)*RowHeight
			if el, ok := a.sidebarRows[row.Session.Key()]; ok {
				if b := el.Bounds(); b.H > 0 {
					y = b.Y
				}
			}
			slots[i] = y
		}
		a.reorder.slots = slots
	case ui.PointerMove:
		if !a.reorder.pressed || a.reorder.pressKey != s.Key() {
			return
		}
		dy := ev.Window.Y - a.reorder.pressY
		if !a.reorder.active {
			if abs32(dy) < 4 {
				return
			}
			a.reorder.active = true
			a.reorder.key = s.Key()
			a.reorder.from = a.reorder.pressIndex
			a.reorder.to = a.reorder.pressIndex
			a.reorder.shifts = make([]float32, len(rows))
			a.reorder.dragOffset = 0
		}
		// The slot nearest the dragged row's centre becomes the target.
		center := a.reorder.pressRowY + dy + RowHeight/2
		to := a.reorder.from
		best := float32(math.MaxFloat32)
		for i, y := range a.reorder.slots {
			if i >= len(rows) {
				break
			}
			if d := abs32(y + RowHeight/2 - center); d < best {
				best, to = d, i
			}
		}
		if to < 0 {
			to = 0
		}
		if to >= len(rows) {
			to = len(rows) - 1
		}
		if to == a.reorder.to {
			return
		}
		a.reorder.to = to
		for i := range a.reorder.shifts {
			a.reorder.shifts[i] = 0
		}
		from := a.reorder.from
		if to < from {
			for i := to; i < from; i++ {
				if i+1 < len(a.reorder.slots) && i < len(a.reorder.shifts) {
					a.reorder.shifts[i] = a.reorder.slots[i+1] - a.reorder.slots[i]
				} else if i < len(a.reorder.shifts) {
					a.reorder.shifts[i] = RowHeight
				}
			}
		} else if to > from {
			for i := from + 1; i <= to && i < len(a.reorder.shifts); i++ {
				if i-1 >= 0 && i < len(a.reorder.slots) {
					a.reorder.shifts[i] = a.reorder.slots[i-1] - a.reorder.slots[i]
				} else {
					a.reorder.shifts[i] = -RowHeight
				}
			}
		}
		if from < len(a.reorder.slots) && to < len(a.reorder.slots) {
			a.reorder.dragOffset = a.reorder.slots[to] - a.reorder.slots[from]
		} else {
			a.reorder.dragOffset = float32(to-from) * RowHeight
		}
		a.reorderBump()
	case ui.PointerRelease, ui.PointerCancel:
		if !a.reorder.pressed || a.reorder.pressKey != s.Key() {
			return
		}
		active, from, to := a.reorder.active, a.reorder.from, a.reorder.to
		rows := a.reorder.rows
		a.reorder.pressed = false
		a.reorder.active = false
		a.reorder.from, a.reorder.to = 0, 0
		a.reorder.shifts = nil
		a.reorder.dragOffset = 0
		a.reorderBump()
		if !active {
			return
		}
		a.reorder.suppressKey = s.Key()
		if ev.Kind == ui.PointerCancel || to == from {
			return
		}
		before := ""
		if to < from {
			if to < len(rows) {
				before = rows[to].Session.ID
			}
		} else if to+1 < len(rows) {
			before = rows[to+1].Session.ID
		}
		a.commitReorder(s, core.SessionKey{Source: s.Source, ID: before})
	}
}

// reorderPose is the vertical pose a row shows during a drag: the dragged row
// snaps to its target slot, and the rows it crosses slide one slot to open it.
func (a *App) reorderPose(key core.SessionKey, index int) style.Transform {
	if a.reorderSig != nil {
		a.reorderSig.Get()
	}
	if !a.reorder.active {
		return style.Transform{}
	}
	if key == a.reorder.key {
		return style.Transform{Y: a.reorder.dragOffset}
	}
	if index >= 0 && index < len(a.reorder.shifts) {
		return style.Transform{Y: a.reorder.shifts[index]}
	}
	return style.Transform{}
}

func (a *App) reorderLifted(key core.SessionKey) bool {
	if a.reorderSig != nil {
		a.reorderSig.Get()
	}
	return a.reorder.active && a.reorder.key == key
}

// reorderRow wires a row to the slot drag.
func (a *App) reorderRow(row ui.Element, s core.Session, rows []view.Row, index int) {
	if !a.reorderable() {
		return
	}
	row.Style(
		style.Pose(func() style.Transform { return a.reorderPose(s.Key(), index) }),
		style.ZIndex(func() int {
			if a.reorderLifted(s.Key()) {
				return 5
			}
			return 0
		}),
		style.Background(func() style.Color {
			if a.reorderLifted(s.Key()) {
				return a.pal.Elevated
			}
			return style.Transparent
		}),
		style.Shadow(func() style.BoxShadow {
			if a.reorderLifted(s.Key()) {
				return style.BoxShadow{X: 0, Y: 4, Blur: Space12, Spread: 0, Color: a.pal.Shadow.Alpha(.20)}
			}
			return style.BoxShadow{}
		}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick), Ease: ui.EaseOut}, Pose: true, Colors: true}),
	)
	row.OnPointer(func(ev ui.PointerEvent) {
		a.reorderPointer(s, rows, index, ev)
	})
}

func (a *App) commitReorder(s core.Session, target core.SessionKey) {
	conn, ok := a.client.Conn(s.Source)
	if !ok {
		return
	}
	reorderer, ok := conn.Adapter.(adapter.Reorderer)
	if !ok {
		return
	}
	before := target.ID
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := reorderer.Reorder(ctx, s, before)
		a.update(func() {
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			a.refresh()
		})
	}()
}
func rowIndex(rows []view.Row, key core.SessionKey) (int, bool) {
	for i, row := range rows {
		if row.Session.Key() == key {
			return i, true
		}
	}
	return 0, false
}
