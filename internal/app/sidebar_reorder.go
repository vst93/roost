package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

type reorderState struct {
	key    core.SessionKey
	from   int
	to     int
	active bool
	// shifts is the vertical offset each row shows while a drag is over it:
	// rows between the source and the target slide one slot to open a gap.
	shifts []float32
	// dragY is how far the lifted row follows the pointer from its own slot.
	dragY float32
	// pending press before the drag slop is crossed
	pressed         bool
	pressKey        core.SessionKey
	pressIndex      int
	pressY          float32
	pressRowY       float32
	slots           []float32
	rows            []view.Row
	withinWorkspace bool
	suppressKey     core.SessionKey
}

// reorderable reports whether the list can be dragged. The order is Roost's own
// (see herdr_order.go), so a runtime that cannot reorder still gets a movable
// list: the drop is recorded locally rather than asked of herdr.
func (a *App) reorderable() bool {
	if a.phone() {
		// A finger drag on a row fights the list's vertical scroll and the
		// edge swipe back; a phone reorders from the row's long-press menu
		// instead (Move up / Move down).
		return false
	}
	return a.inventory.Peek() == inventoryHerdr && a.sidebarNav.sort == orderDefault
}

// moveRowBy moves one herdr row one slot up or down in the local order: the
// phone's reorder gesture, where a drag would fight the scroll.
func (a *App) moveRowBy(s core.Session, delta int) {
	rows := a.herdrOrderedRows()
	index := -1
	for i, row := range rows {
		if row.Session.Key() == s.Key() {
			index = i
			break
		}
	}
	if index < 0 {
		return
	}
	to := index + delta
	if to < 0 || to >= len(rows) {
		return
	}
	keys := make([]core.SessionKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, row.Session.Key())
	}
	keys[index], keys[to] = keys[to], keys[index]
	a.saveHerdrOrder(keys)
}

// reorderSiblingsPhone reports whether the phone's move commands can act on a
// session: herdr's default order, which is the only list whose order is local.
func (a *App) canMoveRow(s core.Session) bool {
	return a.inventory.Peek() == inventoryHerdr && a.sidebarNav.sort == orderDefault
}

func (a *App) reorderBump() {
	if a.reorderSig != nil {
		a.reorderSig.Set(a.reorderSig.Peek() + 1)
	}
}

func (a *App) reorderDragBump() {
	if a.reorderDrag != nil {
		a.reorderDrag.Set(a.reorder.dragY)
	}
}

// reorderSiblings is the run of rows a drag may move among: every session row
// when ungrouped, and only the rows of the same group when grouped. The move
// stays inside its group, so a terminal cannot be dropped among agents.
func (a *App) reorderSiblings(items []sidebarItem, key core.SessionKey) ([]view.Row, int, bool) {
	grouping := a.sidebarNav.grouping
	var group workspaceKey
	found := false
	for _, it := range items {
		if it.row.Session.Key() == key {
			group, found = it.workspace, true
			break
		}
	}
	if !found {
		return nil, -1, false
	}
	var rows []view.Row
	index := -1
	for _, it := range items {
		if it.row.Session.ID == "" {
			continue
		}
		if grouping != groupNone && it.workspace != group {
			continue
		}
		if it.row.Session.Key() == key {
			index = len(rows)
		}
		rows = append(rows, it.row)
	}
	if index < 0 {
		return nil, -1, false
	}
	return rows, index, grouping == groupWorkspace
}

// reorderPointer drives a slot-based drag: the lifted row follows the pointer
// inside the bounds of its group, the slot nearest its centre becomes the
// target, and the rows it crosses slide aside to open that slot.
func (a *App) reorderPointer(s core.Session, ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		// The siblings are read at press time, not when the row was made: a
		// list reuses a row whose item did not change, and a row dragged once
		// keeps an old place in a closure until the next rebuild.
		rows, index, withinWorkspace := a.reorderSiblings(ui.Untrack(a.sidebarFeed.Get), s.Key())
		if index < 0 || len(rows) < 2 {
			return
		}
		a.reorder.pressed = true
		a.reorder.pressKey = s.Key()
		a.reorder.pressIndex = index
		a.reorder.pressY = ev.Window.Y
		a.reorder.rows = rows
		a.reorder.withinWorkspace = withinWorkspace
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
			y := rowY + float32(i-index)*a.sidebarRowHeight()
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
		rows := a.reorder.rows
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
			a.reorder.dragY = 0
			a.reorderBump()
		}
		// The lifted row follows the pointer, clamped to the group's slots so
		// it cannot be dragged out of its group.
		y := dy
		if n := len(a.reorder.slots); n > 0 {
			lo := a.reorder.slots[0] - a.reorder.pressRowY
			hi := a.reorder.slots[n-1] - a.reorder.pressRowY
			if lo > hi {
				lo, hi = hi, lo
			}
			y = max(lo, min(y, hi))
		}
		a.reorder.dragY = y
		a.reorderDragBump()
		// The slot nearest the lifted row's centre becomes the target.
		center := a.reorder.pressRowY + y + a.sidebarRowHeight()/2
		to := a.reorder.from
		best := float32(math.MaxFloat32)
		for i, slotY := range a.reorder.slots {
			if i >= len(rows) {
				break
			}
			if d := abs32(slotY + a.sidebarRowHeight()/2 - center); d < best {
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
					a.reorder.shifts[i] = a.sidebarRowHeight()
				}
			}
		} else if to > from {
			for i := from + 1; i <= to && i < len(a.reorder.shifts); i++ {
				if i-1 >= 0 && i < len(a.reorder.slots) {
					a.reorder.shifts[i] = a.reorder.slots[i-1] - a.reorder.slots[i]
				} else {
					a.reorder.shifts[i] = -a.sidebarRowHeight()
				}
			}
		}
		a.reorderBump()
	case ui.PointerRelease, ui.PointerCancel:
		if !a.reorder.pressed || a.reorder.pressKey != s.Key() {
			return
		}
		active, from, to := a.reorder.active, a.reorder.from, a.reorder.to
		rows := a.reorder.rows
		within := a.reorder.withinWorkspace
		a.reorder.pressed = false
		a.reorder.active = false
		a.reorder.from, a.reorder.to = 0, 0
		a.reorder.shifts = nil
		a.reorder.dragY = 0
		a.reorderBump()
		a.reorderDragBump()
		if !active {
			return
		}
		a.reorder.suppressKey = s.Key()
		if ev.Kind == ui.PointerCancel || to == from {
			return
		}
		var before core.SessionKey
		if to < from {
			if to < len(rows) {
				before = rows[to].Session.Key()
			}
		} else if to > from {
			if to+1 < len(rows) {
				before = rows[to+1].Session.Key()
			}
		}
		_ = within
		a.commitReorder(s, before)
	}
}

