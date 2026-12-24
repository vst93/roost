package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// workspaceCreatorFixture records what each plus asked the runtime for.
type workspaceCreatorFixture struct {
	workspaceFixture
	mu         sync.Mutex
	workspaces int
	tabs       int
}

func (f *workspaceCreatorFixture) CreateWorkspace(_ context.Context, from core.Session) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workspaces++
	return "w9:p1", nil
}

func (f *workspaceCreatorFixture) CreateTerminal(_ context.Context, from core.Session) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tabs++
	return "w1:p9", nil
}

// counts is what each plus asked for, read under the lock the creators write under.
// writeConfigFile writes a herdr config and returns its path.
func writeConfigFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *workspaceCreatorFixture) counts() (workspaces, tabs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.workspaces, f.tabs
}

// The list's plus makes a workspace and the terminal's plus makes a tab: they are
// two levels of herdr, and a client that made both create a tab left a person who
// wanted somewhere new to work with a second tab in the workspace they were in.
func TestTheListPlusMakesAWorkspaceAndTheTerminalPlusMakesATab(t *testing.T) {
	fixture := &workspaceCreatorFixture{}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return fixture, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The list's plus: a workspace.
	plus, ok := tt.AccessByRole(ui.RoleButton, S("workspace.new"))
	if !ok {
		t.Fatalf("the list has no new-workspace button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: plus.Bounds.X + plus.Bounds.W/2, Y: plus.Bounds.Y + plus.Bounds.H/2})
	waitForApp(t, a, func() bool { w, tb := fixture.counts(); return w > 0 || tb > 0 })
	if w, tb := fixture.counts(); w != 1 || tb != 0 {
		t.Fatalf("the list's plus made %d workspaces and %d tabs", w, tb)
	}

	// The terminal's plus: a tab.
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt.Frame()
	tabPlus, ok := tt.AccessByRole(ui.RoleButton, S("terminal.new"))
	if !ok {
		t.Fatalf("the terminal has no new-tab button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: tabPlus.Bounds.X + tabPlus.Bounds.W/2, Y: tabPlus.Bounds.Y + tabPlus.Bounds.H/2})
	waitForApp(t, a, func() bool { _, tb := fixture.counts(); return tb > 0 })
	if w, tb := fixture.counts(); tb != 1 || w != 1 {
		t.Fatalf("the terminal's plus made %d workspaces and %d tabs", w, tb)
	}
}

// The list is its panes: one row each, in the runtime's order, whatever workspace or
// tab they live in.
func TestTheListHoldsEveryPaneInTheRuntimesOrder(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	items := a.sidebarItems()
	if len(items) != 2 {
		t.Fatalf("the list has %d rows, want one per pane: %+v", len(items), items)
	}
	// The shell is tab 1 and the agent tab 2, so the shell is first: the list is the
	// runtime's order, not one this window made up.
	if items[0].row.Session.ID != "w1:p1" || items[1].row.Session.ID != "w1:p2" {
		t.Errorf("the rows are %q then %q, want the runtime's order",
			items[0].row.Session.ID, items[1].row.Session.ID)
	}
}

// Grouped by workspace, the workspace is a heading and its panes are the rows under
// it. Grouped by kind, the headings are the two kinds. Neither is a separate list:
// both keep the runtime's order inside every group.
func TestTheHerdrGroupingsAreViewsOfOneList(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)

	a.sidebarNav.grouping = groupWorkspace
	items := a.sidebarItems()
	if len(items) != 3 || !items[0].header || items[0].group.Title != "Roost" {
		t.Fatalf("by workspace: %+v", items)
	}
	if items[1].row.Session.ID != "w1:p1" || items[2].row.Session.ID != "w1:p2" {
		t.Errorf("the workspace's rows are out of the runtime's order: %+v", items[1:])
	}

	a.sidebarNav.grouping = groupPaneType
	items = a.sidebarItems()
	if len(items) != 4 || !items[0].header || items[0].group.Title != S("sidebar.agents") {
		t.Fatalf("by kind: %+v", items)
	}
	if items[2].group.Title != S("sidebar.shells") {
		t.Errorf("the second heading is %q, want the shells", items[2].group.Title)
	}
	// Every pane is still there, once: a grouping is a view, not a filter.
	seen := map[string]int{}
	for _, item := range items {
		if item.row.Session.ID != "" {
			seen[item.row.Session.ID]++
		}
	}
	if len(seen) != 2 {
		t.Errorf("the groupings hold %d panes, want both", len(seen))
	}
}

// A group heading folds, and folding it is not a filter: the rows are still the
// list's, they are just not shown.
func TestAHerdrGroupHeadingFolds(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupWorkspace
	items := a.sidebarItems()
	if len(items) != 3 {
		t.Fatalf("by workspace: %+v", items)
	}
	if a.collapsedWorkspaces == nil {
		a.collapsedWorkspaces = map[workspaceKey]bool{}
	}
	a.collapsedWorkspaces[*items[0].fold] = true
	if got := a.sidebarItems(); len(got) != 1 {
		t.Errorf("a folded group still shows %d rows", len(got)-1)
	}
}

// A herdr row is two lines whatever its config asks for. A config with two rows of
// tokens used to grow the row to three, which pushed every row under it down and left
// the list ragged.
func TestAHerdrRowIsAlwaysTwoLines(t *testing.T) {
	t.Setenv("HERDR_CONFIG_PATH", writeConfigFile(t, `
[sidebar.agents]
rows = [["state_icon", "workspace", "tab", "pane"], ["agent", "terminal_title"]]
`))
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	for _, n := range tt.AccessAll() {
		// The list's rows are the ones under the controls, in the sidebar's own
		// column. The header's buttons are also buttons in that column.
		if n.Role != ui.RoleButton || n.Bounds.X > 340 || n.Bounds.H == 0 || n.Bounds.Y < 140 || n.Name == S("header.settings") {
			continue
		}
		if n.Bounds.H != RowHeight {
			t.Errorf("the row %q is %.1f high, want %.1f", n.Name, n.Bounds.H, RowHeight)
		}
	}
}

// Closing is offered for a live pane and for nothing else: a conversation and a saved
// history file are records of something that already happened, and "close" on one of
// those would be a hide wearing a delete's name.
func TestOnlyALivePaneCanBeClosed(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	pane := core.Session{ID: "w1:p1", Source: "herdr", Runtime: "tui", Workspace: "w1", Tab: "w1:t1"}
	conversation := core.Session{ID: "s1", Source: "demo"}
	if got := a.closable(pane); got != (a.workspaceCreator("herdr") != nil) {
		t.Errorf("a live pane's closability is %v, want it to follow the runtime", got)
	}
	if a.closable(conversation) {
		t.Error("a conversation offers close")
	}
}

// Command+N follows the visible create actions: with a specific herdr pane
// selected it opens another tab beside it; with no selected tab it falls back
// to making a workspace.
func TestNewShortcutCreatesATabWithSelectedPaneAndAWorkspaceOtherwise(t *testing.T) {
	fixture := &workspaceCreatorFixture{}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return fixture, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.hasSel.Set(false)
	a.shortcutNewChat()
	waitForApp(t, a, func() bool { w, _ := fixture.counts(); return w > 0 })
	if w, tb := fixture.counts(); w != 1 || tb != 0 {
		t.Fatalf("with no pane selected the shortcut made %d workspaces and %d tabs", w, tb)
	}
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	a.shortcutNewChat()
	waitForApp(t, a, func() bool { _, tb := fixture.counts(); return tb > 0 })
	if w, tb := fixture.counts(); w != 1 || tb != 1 {
		t.Fatalf("with a pane selected the shortcut made %d workspaces and %d tabs", w, tb)
	}
}
