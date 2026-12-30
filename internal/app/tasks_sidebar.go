package app

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

// taskSideDragState is the space or bot row being dragged in the tasks
// sidebar: which row, where the press started, the measured sibling slots and
// the slot the lifted row would land in.
type taskSideDragState struct {
	kind      string
	id        string
	pressed   bool
	active    bool
	startX    float32
	startY    float32
	from      int
	to        int
	ids       []string
	slots     []float32
	heights   []float32
	shifts    []float32
	rowShifts map[string]float32
	dragY     float32
}

// taskSidebarSpaces returns the spaces in the order the sidebar shows them:
// the saved drag order first, with any spaces it does not name after them in
// server order. Archived spaces stay in the slice so selecting and editing
// them is unaffected; the sidebar simply skips them when not managing.
func (a *App) taskSidebarSpaces(t *tasksOverview) []tasks.Space {
	if t == nil {
		return nil
	}
	var order []string
	if a.settings != nil {
		order = a.settings.Get().TasksSpaceOrder
	}
	return orderSpaces(t.spaces, order)
}

func orderSpaces(items []tasks.Space, order []string) []tasks.Space {
	if len(items) == 0 || len(order) == 0 {
		return items
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	out := append([]tasks.Space(nil), items...)
	sortByRank(out, func(sp tasks.Space) string { return sp.ID }, rank)
	return out
}

// taskSidebarAgents returns the bots in the saved drag order.
func (a *App) taskSidebarAgents(t *tasksOverview) []tasks.Agent {
	if t == nil {
		return nil
	}
	var order []string
	if a.settings != nil {
		order = a.settings.Get().TasksAgentOrder
	}
	if len(t.agents) == 0 || len(order) == 0 {
		return t.agents
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	out := append([]tasks.Agent(nil), t.agents...)
	sortByRank(out, func(ag tasks.Agent) string { return ag.ID }, rank)
	return out
}

func sortByRank[T any](items []T, id func(T) string, rank map[string]int) {
	// Stable placement: known ids in their saved order, unknown ids keep their
	// relative server order after them.
	sortStable(len(items), func(i, j int) bool {
		ri, iok := rank[id(items[i])]
		rj, jok := rank[id(items[j])]
		switch {
		case iok && jok:
			return ri < rj
		case iok:
			return true
		case jok:
			return false
		}
		return false
	}, func(i, j int) { items[i], items[j] = items[j], items[i] })
}

// sortStable is a small insertion sort so order helpers do not pull in sort
// comparator coupling; the lists are short (spaces and bots).
func sortStable(n int, less func(i, j int) bool, swap func(i, j int)) {
	for i := 1; i < n; i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			swap(j, j-1)
		}
	}
}

func (a *App) setTasksSpacesCollapsed(collapsed bool) {
	if a.settings == nil {
		return
	}
	if err := a.settings.Update(func(st *store.Settings) {
		st.TasksSpacesCollapsed = collapsed
	}); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.refresh()
}

func (a *App) setTasksAgentsCollapsed(collapsed bool) {
	if a.settings == nil {
		return
	}
	if err := a.settings.Update(func(st *store.Settings) {
		st.TasksAgentsCollapsed = collapsed
	}); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.refresh()
}

// tasksSideHeader is a collapsible section heading in the sidebar: chevron,
// title and count, plus an optional trailing add button.
func (a *App) tasksSideHeader(label string, collapsed bool, count int, onToggle func(), addLabel string, onAdd func()) {
	ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		chevron := "chevron-down"
		if collapsed {
			chevron = "chevron-right"
		}
		head := ui.ButtonBase().Label(label).FocusRing(true).Style(
			s.Height(26), s.Grow(1), s.MinWidth(0), s.Padding(Space4, Space4),
			s.Radius(RadiusControl), s.Align(s.Center), s.Justify(s.Start),
			s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		)
		head = head.Style(s.Gap(Space4))
		head.Children(func() {
			ui.Icon(icon(chevron)).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Text3), s.NoShrink(true))
			text := label
			if count >= 0 {
				text += " · " + strconv.Itoa(count)
			}
			ui.Text(text).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		})
		head.OnClick(onToggle)
		if onAdd != nil {
			add := bareIconSquare("plus", addLabel, a.actionSize())
			add.OnClick(onAdd)
		}
	})
}

