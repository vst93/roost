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
	got, ok := order.target(sessionIn("w1", "w1:1"), "w2:1")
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
	got, ok := order.target(sessionIn("w1", "w1:3"), "w1:1")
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
	if got, ok := order.target(sessionIn("w1", "w1:1"), "w1:1"); ok {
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
	got, ok := order.target(sessionIn("w1", "w1:1"), "")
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
	if got, ok := order.target(sessionIn("w1", "w1:1"), "w9:9"); ok {
		t.Errorf("an unknown neighbour produced %+v", got)
	}
	// And a row dragged onto itself is not a move either.
	if got, ok := order.target(sessionIn("w1", "w1:1"), "w1:1"); ok {
		t.Errorf("a row dragged onto its own tab produced %+v", got)
	}
}

// sessionIn is a session in one workspace and tab.
func sessionIn(workspace, tab string) core.Session {
	return core.Session{Workspace: workspace, Tab: tab}
}
