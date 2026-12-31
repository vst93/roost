package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// The desktop sort trigger is a pill like the filter chips beside it: same
// height and row, not a separate text-shaped control next to search.
func TestTaskSortTriggerMatchesFilterChips(t *testing.T) {
	list := []tasks.Task{
		{ID: "t1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateBacklog, Revision: 1},
		{ID: "t2", SpaceID: "sp1", Number: 2, Title: "Two", State: tasks.StateDone, Revision: 1},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2 })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	chip, ok := tt.AccessByRole(ui.RoleButton, S("tasks.all")+" 2")
	if !ok {
		t.Fatalf("filter chip missing; texts = %q", tt.Texts())
	}
	sortBtn, ok := tt.AccessNamed(S("tasks.sort.menu"))
	if !ok {
		t.Fatalf("sort button missing; texts = %q", tt.Texts())
	}
	if chip.Bounds.H <= 0 || abs32(chip.Bounds.H-sortBtn.Bounds.H) > 0.5 {
		t.Fatalf("sort button height = %g, filter chip height = %g", sortBtn.Bounds.H, chip.Bounds.H)
	}
	if sortBtn.Bounds.Y < chip.Bounds.Y-1 || sortBtn.Bounds.Y+sortBtn.Bounds.H > chip.Bounds.Y+chip.Bounds.H+1 {
		t.Fatalf("sort button %+v is not on the filter chips row %+v", sortBtn.Bounds, chip.Bounds)
	}
	if !tt.HasText(S("tasks.sort")) {
		t.Fatalf("sort button has no visible word; texts = %q", tt.Texts())
	}
}

