package herdrtui

import (
	"context"
	"fmt"
	"sort"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Reorder moves a pane to another place in herdr's own order.
//
// What gets moved depends on what the two rows share, and that is the whole
// subtlety: herdr keeps three orders — workspaces, tabs within a workspace, and the
// split layout within a tab — and a list that flattens all three has to say which
// one a drag changes. This picks the coarsest one that makes a difference:
//
//   - different workspaces: the workspace moves, and its tabs and panes go with it.
//   - same workspace, different tabs: the tab moves.
//   - same tab: nothing moves. herdr has no list order for the panes inside a tab;
//     they are arranged by the split layout, which is geometry. A drag there is
//     refused rather than quietly reordering some other thing.
//
// The target index is computed from the runtime's own order, read fresh at drag
// time: a person may have moved something in their terminal since this window last
// drew the list, and an index taken from a stale copy would land the pane where
// nobody asked for it.
func (a *Adapter) Reorder(ctx context.Context, req adapter.ReorderRequest) error {
	session, before := req.Session, req.Before
	if session.Workspace == "" || session.Tab == "" {
		return fmt.Errorf("reorder: %s has no workspace or tab", session.ID)
	}
	p, err := a.rpc()
	if err != nil {
		return err
	}
	order, err := readRuntimeOrder(ctx, p)
	if err != nil {
		return err
	}
	target, ok := order.target(session, before, req.WithinWorkspace)
	if !ok {
		return nil
	}
	switch target.kind {
	case reorderWorkspace:
		return p.call(ctx, "workspace.move", map[string]any{
			"workspace_id": session.Workspace,
			"insert_index": target.index,
		}, nil)
	case reorderTab:
		return p.call(ctx, "tab.move", map[string]any{
			"tab_id":       session.Tab,
			"insert_index": target.index,
		}, nil)
	}
	return nil
}

// reorderKind is which of herdr's orders a drag changes.
type reorderKind int

const (
	reorderNone reorderKind = iota
	reorderWorkspace
	reorderTab
)

// reorderTarget is where the moved thing goes, in herdr's insert_index terms.
type reorderTarget struct {
	kind  reorderKind
	index int
}

// runtimeOrder is the arrangement herdr holds right now: workspaces in order, and
// the tabs of each in order.
type runtimeOrder struct {
	workspaces []string
	tabs       map[string][]string
	// tabWorkspace is which workspace a tab belongs to, for the neighbour lookup.
	tabWorkspace map[string]string
	// panes maps a pane id to the tab and workspace holding it: a row in the
	// list is a pane, while herdr's orders are workspaces and tabs.
	panes map[string]panePlace
}

type panePlace struct{ workspace, tab string }

// runtimeOrder reads the runtime's workspaces and tabs.
//
// Both calls are reads, so a dropped pooled connection is retried: the order is not
// changed by asking for it, and an answer from a second attempt is as good as the
// first.
func readRuntimeOrder(ctx context.Context, p *pool) (runtimeOrder, error) {
	var ws struct {
		Workspaces []struct {
			ID    string `json:"workspace_id"`
			Order int    `json:"number"`
		} `json:"workspaces"`
	}
	if err := p.call(ctx, "workspace.list", struct{}{}, &ws); err != nil {
		return runtimeOrder{}, err
	}
	sort.SliceStable(ws.Workspaces, func(i, j int) bool {
		return ws.Workspaces[i].Order < ws.Workspaces[j].Order
	})
	var tabs struct {
		Tabs []struct {
			ID          string `json:"tab_id"`
			WorkspaceID string `json:"workspace_id"`
			Number      int    `json:"number"`
		} `json:"tabs"`
	}
	if err := p.call(ctx, "tab.list", struct{}{}, &tabs); err != nil {
		return runtimeOrder{}, err
	}
	order := runtimeOrder{tabs: map[string][]string{}, tabWorkspace: map[string]string{}, panes: map[string]panePlace{}}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return runtimeOrder{}, err
	}
	for _, pane := range panes {
		if pane.PaneID != "" && pane.TabID != "" {
			order.panes[pane.PaneID] = panePlace{workspace: pane.WorkspaceID, tab: pane.TabID}
		}
	}
	for _, w := range ws.Workspaces {
		order.workspaces = append(order.workspaces, w.ID)
	}
	sort.SliceStable(tabs.Tabs, func(i, j int) bool {
		if tabs.Tabs[i].WorkspaceID != tabs.Tabs[j].WorkspaceID {
			return tabs.Tabs[i].WorkspaceID < tabs.Tabs[j].WorkspaceID
		}
		return tabs.Tabs[i].Number < tabs.Tabs[j].Number
	})
	for _, t := range tabs.Tabs {
		order.tabs[t.WorkspaceID] = append(order.tabs[t.WorkspaceID], t.ID)
		order.tabWorkspace[t.ID] = t.WorkspaceID
	}
	return order, nil
}

