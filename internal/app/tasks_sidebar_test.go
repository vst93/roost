package app

import (
	"fmt"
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
		host:   &tasks.Host{ID: "h", Active: 3, Queued: 1},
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

// The desktop window has no separate top bar: the Tasks breadcrumb shares the
// main header row, with the view switch followed by refresh and close.
func TestTasksHeaderActionsShareTheViewRow(t *testing.T) {
	a, _ := sidebarTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	title, ok := tt.Find(S("tasks.title"))
	if !ok || title.Y > 80 {
		t.Fatalf("tasks title missing or pushed down: %+v ok=%v", title, ok)
	}
	board, ok := tt.Find(S("tasks.view.board"))
	if !ok {
		t.Fatal("board switch missing")
	}
	list, ok := tt.Find(S("tasks.view.list"))
	if !ok {
		t.Fatal("list switch missing")
	}
	refresh, ok := tt.AccessNamed(S("tasks.refresh"))
	if !ok {
		t.Fatal("refresh button missing")
	}
	closeInfo, ok := tt.AccessNamed(S("tasks.close"))
	if !ok {
		t.Fatal("close button missing")
	}
	if refresh.Bounds.X < list.X+list.W || closeInfo.Bounds.X < refresh.Bounds.X+refresh.Bounds.W {
		t.Fatalf("actions not after the view switch: list=%+v refresh=%+v close=%+v", list, refresh.Bounds, closeInfo.Bounds)
	}
	centerY := func(r ui.Rect) float32 { return r.Y + r.H/2 }
	if d := abs32(centerY(refresh.Bounds) - centerY(board)); d > 4 {
		t.Fatalf("refresh is %.0f points off the view row", d)
	}
	if d := abs32(centerY(closeInfo.Bounds) - centerY(board)); d > 4 {
		t.Fatalf("close is %.0f points off the view row", d)
	}
}

// Cards show the task number and its short id, not the full branch or
// worktree path.
func TestTaskCardShowsTaskID(t *testing.T) {
	a, tk := sidebarTestApp(t)
	tk.list = []tasks.Task{{ID: "tk_abcdef123456", Number: 7, Title: "Alpha", State: tasks.StateRunning}}
	tk.queueRuns = map[string]tasks.Run{
		"tk_abcdef123456": {ID: "rn_1", TaskID: "tk_abcdef123456", State: tasks.RunRunning,
			Workspace: tasks.Workspace{Branch: "roost/task-tk_abcdef123456", WorkspaceID: "ws_9f8e7d6c"}},
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{"#7", "tk_abcdef123456"} {
		if !tt.HasText(want) {
			t.Fatalf("card footer missing %q; texts = %q", want, tt.Texts())
		}
	}
	for _, banned := range []string{"roost/task-tk_abcdef123456", "ws_9f8e7d6c"} {
		if tt.HasText(banned) {
			t.Fatalf("card footer still shows %q; texts = %q", banned, tt.Texts())
		}
	}
}

// A space with running tasks carries a quiet accent text count; idle spaces
// show none, and the count clears when its last task stops.
func TestTasksSidebarShowsRunningSpaceBadge(t *testing.T) {
	a, tk := sidebarTestApp(t)
	tk.spaces[0].Running = 41
	tk.spaces[2].Running = 42
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, n := range []int{41, 42} {
		label := fmt.Sprintf(S("tasks.spaces.running"), n)
		if _, ok := tt.AccessNamed(label); !ok {
			t.Fatalf("missing running badge %q; texts = %q", label, tt.Texts())
		}
		if r, ok := tt.Find(label); !ok || r.W < 1 {
			t.Fatalf("running count %q not visible", label)
		}
	}
	if _, ok := tt.AccessNamed(fmt.Sprintf(S("tasks.spaces.running"), 0)); ok {
		t.Fatal("idle space showed a running badge")
	}
	if !tk.hasActiveWork() {
		t.Fatal("running space should keep the panel polling")
	}
	tk.spaces[0].Running = 0
	tk.spaces[2].Running = 0
	a.refresh()
	tt.Frame()
	for _, n := range []int{41, 42} {
		label := fmt.Sprintf(S("tasks.spaces.running"), n)
		if _, ok := tt.AccessNamed(label); ok {
			t.Fatalf("stale running badge %q remained", label)
		}
	}
	if tk.hasActiveWork() {
		t.Fatal("idle spaces should stop polling")
	}
}

// The server list is separated from the Inbox and Queue views: the servers
// section carries its own caption, and the view block starts clearly below it.
func TestTasksSidebarSeparatesServersAndViews(t *testing.T) {
	a, _ := sidebarTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	servers, ok := tt.Find(S("tasks.servers.title"))
	if !ok || servers.W <= 0 {
		t.Fatalf("server caption missing: %+v, texts = %q", servers, tt.Texts())
	}
	box, ok := tt.Find("Box")
	if !ok || servers.Y > box.Y {
		t.Fatalf("server caption is not above its rows: caption=%+v row=%+v", servers, box)
	}
	inbox, ok := tt.Find(S("tasks.view.inbox"))
	if !ok {
		t.Fatalf("inbox row missing; texts = %q", tt.Texts())
	}
	if got := inbox.Y - (box.Y + box.H); got < Space12+Space4 {
		t.Fatalf("view block is %.0f points below the server row, want a full section gap", got)
	}
	queue, ok := tt.Find(S("tasks.view.queue"))
	if !ok || queue.Y < inbox.Y+inbox.H {
		t.Fatalf("queue row is not below inbox: inbox=%+v queue=%+v", inbox, queue)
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

// Dragging a space row lifts it with the pointer and slides the rows it
// crosses, the same treatment as the homepage sidebar.
func TestTasksSidebarDragFollowsPointerAndOpensSlot(t *testing.T) {
	a, _ := sidebarTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	startBounds, _ := tt.Find("gamma")
	start := startBounds.Center()
	tt.Press(start, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: start.X, Y: start.Y - 12})
	if !a.taskSideDrag.active {
		t.Fatal("moving past the slop did not lift the row")
	}
	if abs32(a.taskSideDrag.dragY-(-12)) > 1 {
		t.Fatalf("lifted row is at %g, want to follow the pointer to -12", a.taskSideDrag.dragY)
	}
	moved, _ := tt.Find("gamma")
	if abs32((moved.Y-startBounds.Y)-(-12)) > 1.5 {
		t.Fatalf("row moved %g on screen, want -12", moved.Y-startBounds.Y)
	}
	alpha, _ := tt.Find("alpha")
	tt.MoveTo(ui.Point{X: start.X, Y: alpha.Y + alpha.H/4})
	if a.taskSideDrag.to != 0 {
		t.Fatalf("dragged row target = %d, want 0", a.taskSideDrag.to)
	}
	if a.taskSideDrag.rowShifts["s1"] <= 0 || a.taskSideDrag.rowShifts["s2"] <= 0 {
		t.Fatalf("rows below the dragged row did not make room: %v", a.taskSideDrag.rowShifts)
	}
	tt.ReleaseButton(ui.Point{X: start.X, Y: alpha.Y + alpha.H/4}, 0)
	tt.Frame()
	if got := a.settings.Get().TasksSpaceOrder; len(got) != 3 || got[0] != "s3" {
		t.Fatalf("space order = %v, want gamma first", got)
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