// On a phone the filter, sort and board-display keys are worded pill buttons
// of one size on one row, including the search field's row height.
func TestPhoneTaskToolbarButtonsShareOneForm(t *testing.T) {
	list := []tasks.Task{
		{ID: "t1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateQueued, Revision: 1},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()

	search, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.search"))
	if !ok {
		t.Fatal("phone search field missing")
	}
	var first ui.Rect
	for i, name := range []string{S("tasks.filter"), S("tasks.sort.menu"), S("tasks.board.columns")} {
		var btn ui.AccessInfo
		var ok bool
		if name == S("tasks.sort.menu") {
			btn, ok = tt.AccessNamed(name)
		} else {
			btn, ok = tt.AccessByRole(ui.RoleButton, name)
		}
		if !ok {
			t.Fatalf("phone toolbar button %q missing; texts = %q", name, tt.Texts())
		}
		if abs32(btn.Bounds.H-search.Bounds.H) > 1 {
			t.Fatalf("%q height = %g, search height = %g", name, btn.Bounds.H, search.Bounds.H)
		}
		if i == 0 {
			first = btn.Bounds
		} else {
			if abs32(btn.Bounds.Y-first.Y) > 0.5 {
				t.Fatalf("%q is on another row: %+v vs %+v", name, btn.Bounds, first)
			}
			if btn.Bounds.X < first.X {
				t.Fatalf("%q is out of order: %+v", name, btn.Bounds)
			}
		}
		if btn.Bounds.X < 0 || btn.Bounds.X+btn.Bounds.W > 390 {
			t.Fatalf("%q is outside the phone width: %+v", name, btn.Bounds)
		}
	}
	for _, text := range []string{S("tasks.filter"), S("tasks.sort"), S("tasks.board.columnsShort")} {
		if !tt.HasText(text) {
			t.Fatalf("phone toolbar button word %q is not visible; texts = %q", text, tt.Texts())
		}
	}
}

// Phone rows keep their buttons one height: the detail header and its actions,
// the queue row controls, the inbox ack keys and the home top bar.
func TestPhoneTaskButtonsKeepRowHeightsUniform(t *testing.T) {
	t.Run("detail header and actions", func(t *testing.T) {
		a := detailTestApp(t, tasks.StateReview, []tasks.Run{{
			ID: "r1", TaskID: "t1", Seq: 1, State: tasks.RunDone,
			Workspace: tasks.Workspace{WorkspaceID: "w1"},
			Delivery:  tasks.Delivery{CandidateSHA: "abc123"},
		}}, []tasks.Event{{Seq: 1, Kind: "task.created", Payload: map[string]any{"title": "Review me"}}})
		a.platform = "ios"
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		header := map[string]ui.Rect{}
		for _, name := range []string{S("tasks.back"), S("tasks.state.menu"), S("tasks.phone.actions")} {
			n, ok := tt.AccessByRole(ui.RoleButton, name)
			if !ok {
				t.Fatalf("detail header button %q missing; texts = %q", name, tt.Texts())
			}
			header[name] = n.Bounds
			if abs32(n.Bounds.H-TouchTarget) > 0.5 {
				t.Fatalf("detail header button %q height = %g, want %g", name, n.Bounds.H, TouchTarget)
			}
		}
		actions := []string{S("tasks.action.accept"), S("tasks.action.merge"), S("tasks.action.openSession"), S("tasks.next.cancel")}
		for i, name := range actions {
			n, ok := tt.AccessByRole(ui.RoleButton, name)
			if !ok {
				t.Fatalf("detail action %q missing; texts = %q", name, tt.Texts())
			}
			if abs32(n.Bounds.H-TouchTarget) > 0.5 {
				t.Fatalf("detail action %q height = %g, want %g", name, n.Bounds.H, TouchTarget)
			}
			if i > 0 && n.Bounds.H <= 0 {
				t.Fatalf("detail action %q is not visible", name)
			}
			if !tt.HasText(name) {
				t.Fatalf("detail action %q has no visible word; texts = %q", name, tt.Texts())
			}
		}
	})

	t.Run("queue actions", func(t *testing.T) {
		list := []tasks.Task{{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 1, Title: "Alpha", State: tasks.StateQueued, Revision: 1}}
		svc, _, _ := cardMenuMockServer(t, list)
		a := newTasksMockApp(t, svc, "queue")
		a.platform = "ios"
		a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo", Concurrency: 2}}
		a.refreshTasks()
		waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		for _, name := range []string{S("tasks.queue.moveUp"), S("tasks.queue.moveDown"), S("tasks.queue.runNow")} {
			n, ok := tt.AccessByRole(ui.RoleButton, name)
			if !ok {
				t.Fatalf("queue action %q missing; texts = %q", name, tt.Texts())
			}
			if abs32(n.Bounds.H-TouchTarget) > 0.5 {
				t.Fatalf("queue action %q height = %g, want %g", name, n.Bounds.H, TouchTarget)
			}
			if !tt.HasText(name) {
				t.Fatalf("queue action %q has no visible word; texts = %q", name, tt.Texts())
			}
		}
	})

	t.Run("home top bar", func(t *testing.T) {
		list := []tasks.Task{{ID: "t1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateQueued, Revision: 1}}
		svc, _, _ := cardMenuMockServer(t, list)
		a := newTasksMockApp(t, svc, "list")
		a.platform = "ios"
		a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
		a.refreshTasks()
		waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		var first float32
		for i, name := range []string{S("tasks.phone.spaceSwitch"), S("tasks.host.pause"), S("tasks.new")} {
			var n ui.AccessInfo
			var ok bool
			if name == S("tasks.phone.spaceSwitch") {
				n, ok = tt.AccessNamed(name)
			} else {
				n, ok = tt.AccessByRole(ui.RoleButton, name)
			}
			if !ok {
				t.Fatalf("top bar button %q missing; texts = %q", name, tt.Texts())
			}
			if i == 0 {
				first = n.Bounds.H
			} else if abs32(n.Bounds.H-first) > 0.5 {
				t.Fatalf("top bar button %q height = %g, want %g", name, n.Bounds.H, first)
			}
		}
		if !tt.HasText(S("tasks.newShort")) {
			t.Fatalf("top bar New key has no visible word; texts = %q", tt.Texts())
		}
	})
}
