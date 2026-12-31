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

// herdrSpaceKey is the workspace identity panes are grouped by: a named
// workspace merges across hosts as in the workspace grouping, while a nameless
// one stays per-host.
func herdrSpaceKey(s core.Session) workspaceKey {
	if s.Workspace == "" {
		return workspaceKey{source: s.Source, id: "", mode: groupWorkspace}
	}
	return workspaceKey{id: s.Workspace, mode: groupWorkspace}
}

// herdrBlockKey is the block a herdr row is dragged and ordered as: one screen
// (tab). Split panes share a tab and move together; tabs created in the same
// workspace have distinct ids and stay separate blocks. A pane with no tab
// identity is its own block.
func herdrBlockKey(s core.Session) workspaceKey {
	if s.Tab == "" {
		return workspaceKey{source: s.Source, id: s.ID, mode: groupWorkspace}
	}
	return workspaceKey{source: s.Source, id: s.Workspace + "\x00" + s.Tab, mode: groupWorkspace}
}

// normalizeHerdrBlocks keeps every screen's panes together, in the order the
// screen first appears: a split tab draws and drags as one block, while separate
// tabs in one workspace keep their own places in the order.
func normalizeHerdrBlocks(rows []view.Row) []view.Row {
	if len(rows) < 2 {
		return rows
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
	if len(keys) <= 1 {
		return rows
	}
	out := make([]view.Row, 0, len(rows))
	for _, k := range keys {
		out = append(out, blocks[k]...)
	}
	return out
}

// herdrItems is the list as one of four shapes.
//
//   - not grouped: every pane, in the local order over the runtime's.
//   - by workspace: a heading per workspace, its panes under it.
//   - by kind: a heading for the agents and one for the terminals, each pane under
//     the one it belongs to.
//   - by source: a heading per host/tool, its panes under it.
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
	rows = normalizeHerdrBlocks(rows)
	markHerdrScreens(rows)
	multi := rowsHaveMultipleSources(rows)
	var out []sidebarItem
	switch a.sidebarNav.grouping {
	case groupWorkspace:
		out = a.herdrWorkspaceItems(rows)
	case groupPaneType:
		out = a.herdrKindItems(rows)
	case groupSource:
		out = a.herdrSourceItems(rows)
	default:
		out = inventoryRows(rows)
	}
	markHerdrScreenRuns(out)
	// With panes from several hosts in one list, remote rows carry the app's
	// small remote symbol — the same mark Hermes and History rows use. Local
	// rows carry nothing. A remote host's name joins the mark only when more
	// than one remote host contributes, so it appears exactly when it is
	// needed. Same-kind groups still merge across hosts.
	// Grouped by source, the heading already names the host, so repeating the
	// remote mark on every row would be the same fact twice.
	if multi && a.settings != nil && a.sidebarNav.grouping != groupSource {
		settings := a.settings.Get()
		remotes := map[core.SourceID]bool{}
		for _, row := range rows {
			source := row.Session.Source
			if sourceSection(settings, a.sourceOf(source)) == settingsRemote {
				remotes[source] = true
			}
		}
		named := len(remotes) > 1
		for i := range out {
			if out[i].row.Session.ID == "" {
				continue
			}
			source := out[i].row.Session.Source
			if !remotes[source] {
				continue
			}
			out[i].showRemote = true
			if named {
				out[i].remoteName = a.sourceName(source)
			}
		}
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
		// A workspace name is the heading people read; the same workspace
		// name on two hosts merges into one section, and its rows carry the
		// host mark. Only a nameless workspace stays per-host.
		key := herdrSpaceKey(s)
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
	keys = a.orderHerdrGroups(groupWorkspace, keys)
	var out []sidebarItem
	for _, key := range keys {
		groupRows := a.orderHerdrGroupRows(groupWorkspace, key, groups[key])
		closed := a.collapsedWorkspaces[key]
		out = append(out, sidebarItem{
			header: true, workspace: key, fold: &key, closed: closed,
			group: view.Group{Title: labels[key], Rows: groupRows},
		})
		if !closed {
			out = append(out, groupedRows(key, groupRows)...)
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
		// Agents from every host share one group, and so do shells: the row's
		// source mark distinguishes which machine each pane lives on.
		key := workspaceKey{id: kind, mode: groupPaneType}
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], row)
	}
	keys = a.orderHerdrGroups(groupPaneType, keys)
	var out []sidebarItem
	for _, key := range keys {
		groupRows := a.orderHerdrGroupRows(groupPaneType, key, groups[key])
		closed := a.collapsedWorkspaces[key]
		out = append(out, sidebarItem{
			header: true, workspace: key, fold: &key, closed: closed,
			group: view.Group{Title: S(key.id), Rows: groupRows},
		})
		if !closed {
			out = append(out, groupedRows(key, groupRows)...)
		}
	}
	return out
}

// herdrSourceItems groups the panes by the connection they came from: each
// computer or tool gets a heading and its panes sit under it. Within one
// source the panes keep their workspace blocks, so a split workspace stays
// together inside its source's group.
func (a *App) herdrSourceItems(rows []view.Row) []sidebarItem {
	var keys []workspaceKey
	groups := map[workspaceKey][]view.Row{}
	labels := map[workspaceKey]string{}
	for _, row := range rows {
		s := row.Session
		key := workspaceKey{source: s.Source, id: string(s.Source), mode: groupSource}
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
			labels[key] = a.sourceName(s.Source)
		}
		groups[key] = append(groups[key], row)
	}
	keys = a.orderHerdrGroups(groupSource, keys)
	var out []sidebarItem
	for _, key := range keys {
		groupRows := a.orderHerdrGroupRows(groupSource, key, groups[key])
		closed := a.collapsedWorkspaces[key]
		out = append(out, sidebarItem{
			header: true, workspace: key, fold: &key, closed: closed,
			group: view.Group{Title: labels[key], Rows: groupRows},
		})
		if !closed {
			out = append(out, groupedRows(key, groupRows)...)
		}
	}
	return out
}
