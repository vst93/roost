package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func sidebarTestApp(t *testing.T) (*App, *tasksOverview) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9"}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	tk := &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true, view: "board",
		spaces: []tasks.Space{{ID: "s1", Name: "alpha"}, {ID: "s2", Name: "beta"}, {ID: "s3", Name: "gamma"}},
		agents: []tasks.Agent{{ID: "a1", Name: "one", Kind: "pi"}, {ID: "a2", Name: "two", Kind: "pi"}},
		host:   &tasks.Host{ID: "h", MaxConcurrency: 2, Active: 3, Queued: 1},
	}
	a.tasks = tk
	a.screen.Set(ScreenTasks)
	return a, tk
}

// The board is the default view and the view switch shows Board before List.
func TestTasksDefaultBoardAndSwitchOrder(t *testing.T) {
	a, tk := sidebarTestApp(t)
	tk.view = ""
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if tk.view != "board" {
		t.Fatalf("default view = %q, want board", tk.view)
	}
	boardBtn, _ := tt.Find(S("tasks.view.board"))
	listBtn, _ := tt.Find(S("tasks.view.list"))
	if boardBtn.X >= listBtn.X {
		t.Fatalf("board should come before list: board=%v list=%v", boardBtn, listBtn)
	}
}

// Cards show the task number followed by the branch and herdr workspace id.
func TestTaskCardShowsBranchAndWorkspaceID(t *testing.T) {
	a, tk := sidebarTestApp(t)
	tk.list = []tasks.Task{{ID: "tk_abcdef123456", Number: 7, Title: "Alpha", State: tasks.StateRunning}}
	tk.queueRuns = map[string]tasks.Run{
		"tk_abcdef123456": {ID: "rn_1", TaskID: "tk_abcdef123456", State: tasks.RunRunning,
			Workspace: tasks.Workspace{Branch: "roost/task-tk_abcdef123456", WorkspaceID: "ws_9f8e7d6c"}},
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{"#7", "roost/task-tk_abcdef123456", "ws_9f8e7d6c"} {
		if !tt.HasText(want) {
			t.Fatalf("card footer missing %q; texts = %q", want, tt.Texts())
		}
	}
}

// Spaces and bots fold away and remember it.
func TestTasksSidebarSectionsCollapse(t *testing.T) {
	a, _ := sidebarTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.spaces.title")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().TasksSpacesCollapsed || tt.HasText("beta") {
		t.Fatalf("spaces did not collapse: texts=%q", tt.Texts())
	}
	if !tt.HasText("one · pi") {
		t.Fatal("collapsing spaces hid the bots")
	}
	if err := tt.Click(S("tasks.agents.title")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().TasksAgentsCollapsed || tt.HasText("one · pi") {
		t.Fatalf("bots did not collapse: texts=%q", tt.Texts())
	}
}

// Dragging a space or bot row reorders it and saves the order.
func TestTasksSidebarDragReordersSpacesAndBots(t *testing.T) {
	a, _ := sidebarTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	drag := func(from, to string) {
		t.Helper()
		p0, ok := tt.Find(from)
		if !ok {
			t.Fatalf("missing %q", from)
		}
		p1, ok := tt.Find(to)
		if !ok {
			t.Fatalf("missing %q", to)
		}
		start := ui.Point{X: p0.X + p0.W/2, Y: p0.Y + p0.H/2}
		end := ui.Point{X: p1.X + p1.W/2, Y: p1.Y + p1.H/4}
		tt.Press(start, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: start.X + 10, Y: start.Y - 10})
		tt.Frame()
		tt.MoveTo(end)
		tt.Frame()
		tt.Release(end)
		tt.Frame()
	}
	drag("gamma", "alpha")
	if got := a.settings.Get().TasksSpaceOrder; len(got) != 3 || got[0] != "s3" {
		t.Fatalf("space order = %v, want gamma first", got)
	}
	drag("two · pi", "one · pi")
	if got := a.settings.Get().TasksAgentOrder; len(got) != 2 || got[0] != "a2" {
		t.Fatalf("agent order = %v, want two first", got)
	}
}

// The bottom status shows the running count without a misleading limit and
// drops the scheduler-active line.
func TestTasksSidebarRunningStatus(t *testing.T) {
	a, _ := sidebarTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("3") || tt.HasText("3/2") {
		t.Fatalf("running count wrong; texts=%q", tt.Texts())
	}
	if tt.HasText(S("tasks.host.active")) {
		t.Fatalf("scheduler active line still shown: %q", tt.Texts())
	}
}
