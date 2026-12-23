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
	// scope is the group a row drag stays inside, when the list is grouped.
	// The drag then saves only that group's rows, never another group's order.
	scope        workspaceKey
	scopeGrouped bool
}

// groupReorderState is dragging one whole group by its heading. The group
// collapses to its heading while it moves, the groups it crosses slide to open
// a place for it, and the drop saves this grouping view's own group order.
type groupReorderState struct {
	pressed     bool
	active      bool
	key         workspaceKey
	pressY      float32
	from, to    int
	keys        []workspaceKey
	slots       []float32
	heights     []float32
	headerH     []float32
	shifts      []float32
	dragY       float32
	rowGroup    map[core.SessionKey]int
	rowOffset   map[core.SessionKey]float32
	headerGroup map[workspaceKey]int
	suppress    workspaceKey
	suppressSet bool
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

// moveRowBy moves the herdr screen block containing a row one block up or down
// in the local order: the phone's reorder gesture, where a drag would fight the
// scroll. Split panes move as their one screen; another tab is another block.
// In a grouped view it moves the block inside that group only, matching the
// desktop heading and row drags.
func (a *App) moveRowBy(s core.Session, delta int) {
	if a.sidebarNav.grouping != groupNone {
		a.moveGroupedRowBy(s, delta)
		return
	}
	rows, ok := moveBlocksBy(a.herdrOrderedRows(), s.Key(), delta)
	if !ok {
		return
	}
	keys := make([]core.SessionKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, row.Session.Key())
	}
	a.saveHerdrOrder(keys)
}

func (a *App) moveGroupedRowBy(s core.Session, delta int) {
	grouping := a.sidebarNav.grouping
	items := a.sidebarItems()
	var scope workspaceKey
	found := false
	for _, it := range items {
		if it.header && it.fold != nil {
			scope = it.workspace
			continue
		}
		if it.row.Session.Key() == s.Key() {
			found = true
			break
		}
	}
	if !found {
		return
	}
	var rows []view.Row
	for _, it := range items {
		if it.row.Session.ID != "" && it.workspace == scope {
			rows = append(rows, it.row)
		}
	}
	if moved, ok := moveBlocksBy(rows, s.Key(), delta); ok {
		a.saveHerdrGroupRowOrder(grouping, scope, moved)
	}
}