// target decides what a drag changes and where it lands.
//
// herdr's insert_index counts gaps rather than items, so a move downward past the
// neighbour inserts after it — one more than its position — while a move upward
// lands at the neighbour's own position, because the source is removed first and
// everything after it shifts down. That asymmetry is herdr's own, and it is
// reproduced rather than smoothed over: an index off by one puts the row on the
// wrong side of its neighbour, which looks like nothing happened at all.
func (o runtimeOrder) target(session core.Session, before string, withinWorkspace bool) (reorderTarget, bool) {
	if before == "" {
		if withinWorkspace {
			tabs := o.tabs[session.Workspace]
			if len(tabs) == 0 {
				return reorderTarget{}, false
			}
			return reorderTarget{kind: reorderTab, index: len(tabs)}, true
		}
		// No neighbour: the end of the finest list. A workspace has no parent, so
		// that is the only end there is.
		return reorderTarget{kind: reorderWorkspace, index: len(o.workspaces)}, len(o.workspaces) > 0
	}
	if before == session.ID || before == session.Tab || before == session.Workspace {
		return reorderTarget{}, false
	}
	tab, workspace, ok := o.place(before)
	if !ok {
		return reorderTarget{}, false
	}
	if withinWorkspace {
		if workspace != session.Workspace || tab == session.Tab {
			return reorderTarget{}, false
		}
		index, found := indexOf(o.tabs[session.Workspace], tab)
		if !found {
			return reorderTarget{}, false
		}
		return reorderTarget{kind: reorderTab, index: index}, true
	}
	switch {
	case workspace != session.Workspace:
		index, found := indexOf(o.workspaces, workspace)
		if !found {
			return reorderTarget{}, false
		}
		return reorderTarget{kind: reorderWorkspace, index: index}, true
	case tab != session.Tab:
		index, found := indexOf(o.tabs[session.Workspace], tab)
		if !found {
			return reorderTarget{}, false
		}
		return reorderTarget{kind: reorderTab, index: index}, true
	}
	// Same tab: herdr has no list order for panes inside one.
	return reorderTarget{}, false
}

// place resolves a neighbour to the tab and workspace holding it. A row in the
// list names a pane; older callers name a tab.
func (o runtimeOrder) place(id string) (tab, workspace string, ok bool) {
	if p, found := o.panes[id]; found {
		ws := p.workspace
		if ws == "" {
			ws = o.tabWorkspace[p.tab]
		}
		if p.tab == "" || ws == "" {
			return "", "", false
		}
		return p.tab, ws, true
	}
	if ws, found := o.tabWorkspace[id]; found {
		return id, ws, true
	}
	return "", "", false
}

// indexOf is a value's position in a list.
func indexOf(list []string, value string) (int, bool) {
	for i, item := range list {
		if item == value {
			return i, true
		}
	}
	return 0, false
}