// tasksSidebarSpaces draws the sidebar's spaces section, which can be folded
// shut and reordered by dragging a row.
func (a *App) tasksSidebarSpaces(t *tasksOverview) {
	collapsed := false
	if a.settings != nil {
		collapsed = a.settings.Get().TasksSpacesCollapsed
	}
	a.tasksSideHeader(S("tasks.spaces.title"), collapsed, -1, func() {
		a.setTasksSpacesCollapsed(!collapsed)
	}, S("tasks.spaces.new"), func() { a.openSpaceForm("new") })
	if t.spaceErr != "" {
		ui.Text(t.spaceErr).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	if collapsed {
		return
	}
	spaces := a.taskSidebarSpaces(t)
	if len(spaces) == 0 {
		if !t.loading {
			ui.Text(S("tasks.spaces.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		}
		return
	}
	for _, sp := range spaces {
		if sp.Archived && !t.managing {
			continue
		}
		sp := sp
		card := a.tasksSpaceCard(t, sp)
		a.taskSideRects["space:"+sp.ID] = card
		a.taskSideRowDrag(card, "space", sp.ID)
		card.OnPointer(a.taskSideDragPointer("space", sp.ID))
	}
}

// tasksSidebarAgents draws the sidebar's bots section with the same fold and
// drag behaviour as spaces.
func (a *App) tasksSidebarAgents(t *tasksOverview) {
	collapsed := false
	if a.settings != nil {
		collapsed = a.settings.Get().TasksAgentsCollapsed
	}
	a.tasksSideHeader(S("tasks.agents.title"), collapsed, len(t.agents), func() {
		a.setTasksAgentsCollapsed(!collapsed)
	}, S("tasks.agents.new"), func() { a.openAgentForm(nil) })
	if collapsed {
		return
	}
	if len(t.agents) == 0 {
		ui.Text(S("tasks.agents.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
		return
	}
	for _, ag := range a.taskSidebarAgents(t) {
		ag := ag
		row := ui.Row().Key(ag.ID).Style(
			s.Gap(Space8), s.Align(s.Center), s.Padding(Space8, Space8), s.Radius(RadiusCard),
			s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		)
		row.Children(func() {
			ui.Text(ag.Name+" · "+ag.Kind).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		})
		row.OnClick(func() {
			if time.Since(a.taskSideDragEndAt) < 300*time.Millisecond {
				return
			}
			a.openAgentForm(&ag)
		})
		a.taskSideRects["agent:"+ag.ID] = row
		a.taskSideRowDrag(row, "agent", ag.ID)
		row.OnPointer(a.taskSideDragPointer("agent", ag.ID))
	}
}

// taskSideRowDrag gives a sidebar space or bot row the same drag treatment
// as the homepage sidebar and task cards: the lifted row follows the pointer
// with a slight scale and raised shadow while the rows it crosses slide with a
// spring to open its slot.
func (a *App) taskSideRowDrag(row ui.Element, kind, id string) {
	spring := dragSpring
	shiftY := ui.NewAnimated(0, spring)
	ui.Watch(func() float32 {
		if a.taskSideDragSig != nil {
			a.taskSideDragSig.Get()
		}
		st := &a.taskSideDrag
		if !st.active || st.kind != kind || st.id == id {
			return 0
		}
		return st.rowShifts[id]
	}, func(v, _ float32) {
		st := &a.taskSideDrag
		if st.active && st.kind == kind && st.id != id {
			shiftY.Animate(v, spring)
		} else {
			shiftY.Jump(0)
		}
	})
	lifted := func() bool {
		if a.taskSideDragSig != nil {
			a.taskSideDragSig.Get()
		}
		st := &a.taskSideDrag
		return st.active && st.kind == kind && st.id == id
	}
	a.styleDragRow(row, lifted, func() s.Transform {
		if a.taskSideDragSig != nil {
			a.taskSideDragSig.Get()
		}
		st := &a.taskSideDrag
		t := s.Transform{}
		if st.active && st.kind == kind {
			if st.id == id {
				y := st.dragY
				if a.taskSideDragY != nil {
					y = a.taskSideDragY.Get()
				}
				return dragLiftedPose(y)
			}
			t.Y = shiftY.Get()
		}
		return t
	}, nil)
}

// taskSideDragBump wakes the sidebar rows' drag styling without rebuilding
// them, so the row under the pointer keeps its capture.
func (a *App) taskSideDragBump() {
	if a.taskSideDragSig == nil {
		a.taskSideDragSig = ui.NewSignal(uint64(0))
		return
	}
	a.taskSideDragSig.Set(a.taskSideDragSig.Peek() + 1)
}

func (a *App) taskSideDragYBump() {
	if a.taskSideDragY == nil {
		a.taskSideDragY = ui.NewSignal(float32(0))
		return
	}
	a.taskSideDragY.Set(a.taskSideDrag.dragY)
}

// taskSideOrder returns the visible ids of one sidebar section in display
// order, the same order the drag measures and the drop rewrites.
func (a *App) taskSideOrder(kind string) []string {
	t := a.tasks
	if t == nil {
		return nil
	}
	switch kind {
	case "space":
		ids := make([]string, 0, len(t.spaces))
		for _, sp := range a.taskSidebarSpaces(t) {
			if sp.Archived && !t.managing {
				continue
			}
			ids = append(ids, sp.ID)
		}
		return ids
	case "agent":
		ids := make([]string, 0, len(t.agents))
		for _, ag := range a.taskSidebarAgents(t) {
			ids = append(ids, ag.ID)
		}
		return ids
	}
	return nil
}

// taskSideDragPointer reorders a sidebar space or bot row. A press and release
// without movement stays a normal click; once the pointer moves, the lifted
// row follows it and the rows it crosses make room until the drop saves the
// new order for the next launch.
func (a *App) taskSideDragPointer(kind, id string) func(ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if a.phone() || a.tasks == nil {
			return
		}
		st := &a.taskSideDrag
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			ids := a.taskSideOrder(kind)
			from := -1
			for i, oid := range ids {
				if oid == id {
					from = i
					break
				}
			}
			if from < 0 || len(ids) < 2 {
				return
			}
			slots := make([]float32, len(ids))
			heights := make([]float32, len(ids))
			for i, oid := range ids {
				el, ok := a.taskSideRects[kind+":"+oid]
				if !ok {
					return
				}
				r := el.Bounds()
				if r.W <= 0 || r.H <= 0 {
					return
				}
				slots[i], heights[i] = r.Y, r.H
			}
			*st = taskSideDragState{
				kind: kind, id: id, pressed: true,
				startX: ev.Window.X, startY: ev.Window.Y,
				from: from, to: from, ids: ids, slots: slots, heights: heights,
			}
		case ui.PointerMove:
			if !st.pressed || st.kind != kind || st.id != id {
				return
			}
			dy := ev.Window.Y - st.startY
			if !st.active {
				if abs32(ev.Window.X-st.startX) < 4 && abs32(dy) < 4 {
					return
				}
				st.active = true
				st.to = st.from
				st.shifts = make([]float32, len(st.ids))
				st.rowShifts = map[string]float32{}
				st.dragY = 0
				a.taskSideDragBump()
				a.taskSideDragYBump()
			}
			// The lifted row stays inside the run of sibling rows.
			if n := len(st.slots); n > 0 && st.from >= 0 && st.from < n {
				lo := st.slots[0] - st.slots[st.from]
				hi := st.slots[n-1] + st.heights[n-1] - (st.slots[st.from] + st.heights[st.from])
				if lo > hi {
					lo, hi = hi, lo
				}
				dy = max(lo, min(dy, hi))
			}
			st.dragY = dy
			a.taskSideDragYBump()
			draggedTop := st.slots[st.from] + dy
			to := st.from
			if dy > 0 {
				travel := float32(0)
				for i := st.from + 1; i < len(st.heights); i++ {
					travel += st.heights[i]
					if draggedTop >= st.slots[st.from]+travel {
						to = i
					} else {
						break
					}
				}
			} else if dy < 0 {
				travel := float32(0)
				for i := st.from - 1; i >= 0; i-- {
					travel += st.heights[i]
					if draggedTop <= st.slots[st.from]-travel {
						to = i
					} else {
						break
					}
				}
			}
			if to < 0 {
				to = 0
			}
			if to >= len(st.ids) {
				to = len(st.ids) - 1
			}
			if to == st.to {
				return
			}
			st.to = to
			for i := range st.shifts {
				st.shifts[i] = 0
			}
			fromH := st.heights[st.from]
			if to < st.from {
				for i := to; i < st.from; i++ {
					if i < len(st.shifts) {
						st.shifts[i] = fromH
					}
				}
			} else if to > st.from {
				for i := st.from + 1; i <= to && i < len(st.shifts); i++ {
					st.shifts[i] = -fromH
				}
			}
			rowShifts := map[string]float32{}
			for i, oid := range st.ids {
				if i == st.from || i >= len(st.shifts) {
					continue
				}
				if shift := st.shifts[i]; shift != 0 {
					rowShifts[oid] = shift
				}
			}
			st.rowShifts = rowShifts
			a.taskSideDragBump()
		case ui.PointerRelease, ui.PointerCancel:
			if !st.pressed || st.kind != kind || st.id != id {
				return
			}
			active, from, to, ids := st.active, st.from, st.to, st.ids
			*st = taskSideDragState{}
			a.taskSideDragBump()
			a.taskSideDragYBump()
			if !active {
				return
			}
			a.taskSideDragEndAt = time.Now()
			if ev.Kind == ui.PointerCancel || to == from {
				return
			}
			a.commitTaskSideMove(kind, id, from, to, ids)
		}
	}
}

// commitTaskSideMove moves the dragged row to its dropped index, reorders the
// live slice so the change is visible before the next server read lands, and
// saves the order for the next launch.
func (a *App) commitTaskSideMove(kind, id string, from, to int, ids []string) {
	t := a.tasks
	if t == nil || len(ids) < 2 || from < 0 || from >= len(ids) || to < 0 || to >= len(ids) {
		return
	}
	newOrder := make([]string, 0, len(ids))
	for i, oid := range ids {
		if i != from {
			newOrder = append(newOrder, oid)
		}
	}
	newOrder = append(newOrder[:to], append([]string{id}, newOrder[to:]...)...)
	// Reorder the live slice too, so the drag is visible before the next
	// server read lands, and keep visible rows in their dropped positions
	// among hidden archived spaces.
	switch kind {
	case "space":
		pos := make(map[string]int, len(newOrder))
		for i, sid := range newOrder {
			pos[sid] = i
		}
		sortVisibleSpaces(t.spaces, pos)
	case "agent":
		pos := make(map[string]int, len(newOrder))
		for i, aid := range newOrder {
			pos[aid] = i
		}
		sortByRank(t.agents, func(ag tasks.Agent) string { return ag.ID }, pos)
	default:
		return
	}
	if a.settings == nil {
		a.refresh()
		return
	}
	if err := a.settings.Update(func(st *store.Settings) {
		if kind == "space" {
			st.TasksSpaceOrder = newOrder
		} else {
			st.TasksAgentOrder = newOrder
		}
	}); err != nil {
		a.toastErr(err.Error())
	}
	a.refresh()
}

// sortVisibleSpaces applies a dragged order to the visible spaces while
// leaving archived entries in their existing slots.
func sortVisibleSpaces(spaces []tasks.Space, pos map[string]int) {
	visible := make([]tasks.Space, 0, len(spaces))
	for _, sp := range spaces {
		if _, ok := pos[sp.ID]; ok {
			visible = append(visible, sp)
		}
	}
	sortByRank(visible, func(sp tasks.Space) string { return sp.ID }, pos)
	i := 0
	for k, sp := range spaces {
		if _, ok := pos[sp.ID]; ok {
			spaces[k] = visible[i]
			i++
		}
	}
}