// moveBlocksBy moves the screen block containing key by delta whole blocks
// within rows and returns the flattened order. It reports false when the move
// would leave the list or the key is absent.
func moveBlocksBy(rows []view.Row, key core.SessionKey, delta int) ([]view.Row, bool) {
	if len(rows) < 2 || delta == 0 {
		return nil, false
	}
	var keys []workspaceKey
	blocks := map[workspaceKey][]view.Row{}
	for _, row := range rows {
		k := herdrBlockKey(row.Session)
		if _, ok := blocks[k]; !ok {
			keys = append(keys, k)
		}
		blocks[k] = append(blocks[k], row)
	}
	bi := -1
	for i, k := range keys {
		for _, row := range blocks[k] {
			if row.Session.Key() == key {
				bi = i
				break
			}
		}
		if bi >= 0 {
			break
		}
	}
	to := bi + delta
	if bi < 0 || to < 0 || to >= len(keys) {
		return nil, false
	}
	keys[bi], keys[to] = keys[to], keys[bi]
	flat := make([]view.Row, 0, len(rows))
	for _, k := range keys {
		flat = append(flat, blocks[k]...)
	}
	return flat, true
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

func (a *App) groupReorderBump() {
	if a.groupReorderSig != nil {
		a.groupReorderSig.Set(a.groupReorderSig.Peek() + 1)
	}
}

func (a *App) groupReorderYBump() {
	if a.groupReorderY != nil {
		a.groupReorderY.Set(a.groupReorder.dragY)
	}
}

// groupReorderDraggable reports whether a herdr grouping mode can drag its
// group headings. An ungrouped list has no groups to reorder against each other.
func (a *App) groupReorderDraggable() bool {
	if !a.reorderable() {
		return false
	}
	switch a.sidebarNav.grouping {
	case groupWorkspace, groupPaneType, groupSource:
		return true
	}
	return false
}

// groupDropSuppressed reports whether a heading click is the release of a
// group drag rather than a request to fold the group.
func (a *App) groupDropSuppressed(key workspaceKey) bool {
	g := &a.groupReorder
	if g.suppressSet && g.suppress == key {
		g.suppressSet = false
		return true
	}
	return false
}

// trackGroupHeader keeps the heading element so a group drag can measure where
// its groups are on screen.
func (a *App) trackGroupHeader(key workspaceKey, el ui.Element) {
	if a.sidebarGroupHeaders == nil {
		a.sidebarGroupHeaders = map[workspaceKey]ui.Element{}
	}
	a.sidebarGroupHeaders[key] = el
	ui.OnCleanup(func() {
		if a.sidebarGroupHeaders[key] == el {
			delete(a.sidebarGroupHeaders, key)
		}
	})
}

// measureHerdrGroups reads the groups as the sidebar shows them: display order,
// each group's top and full height, the heading's own height, and where each
// row sits inside its group. Rows or headings the virtual list has not mounted
// fall back to the row pitch so an off-screen group still has a place.
func (a *App) measureHerdrGroups(pressed workspaceKey) bool {
	items := ui.Untrack(a.sidebarFeed.Get)
	if len(items) == 0 {
		items = a.sidebarItems()
	}
	type groupScan struct {
		key  workspaceKey
		rows []core.SessionKey
	}
	var scans []groupScan
	index := -1
	for _, it := range items {
		if it.header && it.fold != nil {
			scans = append(scans, groupScan{key: it.workspace})
			index++
			continue
		}
		if it.row.Session.ID != "" && index >= 0 {
			scans[index].rows = append(scans[index].rows, it.row.Session.Key())
		}
	}
	if len(scans) < 2 {
		return false
	}
	rowHeight := a.sidebarRowHeight()
	fallbackHeaderH := max(SectionHeaderHeight, a.tapMin())
	g := &a.groupReorder
	g.keys = make([]workspaceKey, len(scans))
	g.slots = make([]float32, len(scans))
	g.heights = make([]float32, len(scans))
	g.headerH = make([]float32, len(scans))
	g.rowGroup = map[core.SessionKey]int{}
	g.rowOffset = map[core.SessionKey]float32{}
	g.headerGroup = map[workspaceKey]int{}
	cursor := float32(0)
	for gi, scan := range scans {
		g.keys[gi] = scan.key
		g.headerGroup[scan.key] = gi
		top, hh := float32(0), float32(0)
		measured := false
		if el, ok := a.sidebarGroupHeaders[scan.key]; ok {
			if b := el.Bounds(); b.H > 0 {
				top, hh = b.Y, b.H
				measured = true
			}
		}
		if !measured {
			top = cursor
			hh = fallbackHeaderH
		}
		g.slots[gi] = top
		g.headerH[gi] = hh
		bottom := top + hh
		for ri, rk := range scan.rows {
			g.rowGroup[rk] = gi
			rowTop := bottom
			if el, ok := a.sidebarRows[rk]; ok {
				if b := el.Bounds(); b.H > 0 {
					rowTop = b.Y
				}
			}
			if rowTop == bottom {
				rowTop = top + hh + float32(ri)*rowHeight
			}
			g.rowOffset[rk] = rowTop - top
			bottom = max(bottom, rowTop+rowHeight)
		}
		g.heights[gi] = max(bottom-top, hh)
		cursor = top + g.heights[gi] + Space12
	}
	from, ok := g.headerGroup[pressed]
	if !ok {
		return false
	}
	g.from = from
	return true
}

// groupShiftTarget is where a group sits relative to its laid-out place while
// a group drag is active. The groups under the dragged one close the space its
// rows gave up, and groups the dragged heading crosses slide to open its slot.
func (a *App) groupShiftFor(gi int) float32 {
	g := &a.groupReorder
	if !g.active || gi < 0 || gi >= len(g.keys) || gi == g.from {
		return 0
	}
	base := float32(0)
	if gi > g.from && g.from >= 0 && g.from < len(g.heights) && g.from < len(g.headerH) {
		base = -(g.heights[g.from] - g.headerH[g.from])
	}
	if gi < len(g.shifts) {
		base += g.shifts[gi]
	}
	return base
}

func (a *App) groupShiftTarget(key workspaceKey) float32 {
	gi, ok := a.groupReorder.headerGroup[key]
	if !ok {
		return 0
	}
	return a.groupShiftFor(gi)
}

func (a *App) rowGroupShiftTarget(key core.SessionKey) float32 {
	gi, ok := a.groupReorder.rowGroup[key]
	if !ok {
		return 0
	}
	return a.groupShiftFor(gi)
}

func (a *App) rowCollapseTarget(key core.SessionKey) float32 {
	g := &a.groupReorder
	gi, ok := g.rowGroup[key]
	if !ok || !g.active || gi != g.from {
		return 0
	}
	return 1
}

func (a *App) groupLifted(key workspaceKey) bool {
	g := &a.groupReorder
	if !g.active {
		return false
	}
	gi, ok := g.headerGroup[key]
	return ok && gi == g.from
}

// groupReorderHeader wires one herdr group heading to drag its whole group.
// The heading is the handle: pressing it and moving past the slop collapses the
// group's rows into it, and the heading follows the pointer as the one block.
func (a *App) groupReorderHeader(row ui.Element, key workspaceKey) {
	if !a.groupReorderDraggable() {
		return
	}
	a.trackGroupHeader(key, row)
	spring := ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond, Bounce: 0.06}}
	shift := ui.NewAnimated(0, spring)
	ui.Watch(func() float32 {
		if a.groupReorderSig != nil {
			a.groupReorderSig.Get()
		}
		return a.groupShiftTarget(key)
	}, func(v, _ float32) {
		shift.Animate(v, spring)
	})
	row.Style(
		style.Cursor(func() style.CursorShape {
			if a.groupReorderLifted(key) {
				return style.CursorGrabbing
			}
			return style.CursorGrab
		}),
		ui.LivePose(func() style.Transform {
			if a.groupReorderSig != nil {
				a.groupReorderSig.Get()
			}
			t := style.Transform{}
			if a.groupReorder.active && a.groupReorder.key == key {
				y := a.groupReorder.dragY
				if a.groupReorderY != nil {
					y = a.groupReorderY.Get()
				}
				t.Y = y
				t.Scale = 1.015
				return t
			}
			if _, ok := a.groupReorder.headerGroup[key]; ok {
				t.Y = shift.Get()
			}
			return t
		}),
		style.Dynamic(func() style.Attr {
			if a.groupReorderLifted(key) {
				return style.Background(a.pal.Elevated)
			}
			return style.Of()
		}),
		style.ZIndex(func() int {
			if a.groupReorderLifted(key) {
				return 10
			}
			return 0
		}),
		style.Shadow(func() style.BoxShadow {
			if a.groupReorderLifted(key) {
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
		a.groupReorderPointer(key, ev)
	})
}

func (a *App) groupReorderLifted(key workspaceKey) bool {
	if a.groupReorderSig != nil {
		a.groupReorderSig.Get()
	}
	return a.groupLifted(key)
}

// groupReorderPointer drives dragging a group heading and commits its place
// among the groups of the current grouping view.
func (a *App) groupReorderPointer(key workspaceKey, ev ui.PointerEvent) {
	g := &a.groupReorder
	switch ev.Kind {
	case ui.PointerPress:
		if !a.measureHerdrGroups(key) {
			return
		}
		if g.from < 0 || g.from >= len(g.keys) {
			return
		}
		g.pressed = true
		g.active = false
		g.key = key
		g.pressY = ev.Window.Y
		g.to = g.from
		g.shifts = nil
		g.dragY = 0
		g.suppressSet = false
	case ui.PointerMove:
		if !g.pressed || g.key != key || g.from < 0 || g.from >= len(g.keys) {
			return
		}
		dy := ev.Window.Y - g.pressY
		if !g.active {
			if abs32(dy) < 4 {
				return
			}
			g.active = true
			g.to = g.from
			g.shifts = make([]float32, len(g.keys))
			g.dragY = 0
			a.groupReorderYBump()
			a.groupReorderBump()
		}
		n := len(g.keys)
		collapseH := max(float32(0), g.heights[g.from]-g.headerH[g.from])
		effSlot := func(i int) float32 {
			slice := g.slots[i]
			if i > g.from {
				slice -= collapseH
			}
			return slice
		}
		y := dy
		lo := effSlot(0) - effSlot(g.from)
		hi := effSlot(n-1) + g.heights[n-1] - (effSlot(g.from) + g.headerH[g.from])
		if lo > hi {
			lo, hi = hi, lo
		}
		y = max(lo, min(y, hi))
		g.dragY = y
		a.groupReorderYBump()
		draggedTop := effSlot(g.from) + y
		to := g.from
		if y > 0 {
			travel := float32(0)
			for i := g.from + 1; i < n; i++ {
				travel += g.heights[i]
				if draggedTop >= effSlot(g.from)+travel {
					to = i
				} else {
					break
				}
			}
		} else if y < 0 {
			travel := float32(0)
			for i := g.from - 1; i >= 0; i-- {
				travel += g.heights[i]
				if draggedTop <= effSlot(g.from)-travel {
					to = i
				} else {
					break
				}
			}
		}
		if to < 0 {
			to = 0
		}
		if to >= n {
			to = n - 1
		}
		if to == g.to {
			return
		}
		g.to = to
		for i := range g.shifts {
			g.shifts[i] = 0
		}
		fromH := g.headerH[g.from]
		if to < g.from {
			for i := to; i < g.from; i++ {
				if i < len(g.shifts) {
					g.shifts[i] = fromH
				}
			}
		} else if to > g.from {
			for i := g.from + 1; i <= to && i < len(g.shifts); i++ {
				g.shifts[i] = -fromH
			}
		}
		a.groupReorderBump()
	case ui.PointerRelease, ui.PointerCancel:
		if !g.pressed || g.key != key {
			return
		}
		active, from, to := g.active, g.from, g.to
		keys := g.keys
		g.pressed = false
		g.active = false
		g.from, g.to = 0, 0
		g.shifts = nil
		g.dragY = 0
		a.groupReorderYBump()
		a.groupReorderBump()
		if !active {
			return
		}
		g.suppress, g.suppressSet = key, true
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
		order := moveKey(keys, keys[from], before)
		a.saveHerdrGroupOrder(a.sidebarNav.grouping, order)
	}
}

// reorderBlockSiblings collects the rows a drag may move among and groups them
// into screen blocks: split panes share a tab and move together as one unit,
// while tabs in one workspace are separate blocks with their own places.
// Grouped, the drag stays inside the group the row is shown under and moves
// whole screen blocks within it.
func (a *App) reorderBlockSiblings(items []sidebarItem, key core.SessionKey) ([]view.Row, [][]view.Row, []workspaceKey, int, workspaceKey, bool) {
	grouping := a.sidebarNav.grouping
	grouped := grouping != groupNone
	var group workspaceKey
	found := false
	for _, it := range items {
		if it.header && !it.roomHeader {
			group = it.workspace
			continue
		}
		if it.row.Session.Key() == key {
			found = true
			break
		}
	}
	if !found {
		return nil, nil, nil, -1, workspaceKey{}, grouped
	}
	var rows []view.Row
	for _, it := range items {
		if it.row.Session.ID == "" {
			continue
		}
		if grouped && it.workspace != group {
			continue
		}
		rows = append(rows, it.row)
	}
	var blocks [][]view.Row
	var keys []workspaceKey
	indexByKey := map[workspaceKey]int{}
	for _, row := range rows {
		k := herdrBlockKey(row.Session)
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
				return rows, blocks, keys, bi, group, grouped
			}
		}
	}
	return nil, nil, nil, -1, workspaceKey{}, grouped
}

