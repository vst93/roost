package herdrtui

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

// A drag between workspaces moves the workspace, because a pane has no place in
// the workspace order of its own.
func TestADragBetweenWorkspacesMovesTheWorkspace(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1", "w2", "w3"},
		tabs:         map[string][]string{"w1": {"w1:1"}, "w2": {"w2:1"}, "w3": {"w3:1"}},
		tabWorkspace: map[string]string{"w1:1": "w1", "w2:1": "w2", "w3:1": "w3"},
	}
	got, ok := order.target(sessionIn("w1", "w1:1"), "w2:1", false)
	if !ok || got.kind != reorderWorkspace || got.index != 1 {
		t.Errorf("target = %+v, %v; want the workspace at index 1", got, ok)
	}
}

// A drag inside one workspace moves the tab, and herdr's insert_index is the
// target's own position when the item comes from below it.
func TestADragBetweenTabsMovesTheTab(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1"},
		tabs:         map[string][]string{"w1": {"w1:1", "w1:2", "w1:3"}},
		tabWorkspace: map[string]string{"w1:1": "w1", "w1:2": "w1", "w1:3": "w1"},
	}
	got, ok := order.target(sessionIn("w1", "w1:3"), "w1:1", false)
	if !ok || got.kind != reorderTab || got.index != 0 {
		t.Errorf("target = %+v, %v; want the tab at index 0", got, ok)
	}
}

// A drag inside one tab moves nothing: herdr has no list order for the panes of a
// tab, because they are arranged by the split layout.
func TestADragInsideOneTabIsRefused(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1"},
		tabs:         map[string][]string{"w1": {"w1:1"}},
		tabWorkspace: map[string]string{"w1:1": "w1"},
	}
	if got, ok := order.target(sessionIn("w1", "w1:1"), "w1:1", false); ok {
		t.Errorf("a drag inside one tab produced %+v", got)
	}
}

// Dropping past everything moves the workspace last, which herdr spells as an
// insert index one past the end.
func TestADropAtTheEndGoesLast(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1", "w2"},
		tabs:         map[string][]string{"w1": {"w1:1"}, "w2": {"w2:1"}},
		tabWorkspace: map[string]string{"w1:1": "w1", "w2:1": "w2"},
	}
	got, ok := order.target(sessionIn("w1", "w1:1"), "", false)
	if !ok || got.kind != reorderWorkspace || got.index != 2 {
		t.Errorf("target = %+v, %v; want the workspace after the last one", got, ok)
	}
}

// A neighbour this window cannot place is no target at all, rather than a move to
// index zero.
func TestAnUnknownNeighbourIsNoTarget(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1"},
		tabs:         map[string][]string{"w1": {"w1:1"}},
		tabWorkspace: map[string]string{"w1:1": "w1"},
	}
	if got, ok := order.target(sessionIn("w1", "w1:1"), "w9:9", false); ok {
		t.Errorf("an unknown neighbour produced %+v", got)
	}
	// And a row dragged onto itself is not a move either.
	if got, ok := order.target(sessionIn("w1", "w1:1"), "w1:1", false); ok {
		t.Errorf("a row dragged onto its own tab produced %+v", got)
	}
}

// sessionIn is a session in one workspace and tab.
func sessionIn(workspace, tab string) core.Session {
	return core.Session{Workspace: workspace, Tab: tab}
}

// A row names a pane, and herdr's order is kept on the tab holding it: the
// neighbour resolves through the pane listing rather than being taken for a
// tab id.
func TestAPaneNeighbourResolvesToItsTab(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1", "w2"},
		tabs:         map[string][]string{"w1": {"w1:1", "w1:2"}, "w2": {"w2:1"}},
		tabWorkspace: map[string]string{"w1:1": "w1", "w1:2": "w1", "w2:1": "w2"},
		panes: map[string]panePlace{
			"w1:p1": {workspace: "w1", tab: "w1:1"},
			"w1:p2": {workspace: "w1", tab: "w1:2"},
			"w2:p1": {workspace: "w2", tab: "w2:1"},
		},
	}
	got, ok := order.target(core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:1"}, "w1:p2", false)
	if !ok || got.kind != reorderTab || got.index != 1 {
		t.Errorf("pane neighbour target = %+v, %v; want tab at 1", got, ok)
	}
	got, ok = order.target(core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:1"}, "w2:p1", false)
	if !ok || got.kind != reorderWorkspace || got.index != 1 {
		t.Errorf("cross-workspace pane target = %+v, %v; want workspace at 1", got, ok)
	}
}

// A list grouped by workspace can only move tabs inside that workspace, and
// its end is the end of that workspace's tabs rather than the end of all
// workspaces.
func TestWithinWorkspaceKeepsTheMoveInThatWorkspace(t *testing.T) {
	order := runtimeOrder{
		workspaces:   []string{"w1", "w2"},
		tabs:         map[string][]string{"w1": {"w1:1", "w1:2"}, "w2": {"w2:1"}},
		tabWorkspace: map[string]string{"w1:1": "w1", "w1:2": "w1", "w2:1": "w2"},
		panes: map[string]panePlace{
			"w1:p1": {workspace: "w1", tab: "w1:1"},
			"w2:p1": {workspace: "w2", tab: "w2:1"},
		},
	}
	session := core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:1"}
	if got, ok := order.target(session, "w2:p1", true); ok {
		t.Errorf("a pane in another workspace produced %+v inside one workspace", got)
	}
	got, ok := order.target(session, "", true)
	if !ok || got.kind != reorderTab || got.index != 2 {
		t.Errorf("end of workspace target = %+v, %v; want the end of w1's tabs", got, ok)
	}
}
