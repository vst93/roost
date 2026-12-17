package app

import (
	"cmp"
	"slices"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The herdr list is a list of live panes: one row per pane, in the runtime's own
// order, whatever workspace or tab it lives in.
//
// herdr has two levels under a pane — a workspace holds tabs, a tab holds panes —
// and neither is this list's structure. A pane is what a person watches and
// answers; a workspace is where it lives, which is a thing the row says rather than
// a thing the list is. Grouping is how a person who thinks in workspaces sees the
// same list, and it is a view of it: turn it off and the panes are one run in the
// runtime's order.
//
// The runtime's order is the list's order, always. There is no sort setting, because
// a live list has nothing to sort by: a pane has no conversation timestamp, and its
// name is the title of whatever program happens to be running in it. What a person
// can do instead is drag a row where they want it, and that is a change to the
// runtime's own order — see reorder.go — so the terminal and this list keep agreeing.

// herdrRowOrder is the runtime's own order: workspace, then tab, then pane.
//
// It is the one order the list has, and every grouping keeps it inside its groups:
// a workspace's panes appear in the order herdr has them, so the terminal and the
// list never disagree about what comes first.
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
//   - not grouped: every pane, in the runtime's order.
//   - by workspace: a heading per workspace, its panes under it.
//   - by kind: a heading for the agents and one for the terminals, each pane under
//     the one it belongs to.
//
// The grouping is the view. The order inside every shape is the runtime's, and the
// only thing that changes it is a drag.
func (a *App) herdrItems(rows []view.Row) []sidebarItem {
	slices.SortStableFunc(rows, func(x, y view.Row) int {
		return herdrRowOrder(x.Session, y.Session)
	})
	rows = a.applyPendingReorder(rows)
	switch a.sidebarNav.grouping {
	case groupWorkspace:
		return a.herdrWorkspaceItems(rows)
	case groupPaneType:
		return a.herdrKindItems(rows)
	}
	return inventoryRows(rows)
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
