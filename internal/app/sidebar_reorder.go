package app

import (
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
	// shifts is the vertical offset each block shows while a drag is over it:
	// blocks between the source and the target slide to open a gap.
	shifts []float32
	// dragY is how far the lifted block follows the pointer from its own slot.
	dragY float32
	// pending press before the drag slop is crossed
	pressed     bool
	pressKey    core.SessionKey
	pressIndex  int
	pressBlock  int
	pressY      float32
	pressRowY   float32
	slots       []float32
	rows        []view.Row
	blocks      [][]view.Row
	blockKeys   []workspaceKey
	heights     []float32
	rowBlock    map[core.SessionKey]int
	rowShifts   map[core.SessionKey]float32
	suppressKey core.SessionKey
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

// reorderBlockSiblings collects the rows a drag may move among and groups them
// into workspace blocks: panes in one workspace have no order of their own, so
// they move together as one unit. Grouped by pane type, the drag stays inside
// that kind's section and moves whole workspace blocks within it.
func (a *App) reorderBlockSiblings(items []sidebarItem, key core.SessionKey) ([]view.Row, [][]view.Row, []workspaceKey, int) {
	grouping := a.sidebarNav.grouping
	var group workspaceKey
	for _, it := range items {
		if it.row.Session.Key() == key {
			group = it.workspace
			break
		}
	}
	var rows []view.Row
	for _, it := range items {
		if it.row.Session.ID == "" {
			continue
		}
		if grouping == groupPaneType && it.workspace != group {
			continue
		}
		rows = append(rows, it.row)
	}
	var blocks [][]view.Row
	var keys []workspaceKey
	indexByKey := map[workspaceKey]int{}
	for _, row := range rows {
		k := herdrSpaceKey(row.Session)
		bi, ok := indexByKey[k]
		if !ok {
			bi = len(blocks)
			indexByKey[k] = bi
			blocks = append(blocks, nil)
			keys = append(keys, k)
		}
		blocks[bi] = append(blocks[bi], row)
	}
	for bi, block := range blocks {
		for _, row := range block {
			if row.Session.Key() == key {
				return rows, blocks, keys, bi
			}
		}
	}
	return nil, nil, nil, -1
}

// reorderPointer drives a block-based drag: every row of the pressed workspace
// follows the pointer, the workspace blocks it crosses slide aside to open its
// slot, and the drop records the new workspace order.
func (a *App) reorderPointer(s core.Session, ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		// The siblings are read at press time, not when the row was made: a
		// list reuses a row whose item did not change, and a row dragged once
		// keeps an old place in a closure until the next rebuild.
		rows, blocks, keys, blockIndex := a.reorderBlockSiblings(ui.Untrack(a.sidebarFeed.Get), s.Key())
		if blockIndex < 0 || len(blocks) < 2 {
			return
		}
		a.reorder.pressed = true
		a.reorder.pressKey = s.Key()
		a.reorder.pressBlock = blockIndex
		a.reorder.pressY = ev.Window.Y
		a.reorder.rows = rows
		a.reorder.blocks = blocks
		a.reorder.blockKeys = keys
		a.reorder.suppressKey = core.SessionKey{}
		// Measure each workspace block from its rows as drawn; off-screen rows
		// fall back to the row pitch from the pressed row's place.
		rowY := float32(0)
		if el, ok := a.sidebarRows[s.Key()]; ok {
			if b := el.Bounds(); b.H > 0 {
				rowY = b.Y
			}
		}
		a.reorder.pressRowY = rowY
		slots := make([]float32, len(blocks))
		heights := make([]float32, len(blocks))
		for bi, block := range blocks {
			top, bottom, found := float32(0), float32(0), false
			for ri, row := range block {
				y, h := rowY+float32(bi-blockIndex)*a.sidebarRowHeight()*float32(max(len(block), 1))+float32(ri)*a.sidebarRowHeight(), a.sidebarRowHeight()
				if el, ok := a.sidebarRows[row.Session.Key()]; ok {
					if b := el.Bounds(); b.H > 0 {
						y, h = b.Y, b.H
					}
				}
				if !found || y < top {
					top = y
				}
				if !found || y+h > bottom {
					bottom = y + h
				}
				found = true
			}
			if !found {
				top = rowY
				bottom = top + a.sidebarRowHeight()
			}
			slots[bi] = top
			heights[bi] = max(bottom-top, a.sidebarRowHeight())
		}
		a.reorder.slots = slots
		a.reorder.heights = heights
		rowBlock := map[core.SessionKey]int{}
		for bi, block := range blocks {
			for _, row := range block {
				rowBlock[row.Session.Key()] = bi
			}
		}
		a.reorder.rowBlock = rowBlock
	case ui.PointerMove:
		if !a.reorder.pressed || a.reorder.pressKey != s.Key() {
			return
		}
		blocks := a.reorder.blocks
		dy := ev.Window.Y - a.reorder.pressY
		if !a.reorder.active {
			if abs32(dy) < 4 {
				return
			}
			a.reorder.active = true
			a.reorder.key = s.Key()
			a.reorder.from = a.reorder.pressBlock
			a.reorder.to = a.reorder.pressBlock
			a.reorder.shifts = make([]float32, len(blocks))
			a.reorder.rowShifts = map[core.SessionKey]float32{}
			a.reorder.dragY = 0
			a.reorderBump()
		}
		// The lifted workspace block follows the pointer, clamped inside the
		// run of sibling blocks so it cannot be dragged out of its section.
		y := dy
		if n := len(a.reorder.slots); n > 0 && a.reorder.from >= 0 && a.reorder.from < n {
			fromH := a.reorder.heights[a.reorder.from]
			lo := a.reorder.slots[0] - a.reorder.slots[a.reorder.from]
			hi := a.reorder.slots[n-1] + a.reorder.heights[n-1] - (a.reorder.slots[a.reorder.from] + fromH)
			if lo > hi {
				lo, hi = hi, lo
			}
			y = max(lo, min(y, hi))
		}
		a.reorder.dragY = y
		a.reorderDragBump()
		// The target is where the lifted block sits after crossing the blocks
		// between: its top must pass the accumulated height of those blocks,
		// so a drag inside a workspace's own rows never moves the block.
		draggedTop := a.reorder.slots[a.reorder.from] + y
		to := a.reorder.from
		if y > 0 {
			travel := float32(0)
			for i := a.reorder.from + 1; i < len(a.reorder.heights) && i < len(blocks); i++ {
				travel += a.reorder.heights[i]
				if draggedTop >= a.reorder.slots[a.reorder.from]+travel {
					to = i
				} else {
					break
				}
			}
		} else if y < 0 {
			travel := float32(0)
			for i := a.reorder.from - 1; i >= 0; i-- {
				travel += a.reorder.heights[i]
				if draggedTop <= a.reorder.slots[a.reorder.from]-travel {
					to = i
				} else {
					break
				}
			}
		}
		if to < 0 {
			to = 0
		}
		if to >= len(blocks) {
			to = len(blocks) - 1
		}
		if to == a.reorder.to {
			return
		}
		a.reorder.to = to
		for i := range a.reorder.shifts {
			a.reorder.shifts[i] = 0
		}
		from := a.reorder.from
		fromH := a.reorder.heights[from]
		if to < from {
			for i := to; i < from; i++ {
				if i < len(a.reorder.shifts) {
					a.reorder.shifts[i] = fromH
				}
			}
		} else if to > from {
			for i := from + 1; i <= to && i < len(a.reorder.shifts); i++ {
				a.reorder.shifts[i] = -fromH
			}
		}
		rowShifts := map[core.SessionKey]float32{}
		for bi, block := range blocks {
			if bi == from || bi >= len(a.reorder.shifts) {
				continue
			}
			shift := a.reorder.shifts[bi]
			if shift == 0 {
				continue
			}
			for _, row := range block {
				rowShifts[row.Session.Key()] = shift
			}
		}
		a.reorder.rowShifts = rowShifts
		a.reorderBump()
	case ui.PointerRelease, ui.PointerCancel:
		if !a.reorder.pressed || a.reorder.pressKey != s.Key() {
			return
		}
		active, from, to := a.reorder.active, a.reorder.from, a.reorder.to
		keys := a.reorder.blockKeys
		a.reorder.pressed = false
		a.reorder.active = false
		a.reorder.from, a.reorder.to = 0, 0
		a.reorder.shifts = nil
		a.reorder.dragY = 0
		a.reorder.rowShifts = nil
		a.reorder.rowBlock = nil
		a.reorder.blocks = nil
		a.reorder.blockKeys = nil
		a.reorderBump()
		a.reorderDragBump()
		if !active {
			return
		}
		a.reorder.suppressKey = s.Key()
		if ev.Kind == ui.PointerCancel || to == from || from < 0 || from >= len(keys) || to < 0 || to >= len(keys) {
			return
		}
		var before *workspaceKey
		if to < from {
			k := keys[to]
			before = &k
		} else if to+1 < len(keys) {
			k := keys[to+1]
			before = &k
		}
		a.commitWorkspaceMove(keys[from], before)
	}
}

