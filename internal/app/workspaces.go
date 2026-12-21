package app

import (
	"cmp"
	"slices"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The herdr list is a list of live panes: one row per pane, in the order a
// person arranged it, whatever workspace or tab it lives in.
//
// herdr has two levels under a pane — a workspace holds tabs, a tab holds panes —
// and neither is this list's structure. A pane is what a person watches and
// answers; a workspace is where it lives, which is a thing the row says rather than
// a thing the list is. Grouping is how a person who thinks in workspaces sees the
// same list, and it is a view of it: turn it off and the panes are one run.
//
// The runtime's order is the list's starting order, not its authority. What a
// person changes by dragging is Roost's own order, kept locally (see
// herdr_order.go), because herdr's list order moves whole tabs and workspaces
// while a row here is one pane. The runtime's order remains the fallback for
// panes the saved order does not know, and grouping is applied over the local
// order: a drag inside one group never reorders another group.

// herdrRowOrder is the runtime's own order: workspace, then tab, then pane.
//
// It is the base every local order is laid over, and the tie-break for panes a
// person has not moved.
func herdrRowOrder(x, y core.Session) int {
	return cmp.Or(
		cmp.Compare(x.WorkspaceOrder, y.WorkspaceOrder),
		cmp.Compare(x.TabOrder, y.TabOrder),
		cmp.Compare(x.PaneOrder, y.PaneOrder),
		cmp.Compare(x.ID, y.ID),
	)
}

// herdrItems is the list as one of three shapes.
//
//   - not grouped: every pane, in the local order over the runtime's.
//   - by workspace: a heading per workspace, its panes under it.
//   - by kind: a heading for the agents and one for the terminals, each pane under
//     the one it belongs to.
//
// The grouping is the view over one ordered list of panes, so every shape holds
// the same order and a drag only changes the dragged row's place. Rows that share
// a runtime tab are marked before grouping, so the mark follows a row into
// whichever group it lands in.
func (a *App) herdrItems(rows []view.Row) []sidebarItem {
	slices.SortStableFunc(rows, func(x, y view.Row) int {
		return herdrRowOrder(x.Session, y.Session)
	})
	rows = a.applyHerdrOrder(rows)
	markHerdrScreens(rows)
	// Several hosts in one view get a source heading above the chosen shape:
	// panes from different machines are never interleaved, and a drag stays
	// inside its host. With one host the list keeps its single-level shape.
	if rowsHaveMultipleSources(rows) {
		return a.herdrSourceItems(rows)
	}
	return a.herdrShapeItems(rows)
}

// herdrShapeItems lays the chosen grouping over one host's panes.
func (a *App) herdrShapeItems(rows []view.Row) []sidebarItem {
	switch a.sidebarNav.grouping {
	case groupWorkspace:
		return a.herdrWorkspaceItems(rows)
	case groupPaneType:
		return a.herdrKindItems(rows)
	}
	return inventoryRows(rows)
}

// herdrSourceItems puts a host heading above each source's run of the list:
// with local and remote panes live at once, two same-kind groups are two
// groups because they belong to two machines, and the heading says so.
func (a *App) herdrSourceItems(rows []view.Row) []sidebarItem {
	var order []core.SourceID
	seen := map[core.SourceID]bool{}
	for _, conn := range a.inventoryConnections() {
		for _, row := range rows {
			if row.Session.Source == conn.Source.ID && !seen[row.Session.Source] {
				order = append(order, row.Session.Source)
				seen[row.Session.Source] = true
				break
			}
		}
	}
	for _, row := range rows {
		if !seen[row.Session.Source] {
			order = append(order, row.Session.Source)
			seen[row.Session.Source] = true
		}
	}
	var out []sidebarItem
	for _, source := range order {
		var sub []view.Row
		for _, row := range rows {
			if row.Session.Source == source {
				sub = append(sub, row)
			}
		}
		key := workspaceKey{source: source, id: "source", mode: groupSource}
		out = append(out, sidebarItem{
			header: true, workspace: key, fold: &key,
			group: view.Group{Title: a.sourceName(source), Rows: sub},
		})
		if a.collapsedWorkspaces[key] {
			continue
		}
		shape := a.herdrShapeItems(sub)
		// The flat shape has no group of its own: tag its rows with the host
		// so a drag cannot leave the source it started in.
		if a.sidebarNav.grouping != groupWorkspace && a.sidebarNav.grouping != groupPaneType {
			for i := range shape {
				if shape[i].row.Session.ID != "" {
					shape[i].workspace = key
				}
			}
		}
		out = append(out, shape...)
	}
	return out
}

// herdrWorkspaceItems groups the panes by the workspace they live in.
//
// A workspace is a heading rather than a row: it has no state of its own, nothing
// to open, and no click that means anything other than "one of my panes". As a row
// it would be a click target that opens something arbitrary; as a heading it is the
// name of the run of rows under it, which is what it is.
func (a *App) herdrWorkspaceItems(rows []view.Row) []sidebarItem {
	var keys []workspaceKey
	groups := map[workspaceKey][]view.Row{}
	labels := map[workspaceKey]string{}
	for _, row := range rows {
		s := row.Session
		key := workspaceKey{source: s.Source, id: s.Workspace, mode: groupWorkspace}
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
			label := s.WorkspaceLabel
			if label == "" {
				label = a.sourceName(s.Source)
			}
			labels[key] = label
		}
		groups[key] = append(groups[key], row)
	}
	var out []sidebarItem
	for _, key := range keys {
		out = append(out, sidebarItem{
			header: true, workspace: key, fold: &key,
			group: view.Group{Title: labels[key], Rows: groups[key]},
		})
		if !a.collapsedWorkspaces[key] {
			out = append(out, groupedRows(key, groups[key])...)
		}
	}
	return out
}

// groupedRows tags rows with the group they belong to, which is what a drag
// stays inside while grouping is on.
func groupedRows(key workspaceKey, rows []view.Row) []sidebarItem {
	out := inventoryRows(rows)
	for i := range out {
		out[i].workspace = key
	}
	return out
}

// herdrKindItems groups the panes by what runs in them: an agent, or a shell.
//
// The two are not separate lists — a workspace can hold both, and a person who
// grouped by kind asked to see them apart for a moment, not to be told they live in
// different places. So it is a heading over a run of rows, and the row still says
// which workspace it is in.
func (a *App) herdrKindItems(rows []view.Row) []sidebarItem {
	var keys []workspaceKey
	groups := map[workspaceKey][]view.Row{}
	for _, row := range rows {
		kind := "sidebar.agents"
		if row.Session.TerminalOnly {
			kind = "sidebar.shells"
		}
		key := workspaceKey{source: row.Session.Source, id: kind, mode: groupPaneType}
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], row)
	}
	var out []sidebarItem
	for _, key := range keys {
		out = append(out, sidebarItem{
			header: true, workspace: key, fold: &key,
			group: view.Group{Title: S(key.id), Rows: groups[key]},
		})
		if !a.collapsedWorkspaces[key] {
			out = append(out, groupedRows(key, groups[key])...)
		}
	}
	return out
}
