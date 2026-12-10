package app

import (
	"context"
	"testing"

	"github.com/vst93/roost/internal/adapter"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// workspaceCreatorFixture records what each plus asked the runtime for.
type workspaceCreatorFixture struct {
	workspaceFixture
	workspaces int
	tabs       int
}

func (f *workspaceCreatorFixture) CreateWorkspace(_ context.Context, from core.Session) (string, error) {
	f.workspaces++
	return "w9:p1", nil
}

func (f *workspaceCreatorFixture) CreateTerminal(_ context.Context, from core.Session) (string, error) {
	f.tabs++
	return "w1:p9", nil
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
	tt.ClickAt(plus.Bounds.X+plus.Bounds.W/2, plus.Bounds.Y+plus.Bounds.H/2)
	tt.Frame()
	if fixture.workspaces != 1 || fixture.tabs != 0 {
		t.Fatalf("the list's plus made %d workspaces and %d tabs", fixture.workspaces, fixture.tabs)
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
	tt.ClickAt(tabPlus.Bounds.X+tabPlus.Bounds.W/2, tabPlus.Bounds.Y+tabPlus.Bounds.H/2)
	tt.Frame()
	if fixture.tabs != 1 || fixture.workspaces != 1 {
		t.Fatalf("the terminal's plus made %d workspaces and %d tabs", fixture.workspaces, fixture.tabs)
	}
}

// The list holds workspaces, one row each, and the panes of a workspace are the tab
// strip rather than rows of the list.
func TestTheListHoldsOneRowPerWorkspace(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	items := a.sidebarItems()
	if len(items) != 1 {
		t.Fatalf("the list has %d rows, want one per workspace: %+v", len(items), items)
	}
	if items[0].wsRow == nil || items[0].wsRow.key.id != "w1" {
		t.Fatalf("the row is not the workspace: %+v", items[0])
	}
	if len(items[0].wsRow.rows) != 2 {
		t.Errorf("the workspace holds %d panes, want 2", len(items[0].wsRow.rows))
	}
	// And no row of it is a pane.
	for _, item := range items {
		if item.row.Session.ID != "" {
			t.Errorf("the pane %q is a row of the list", item.row.Session.ID)
		}
	}
}

// The tab strip is where a workspace's tabs are chosen, and it is only there when
// there is a choice to make.
func TestTheTabStripSwitchesTabs(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	// Both tabs of the workspace are in the strip, and the one a person is in is
	// the selected one.
	tabOf := func(name string) (ui.AccessInfo, bool) {
		for _, n := range tt.AccessAll() {
			if n.Name == S("sidebar.tab")+": "+name {
				return n, true
			}
		}
		return ui.AccessInfo{}, false
	}
	shell, ok := tabOf("Shell")
	if !ok {
		t.Fatalf("the strip has no Shell tab: %v", tt.Texts())
	}
	// The tab a person is in is the chosen one, and the role is a tab's, so
	// assistive technology says so rather than leaving it to a colour.
	if !shell.Selected {
		t.Error("the tab the person is in is not the selected one")
	}
	agent, ok := tabOf("Agent")
	if !ok {
		t.Fatalf("the strip has no Agent tab: %v", tt.Texts())
	}
	tt.ClickAt(agent.Bounds.X+agent.Bounds.W/2, agent.Bounds.Y+agent.Bounds.H/2)
	waitLoad(t, a)
	tt.Frame()
	if a.selected.ID != "w1:p2" {
		t.Errorf("the strip opened %q, want the Agent tab's pane", a.selected.ID)
	}
}
