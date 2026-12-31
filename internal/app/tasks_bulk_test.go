package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// A board column's batch button starts selection for that column: select all
// checks every task in it, and deleting asks once then deletes each checked
// task before clearing selection mode.
func TestTaskBulkSelectAllAndDeleteFromBoard(t *testing.T) {
	list := []tasks.Task{
		{ID: "td1", SpaceID: "sp1", Number: 1, Title: "Done one", State: tasks.StateDone},
		{ID: "td2", SpaceID: "sp1", Number: 2, Title: "Done two", State: tasks.StateDone},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2
	})

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	batch, ok := tt.AccessByRole(ui.RoleButton, S("tasks.bulk.button"))
	if !ok {
		t.Fatalf("board batch button missing; texts = %q", tt.Texts())
	}
	tt.ClickAt(batch.Bounds.Center())
	tt.Frame()
	if a.tasks.bulkGroup != taskBulkColumnKey("done") {
		t.Fatalf("bulk group = %q, want done column", a.tasks.bulkGroup)
	}
	one, ok := tt.AccessByRole(ui.RoleCheckBox, fmt.Sprintf(S("tasks.bulk.selectTask"), "Done one"))
	if !ok {
		t.Fatalf("card checkbox missing; texts = %q", tt.Texts())
	}
	tt.ClickAt(one.Bounds.Center())
	tt.Frame()
	if len(a.tasks.bulkSel) != 1 || !a.tasks.bulkSel["td1"] {
		t.Fatalf("checkbox click checked %v, want only td1", a.tasks.bulkSel)
	}
	all, ok := tt.AccessByRole(ui.RoleCheckBox, S("tasks.bulk.selectAll"))
	if !ok {
		t.Fatalf("select-all checkbox missing; texts = %q", tt.Texts())
	}
	tt.ClickAt(all.Bounds.Center())
	tt.Frame()
	if len(a.tasks.bulkSel) != 2 || !a.tasks.bulkSel["td1"] || !a.tasks.bulkSel["td2"] {
		t.Fatalf("select all checked %v, want both done tasks", a.tasks.bulkSel)
	}

	// Clicking a selected card toggles it off without opening the detail.
	card, ok := tt.Find("Done one")
	if !ok {
		t.Fatal("done card missing")
	}
	tt.ClickAt(card.Center())
	tt.Frame()
	if a.tasks.bulkSel["td1"] || !a.tasks.bulkSel["td2"] || a.tasks.task != "" {
		t.Fatalf("card click did not toggle selection in place: sel=%v task=%q", a.tasks.bulkSel, a.tasks.task)
	}
	// Select all again fills the gap; a second press clears everything.
	all, _ = tt.AccessByRole(ui.RoleCheckBox, S("tasks.bulk.selectAll"))
	tt.ClickAt(all.Bounds.Center())
	tt.Frame()
	if len(a.tasks.bulkSel) != 2 {
		t.Fatalf("select all again checked %v", a.tasks.bulkSel)
	}

	if err := tt.Click(S("tasks.bulk.actions")); err != nil {
		t.Fatalf("batch actions button missing: %v; texts = %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click(fmt.Sprintf(S("tasks.bulk.delete"), 2)); err != nil {
		t.Fatalf("delete menu missing: %v; texts = %q", err, tt.Texts())
	}
	tt.Frame()
	if !a.confirm.open {
		t.Fatal("batch delete did not ask for confirmation")
	}
	if err := tt.Click(S("tasks.bulk.deleteAction")); err != nil {
		t.Fatalf("confirm delete action missing: %v; texts = %q", err, tt.Texts())
	}
	waitForApp(t, a, func() bool {
		got := calls()
		return len(got) == 2 && !a.tasks.busy && len(a.tasks.list) == 0
	})
	for i, want := range []string{"DELETE /v1/tasks/td1", "DELETE /v1/tasks/td2"} {
		if got := calls()[i]; !strings.HasPrefix(got, want) {
			t.Fatalf("delete call %d = %q, want prefix %q", i, got, want)
		}
	}
	if a.tasks.bulkGroup != "" || len(a.tasks.bulkSel) != 0 {
		t.Fatalf("batch selection was not cleared after delete: %q %v", a.tasks.bulkGroup, a.tasks.bulkSel)
	}
}