func (a *App) reorderLifted(key core.SessionKey) bool {
	if a.reorderSig != nil {
		a.reorderSig.Get()
	}
	return a.reorder.active && a.reorder.key == key
}

// reorderRow wires a row to the slot drag.
func (a *App) reorderRow(row ui.Element, s core.Session) {
	if !a.reorderable() {
		return
	}
	key := s.Key()
	spring := ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond, Bounce: 0.06}}
	// Rows the lifted row crosses slide to their new slots with a spring; a
	// drop jumps them to their resting place so the reordered list does not
	// double-count the movement.
	shiftY := ui.NewAnimated(0, spring)
	ui.Watch(func() float32 {
		if a.reorderSig != nil {
			a.reorderSig.Get()
		}
		if !a.reorder.active || a.reorder.key == key {
			return 0
		}
		for i, row := range a.reorder.rows {
			if row.Session.Key() == key && i < len(a.reorder.shifts) {
				return a.reorder.shifts[i]
			}
		}
		return 0
	}, func(v, _ float32) {
		if a.reorder.active && a.reorder.key != key {
			shiftY.Animate(v, spring)
		} else {
			shiftY.Jump(0)
		}
	})
	row.Style(
		style.Cursor(func() style.CursorShape {
			if a.reorderSig != nil {
				a.reorderSig.Get()
			}
			if a.reorder.active && a.reorder.key == key {
				return style.CursorGrabbing
			}
			return style.CursorGrab
		}),
		ui.LivePose(func() style.Transform {
			if a.reorderSig != nil {
				a.reorderSig.Get()
			}
			if !a.reorder.active {
				return style.Transform{}
			}
			if a.reorder.key == key {
				y := a.reorder.dragY
				if a.reorderDrag != nil {
					y = a.reorderDrag.Get()
				}
				return style.Transform{Y: y, Scale: 1.015}
			}
			return style.Transform{Y: shiftY.Get()}
		}),
		style.ZIndex(func() int {
			if a.reorderLifted(key) {
				return 10
			}
			return 0
		}),
		style.Background(func() style.Color {
			if a.reorderLifted(key) {
				return a.pal.Elevated
			}
			return style.Transparent
		}),
		style.Shadow(func() style.BoxShadow {
			if a.reorderLifted(key) {
				return style.BoxShadow{X: 0, Y: 6, Blur: Space16, Spread: 0, Color: a.pal.Shadow.Alpha(.24)}
			}
			return style.BoxShadow{}
		}),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: motion(MotionQuick), Ease: ui.EaseOut},
			Colors:    true, Shadow: true,
		}),
	)
	row.OnPointer(func(ev ui.PointerEvent) {
		a.reorderPointer(s, ev)
	})
}

func (a *App) commitReorder(s core.Session, beforeKey core.SessionKey) {
	rows := a.herdrOrderedRows()
	keys := make([]core.SessionKey, 0, len(rows)+1)
	from := s.Key()
	for _, row := range rows {
		if row.Session.Key() != from {
			keys = append(keys, row.Session.Key())
		}
	}
	at := len(keys)
	if beforeKey.ID != "" {
		for i, key := range keys {
			if key == beforeKey {
				at = i
				break
			}
		}
	}
	inserted := make([]core.SessionKey, 0, len(keys)+1)
	inserted = append(inserted, keys[:at]...)
	inserted = append(inserted, from)
	inserted = append(inserted, keys[at:]...)
	a.saveHerdrOrder(inserted)
}

func rowIndex(rows []view.Row, key core.SessionKey) (int, bool) {
	for i, row := range rows {
		if row.Session.Key() == key {
			return i, true
		}
	}
	return 0, false
}
