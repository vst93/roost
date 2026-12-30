package app

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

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
		row.OnPointer(a.taskSideDragPointer("agent", ag.ID))
	}
}

// taskSideDragPointer reorders a sidebar space or bot row. A press and release
// without movement stays a normal click; once the pointer moves, the drop
// position comes from the row boxes seen in the last frame.
func (a *App) taskSideDragPointer(kind, id string) func(ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if a.phone() || a.tasks == nil {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			a.taskSideDragKind = kind
			a.taskSideDragID = id
			a.taskSideDragStartX = ev.Window.X
			a.taskSideDragStartY = ev.Window.Y
			a.taskSideDragActive = false
		case ui.PointerMove:
			if a.taskSideDragKind != kind || a.taskSideDragID != id {
				return
			}
			if !a.taskSideDragActive {
				if abs32(ev.Window.X-a.taskSideDragStartX) < 8 && abs32(ev.Window.Y-a.taskSideDragStartY) < 8 {
					return
				}
				a.taskSideDragActive = true
			}
		case ui.PointerRelease, ui.PointerCancel:
			if a.taskSideDragKind != kind || a.taskSideDragID != id {
				return
			}
			active := a.taskSideDragActive
			a.taskSideDragKind = ""
			a.taskSideDragID = ""
			a.taskSideDragActive = false
			if !active || ev.Kind == ui.PointerCancel {
				return
			}
			a.taskSideDragEndAt = time.Now()
			a.dropTaskSideRow(kind, id, ev.Window.Y)
		}
	}
}

// dropTaskSideRow moves the dragged row to the pointer's place and saves the
// new order for the next launch.
func (a *App) dropTaskSideRow(kind, id string, y float32) {
	t := a.tasks
	if t == nil {
		return
	}
	var ids []string
	switch kind {
	case "space":
		ids = make([]string, 0, len(t.spaces))
		for _, sp := range a.taskSidebarSpaces(t) {
			if sp.Archived && !t.managing {
				continue
			}
			ids = append(ids, sp.ID)
		}
	case "agent":
		ids = make([]string, 0, len(t.agents))
		for _, ag := range a.taskSidebarAgents(t) {
			ids = append(ids, ag.ID)
		}
	default:
		return
	}
	if len(ids) < 2 {
		return
	}
	var others []string
	for _, oid := range ids {
		if oid != id {
			others = append(others, oid)
		}
	}
	insert := len(others)
	for i, oid := range others {
		el, ok := a.taskSideRects[kind+":"+oid]
		if !ok {
			continue
		}
		r := el.Bounds()
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		if y < r.Y+r.H/2 {
			insert = i
			break
		}
	}
	newOrder := make([]string, 0, len(ids))
	for i, oid := range others {
		if i == insert {
			newOrder = append(newOrder, id)
		}
		newOrder = append(newOrder, oid)
	}
	if insert == len(others) {
		newOrder = append(newOrder, id)
	}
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