// reorderLifted reports whether a row belongs to the workspace block being
// dragged.
func (a *App) reorderLifted(key core.SessionKey) bool {
	if a.reorderSig != nil {
		a.reorderSig.Get()
	}
	if !a.reorder.active {
		return false
	}
	if block, ok := a.reorder.rowBlock[key]; ok {
		return block == a.reorder.from
	}
	return false
}

// reorderRow wires a row to the block drag.
func (a *App) reorderRow(row ui.Element, s core.Session) {
	if !a.reorderable() {
		return
	}
	key := s.Key()
	spring := ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond, Bounce: 0.06}}
	// Blocks the lifted block crosses slide to their new slots with a spring;
	// a drop jumps them to their resting place so the reordered list does not
	// double-count the movement.
	shiftY := ui.NewAnimated(0, spring)
	ui.Watch(func() float32 {
		if a.reorderSig != nil {
			a.reorderSig.Get()
		}
		if !a.reorder.active || a.reorderLifted(key) {
			return 0
		}
		return a.reorder.rowShifts[key]
	}, func(v, _ float32) {
		if a.reorder.active && !a.reorderLifted(key) {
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
			if a.reorderLifted(key) {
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
			if a.reorderLifted(key) {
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

// commitWorkspaceMove records a drop: the whole workspace block moves, before
// another workspace block or to the end, and every pane stays inside its block.
func (a *App) commitWorkspaceMove(moved workspaceKey, before *workspaceKey) {
	rows := a.herdrOrderedRows()
	if len(rows) == 0 {
		return
	}
	var keys []workspaceKey
	blocks := map[workspaceKey][]view.Row{}
	for _, row := range rows {
		k := herdrSpaceKey(row.Session)
		if _, ok := blocks[k]; !ok {
			keys = append(keys, k)
		}
		blocks[k] = append(blocks[k], row)
	}
	from := -1
	for i, k := range keys {
		if k == moved {
			from = i
			break
		}
	}
	if from < 0 {
		return
	}
	remaining := make([]workspaceKey, 0, len(keys)-1)
	for i, k := range keys {
		if i != from {
			remaining = append(remaining, k)
		}
	}
	at := len(remaining)
	if before != nil {
		for i, k := range remaining {
			if k == *before {
				at = i
				break
			}
		}
	}
	order := make([]workspaceKey, 0, len(keys))
	order = append(order, remaining[:at]...)
	order = append(order, moved)
	order = append(order, remaining[at:]...)
	flat := make([]core.SessionKey, 0, len(rows))
	for _, k := range order {
		for _, row := range blocks[k] {
			flat = append(flat, row.Session.Key())
		}
	}
	a.saveHerdrOrder(flat)
}

func rowIndex(rows []view.Row, key core.SessionKey) (int, bool) {
	for i, row := range rows {
		if row.Session.Key() == key {
			return i, true
		}
	}
	return 0, false
}
