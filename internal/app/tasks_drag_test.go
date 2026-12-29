package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// Dragging a board card onto another stage posts the move, and a stage that
// cannot be reached straight away is refused with a hint instead.
func TestTaskDragMovesAndRefuses(t *testing.T) {
	list := []tasks.Task{
		{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "Backlog one", State: tasks.StateBacklog, Revision: 1},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	tk := list[0]

	// Pretend the board painted its columns: the queued column sits right of
	// the backlog one and the done column further right.
	a.taskDropRect = map[tasks.State]ui.Rect{
		tasks.StateBacklog: {X: 0, Y: 0, W: 200, H: 400},
		tasks.StateQueued:  {X: 220, Y: 0, W: 200, H: 400},
		tasks.StateDone:    {X: 440, Y: 0, W: 200, H: 400},
	}
	ev := func(kind ui.PointerEventKind, x, y float32) ui.PointerEvent {
		return ui.PointerEvent{Kind: kind, Button: 0, Window: ui.Point{X: x, Y: y}}
	}
	ptr := a.taskDragPointer(a.tasks, tk)

	// An illegal drop: backlog straight to done shows the hint and posts nothing.
	ptr(ev(ui.PointerPress, 100, 50))
	ptr(ev(ui.PointerMove, 520, 60))
	ptr(ev(ui.PointerRelease, 520, 60))
	if a.taskDragHint == "" {
		t.Fatalf("illegal drop left no hint")
	}
	if len(calls()) != 0 {
		t.Fatalf("illegal drop posted %v", calls())
	}

	// A legal drop: backlog onto queued posts the move.
	ptr(ev(ui.PointerPress, 100, 50))
	ptr(ev(ui.PointerMove, 300, 60))
	ptr(ev(ui.PointerRelease, 300, 60))
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	if got := calls()[0]; got != `POST /v1/tasks/tb1/move {"state":"queued"}` {
		t.Fatalf("move call = %s", got)
	}
}

// The detail drawer width is clamped, saved and read back from the settings.
func TestTaskDrawerWidthPersists(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	if a.settings == nil {
		t.Skip("no settings store")
	}
	a.tasksDrawerW = 500
	a.saveTasksDrawerWidth()
	a.tasksDrawerW = 0
	if got := a.tasksDrawerWidth(); got != 500 {
		t.Fatalf("drawer width = %v, want 500", got)
	}
	if got := a.settings.Get().TasksDrawerWidth; got != 500 {
		t.Fatalf("saved drawer width = %v, want 500", got)
	}
	a.tasksDrawerW = 100000
	if got := a.tasksDrawerWidth(); got != tasksDrawerMax {
		t.Fatalf("drawer width = %v, want clamp %v", got, tasksDrawerMax)
	}
}

// Opening the conversation of a finished task whose session is gone lands in
// the history inventory instead of leaving the person on a dead hint.
func TestOpenClosedTaskSessionFallsBackToHistory(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	tk := tasks.Task{ID: "t1", SpaceID: "sp1", Title: "done work", State: tasks.StateDone}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "sp1", loaded: true, view: "board",
		task: tk.ID, detail: &tk,
		runs: []tasks.Run{{ID: "r1", TaskID: tk.ID, State: tasks.RunDone, Workspace: tasks.Workspace{WorkspaceID: "ws_gone"}}},
	}
	a.screen.Set(ScreenTasks)
	a.openTaskSession(a.tasks)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.open && a.screen.Peek() == ScreenChat
	})
}