// In the grouped list each state heading has its own batch button, and a
// selected group can move every checked task to another state in one run.
func TestTaskBulkMoveFromListGroup(t *testing.T) {
	list := []tasks.Task{
		{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "Backlog one", State: tasks.StateBacklog},
		{ID: "tb2", SpaceID: "sp1", Number: 2, Title: "Backlog two", State: tasks.StateBacklog},
		{ID: "tr1", SpaceID: "sp1", Number: 3, Title: "Running one", State: tasks.StateRunning},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 3
	})

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var backlogBatch ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == S("tasks.bulk.button") && n.Bounds.W > 0 {
			if backlogBatch.W == 0 || n.Bounds.Y < backlogBatch.Y {
				backlogBatch = n.Bounds
			}
		}
	}
	if backlogBatch.W <= 0 {
		t.Fatalf("backlog group batch button missing; texts = %q", tt.Texts())
	}
	tt.ClickAt(backlogBatch.Center())
	tt.Frame()
	if a.tasks.bulkGroup != taskBulkStateKey(tasks.StateBacklog) {
		t.Fatalf("bulk group = %q, want backlog state", a.tasks.bulkGroup)
	}
	all, ok := tt.AccessByRole(ui.RoleCheckBox, S("tasks.bulk.selectAll"))
	if !ok {
		t.Fatalf("select-all missing in backlog group; texts = %q", tt.Texts())
	}
	tt.ClickAt(all.Bounds.Center())
	tt.Frame()
	if len(a.tasks.bulkSel) != 2 {
		t.Fatalf("selected %v, want the two backlog tasks only", a.tasks.bulkSel)
	}
	if err := tt.Click(S("tasks.bulk.actions")); err != nil {
		t.Fatalf("batch actions missing: %v; texts = %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click(S("tasks.card.move.queued")); err != nil {
		t.Fatalf("move to queue item missing: %v; texts = %q", err, tt.Texts())
	}
	waitForApp(t, a, func() bool {
		got := calls()
		return len(got) == 2 && !a.tasks.busy
	})
	for i, want := range []string{
		`POST /v1/tasks/tb1/move {"state":"queued"}`,
		`POST /v1/tasks/tb2/move {"state":"queued"}`,
	} {
		if got := calls()[i]; got != want {
			t.Fatalf("move call %d = %q, want %q", i, got, want)
		}
	}
	if a.tasks.bulkGroup != "" || len(a.tasks.bulkSel) != 0 {
		t.Fatalf("selection survived a successful move: %q %v", a.tasks.bulkGroup, a.tasks.bulkSel)
	}
}

// A phone's grouped list exposes the same batch controls, so selecting a whole
// canceled group and deleting it works with touch-sized controls.
func TestPhoneTaskBulkSelectAndDelete(t *testing.T) {
	list := []tasks.Task{
		{ID: "tc1", SpaceID: "sp1", Number: 1, Title: "Canceled one", State: tasks.StateCanceled},
		{ID: "tc2", SpaceID: "sp1", Number: 2, Title: "Canceled two", State: tasks.StateCanceled},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2
	})
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	batch, ok := tt.AccessByRole(ui.RoleButton, S("tasks.bulk.button"))
	if !ok || batch.Bounds.H < phoneTasksControlH-1 {
		t.Fatalf("phone batch button missing or too small: %+v (%v)", batch.Bounds, ok)
	}
	tt.ClickAt(batch.Bounds.Center())
	tt.Frame()
	all, ok := tt.AccessByRole(ui.RoleCheckBox, S("tasks.bulk.selectAll"))
	if !ok || all.Bounds.H < TouchTarget {
		t.Fatalf("phone select-all missing or too small: %+v (%v)", all.Bounds, ok)
	}
	tt.ClickAt(all.Bounds.Center())
	tt.Frame()
	if len(a.tasks.bulkSel) != 2 {
		t.Fatalf("phone select all checked %v", a.tasks.bulkSel)
	}
	actions, ok := tt.AccessByRole(ui.RoleButton, S("tasks.bulk.actions"))
	if !ok || actions.Bounds.H < TouchTarget {
		t.Fatalf("phone batch actions missing or too small: %+v (%v)", actions.Bounds, ok)
	}
	tt.ClickAt(actions.Bounds.Center())
	tt.Frame()
	if err := tt.Click(fmt.Sprintf(S("tasks.bulk.delete"), 2)); err != nil {
		t.Fatalf("phone delete item missing: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.bulk.deleteAction")); err != nil {
		t.Fatalf("phone delete confirm missing: %v", err)
	}
	waitForApp(t, a, func() bool {
		got := calls()
		return len(got) == 2 && !a.tasks.busy && len(a.tasks.list) == 0
	})
}

// Selection mode belongs to the group and the view it was opened in: changing
// filter, space, sort or view drops it.
func TestTaskBulkSelectionResetsOnViewChanges(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "sp1", loaded: true, view: "board",
		list: []tasks.Task{{ID: "td1", SpaceID: "sp1", State: tasks.StateDone}},
	}
	a.taskBulkStart(a.tasks, taskBulkColumnKey("done"))
	a.taskBulkToggle(a.tasks, "td1")
	if len(a.tasks.bulkSel) != 1 {
		t.Fatal("setup did not select a task")
	}
	a.selectTasksView("list")
	if a.tasks.bulkGroup != "" || len(a.tasks.bulkSel) != 0 {
		t.Fatalf("view change kept selection: %q %v", a.tasks.bulkGroup, a.tasks.bulkSel)
	}
	a.taskBulkStart(a.tasks, taskBulkColumnKey("done"))
	// A poll removing the task prunes its checked id.
	a.tasks.list = nil
	a.tasks.taskBulkPrune()
	if a.tasks.bulkGroup != taskBulkColumnKey("done") || len(a.tasks.bulkSel) != 0 {
		t.Fatalf("stale selection was not pruned: %q %v", a.tasks.bulkGroup, a.tasks.bulkSel)
	}
}