// reorderPointer drives a block-based drag: every row of the pressed screen
// follows the pointer, the screen blocks it crosses slide aside to open its
// slot, and the drop records the new block order.
func (a *App) reorderPointer(s core.Session, ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		// The siblings are read at press time, not when the row was made: a
		// list reuses a row whose item did not change, and a row dragged once
		// keeps an old place in a closure until the next rebuild.
		rows, blocks, keys, blockIndex, scope, grouped := a.reorderBlockSiblings(ui.Untrack(a.sidebarFeed.Get), s.Key())
		if blockIndex < 0 || len(blocks) < 2 {
			return
		}
		a.reorder.pressed = true
		a.reorder.scope = scope
		a.reorder.scopeGrouped = grouped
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
		// The lifted screen block follows the pointer, clamped inside the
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
		if a.reorder.scopeGrouped {
			a.commitGroupRowMove(a.sidebarNav.grouping, a.reorder.scope, keys[from], before)
		} else {
			a.commitBlockMove(keys[from], before)
		}
	}
}

// reorderLifted reports whether a row belongs to the screen block being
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
	groupShift := ui.NewAnimated(0, spring)
	ui.Watch(func() float32 {
		if a.groupReorderSig != nil {
			a.groupReorderSig.Get()
		}
		return a.rowGroupShiftTarget(key)
	}, func(v, _ float32) {
		groupShift.Animate(v, spring)
	})
	collapse := ui.NewAnimated(0, spring)
	ui.Watch(func() float32 {
		if a.groupReorderSig != nil {
			a.groupReorderSig.Get()
		}
		return a.rowCollapseTarget(key)
	}, func(v, _ float32) {
		collapse.Animate(v, spring)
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
		ui.LiveOpacity(func() float32 {
			if a.groupReorderSig != nil {
				a.groupReorderSig.Get()
			}
			return 1 - collapse.Get()
		}),
		ui.LivePose(func() style.Transform {
			if a.reorderSig != nil {
				a.reorderSig.Get()
			}
			if a.groupReorderSig != nil {
				a.groupReorderSig.Get()
			}
			t := style.Transform{}
			if a.reorder.active {
				if a.reorderLifted(key) {
					y := a.reorder.dragY
					if a.reorderDrag != nil {
						y = a.reorderDrag.Get()
					}
					t.Y = y
					t.Scale = 1.015
				} else {
					t.Y = shiftY.Get()
				}
			}
			if _, ok := a.groupReorder.rowGroup[key]; ok {
				offset := a.groupReorder.rowOffset[key]
				t.Y += groupShift.Get() - collapse.Get()*offset
			}
			return t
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

// commitBlockMove records a drop: the whole screen block moves, before another
// screen block or to the end, and every split pane stays inside its block.
func (a *App) commitBlockMove(moved workspaceKey, before *workspaceKey) {
	rows := a.herdrOrderedRows()
	if len(rows) == 0 {
		return
	}
	var keys []workspaceKey
	blocks := map[workspaceKey][]view.Row{}
	for _, row := range rows {
		k := herdrBlockKey(row.Session)
		if _, ok := blocks[k]; !ok {
			keys = append(keys, k)
		}
		blocks[k] = append(blocks[k], row)
	}
	order := moveKey(keys, moved, before)
	if len(order) != len(keys) {
		return
	}
	flat := make([]core.SessionKey, 0, len(rows))
	for _, k := range order {
		for _, row := range blocks[k] {
			flat = append(flat, row.Session.Key())
		}
	}
	a.saveHerdrOrder(flat)
}

// moveKey puts moved at before (or the end when before is nil) in a key order.
// It returns keys unchanged when moved is not in them.
func moveKey[T comparable](keys []T, moved T, before *T) []T {
	from := -1
	for i, k := range keys {
		if k == moved {
			from = i
			break
		}
	}
	if from < 0 {
		return keys
	}
	remaining := make([]T, 0, len(keys)-1)
	remaining = append(remaining, keys[:from]...)
	remaining = append(remaining, keys[from+1:]...)
	at := len(remaining)
	if before != nil {
		for i, k := range remaining {
			if k == *before {
				at = i
				break
			}
		}
	}
	out := make([]T, 0, len(keys))
	out = append(out, remaining[:at]...)
	out = append(out, moved)
	out = append(out, remaining[at:]...)
	return out
}

// commitGroupRowMove records a row-block move inside one group only: the
// group's own row order changes, and no other group or the flat list order is
// rewritten.
func (a *App) commitGroupRowMove(grouping int, scope, moved workspaceKey, before *workspaceKey) {
	var rows []view.Row
	for _, it := range a.sidebarItems() {
		if it.row.Session.ID == "" || it.workspace != scope {
			continue
		}
		rows = append(rows, it.row)
	}
	if len(rows) == 0 {
		return
	}
	var keys []workspaceKey
	blocks := map[workspaceKey][]view.Row{}
	for _, row := range rows {
		k := herdrBlockKey(row.Session)
		if _, ok := blocks[k]; !ok {
			keys = append(keys, k)
		}
		blocks[k] = append(blocks[k], row)
	}
	order := moveKey(keys, moved, before)
	if len(order) != len(keys) {
		return
	}
	flat := make([]view.Row, 0, len(rows))
	for _, k := range order {
		flat = append(flat, blocks[k]...)
	}
	a.saveHerdrGroupRowOrder(grouping, scope, flat)
}

func rowIndex(rows []view.Row, key core.SessionKey) (int, bool) {
	for i, row := range rows {
		if row.Session.Key() == key {
			return i, true
		}
	}
	return 0, false
}
