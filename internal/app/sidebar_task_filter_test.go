package app

import (
	"context"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type taskFilterFixture struct {
	rows []core.Session
}

func (f taskFilterFixture) Caps() core.Cap { return core.CapList | core.CapRead }
func (f taskFilterFixture) Close() error   { return nil }
func (f taskFilterFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f taskFilterFixture) List(context.Context) ([]core.Session, error) {
	return append([]core.Session(nil), f.rows...), nil
}

func taskFilterApp(t *testing.T) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	rows := []core.Session{
		{ID: "mine", Title: "My own session", Agent: "pi", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TerminalID: "t1"},
		// New task workspaces carry herdr's own workspace metadata token even if
		// a person renames the workspace afterwards.
		{ID: "task-token", Title: "Task with metadata", Agent: "pi", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w2", WorkspaceLabel: "renamed workspace", WorkspaceTokens: map[string]string{core.WorkspaceTokenTask: "tk_token"},
			Tab: "w2:t1", TerminalID: "t2"},
		// Workspaces created before the metadata report existed keep the label
		// prefix as the fallback marker.
		{ID: "task-label", Title: "Task with label", Agent: "codex", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w3", WorkspaceLabel: core.TaskWorkspaceLabelPrefix + "tk_label", Tab: "w3:t1", TerminalID: "t3"},
	}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return taskFilterFixture{rows: rows}, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	return a
}

func TestHerdrHidesTaskWorkspacesByDefault(t *testing.T) {
	a := taskFilterApp(t)
	if a.sidebarNav.origin != originPeople {
		t.Fatalf("default herdr origin = %d, want people only", a.sidebarNav.origin)
	}
	ids := rowIDs(a)
	if !hasID(ids, "mine") {
		t.Fatalf("a person's own pane is missing from %v", ids)
	}
	if hasID(ids, "task-token") || hasID(ids, "task-label") {
		t.Fatalf("task workspaces are in the default list: %v", ids)
	}
}

func TestHerdrCanShowOnlyTaskWorkspacesOrEveryPane(t *testing.T) {
	a := taskFilterApp(t)
	a.sidebarNav.origin = originAutomated
	ids := rowIDs(a)
	if !hasID(ids, "task-token") || !hasID(ids, "task-label") {
		t.Fatalf("task workspaces are missing from %v", ids)
	}
	if hasID(ids, "mine") {
		t.Fatalf("a person's own pane is in the task-only list: %v", ids)
	}
	a.sidebarNav.origin = originAll
	ids = rowIDs(a)
	for _, want := range []string{"mine", "task-token", "task-label"} {
		if !hasID(ids, want) {
			t.Fatalf("%s is missing from the unfiltered herdr list %v", want, ids)
		}
	}
}

func TestHerdrTaskFilterIsRemembered(t *testing.T) {
	a := taskFilterApp(t)
	a.sidebarNav.origin = originAutomated
	a.saveSidebarPreferences(true)
	saved := a.settings.Get().Sidebar[sidebarPreferenceKey(inventoryHerdr)]
	if saved.Origin != originAutomated {
		t.Fatalf("stored herdr origin = %d, want %d", saved.Origin, originAutomated)
	}
	b := &App{settings: a.settings}
	b.restoreSidebarPreferences()
	if got := b.inventoryFilters[inventoryHerdr].origin; got != originAutomated {
		t.Fatalf("restored herdr origin = %d, want %d", got, originAutomated)
	}
}
