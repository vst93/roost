package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/tasks"
)

func detailTestApp(t *testing.T, state tasks.State, runs []tasks.Run, events []tasks.Event) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.localTasks = &localTasks{base: "http://127.0.0.1:1", token: "t"}
	a.taskCaps = map[core.SourceID]taskCap{"local": {Checked: true, OK: true, Hostname: "box"}}
	tk := tasks.Task{ID: "t1", SpaceID: "sp1", Number: 12, Title: "Fix the space switcher", State: state, Revision: 1}
	a.tasks = &tasksOverview{
		open: true, env: "local", space: "sp1", loaded: true, view: "board",
		spaces: []tasks.Space{{ID: "sp1", Name: "Roost", TargetBranch: "main", Agent: "pi"}},
		list:   []tasks.Task{tk},
		host:   &tasks.Host{ID: "h1", MaxConcurrency: 2, Active: 0},
		task:   tk.ID, detail: &tk,
		runs:   runs, events: events,
	}
	a.screen.Set(ScreenTasks)
	return a
}

// The drawer opens at half the tasks page and drags wider when its handle is
// pulled left: the drag must keep hold of the handle, which is only true if a
// width change does not rebuild it.
func TestTaskDrawerDragsWiderFromTheHandle(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if got, want := a.tasksDrawerWidth(), a.tasksDrawerDefaultWidth(); got != want {
		t.Fatalf("default drawer width = %.0f, want half the page %.0f", got, want)
	}
	if want := float32(1240 * 0.9 * 0.5); a.tasksDrawerDefaultWidth() != want {
		t.Fatalf("half-page default = %.0f, want %.0f", a.tasksDrawerDefaultWidth(), want)
	}
	r, ok := tt.Find(S("tasks.drawer.resizeHandle"))
	if !ok {
		t.Fatal("no drawer handle to grab")
	}
	start := a.tasksDrawerWidth()
	from := r.Center()
	tt.PressButton(from, 0, 1)
	tt.MoveTo(ui.Point{X: from.X - 60, Y: from.Y})
	tt.MoveTo(ui.Point{X: from.X - 140, Y: from.Y})
	tt.ReleaseButton(ui.Point{X: from.X - 140, Y: from.Y}, 0)
	if got := a.tasksDrawerWidth(); got < start+120 {
		t.Fatalf("drawer width after dragging left = %.0f, want about %.0f", got, start+140)
	}
	// Dragging right narrows it again.
	r, _ = tt.Find(S("tasks.drawer.resizeHandle"))
	from = r.Center()
	wide := a.tasksDrawerWidth()
	tt.PressButton(from, 0, 1)
	tt.MoveTo(ui.Point{X: from.X + 100, Y: from.Y})
	tt.ReleaseButton(ui.Point{X: from.X + 100, Y: from.Y}, 0)
	if got := a.tasksDrawerWidth(); got > wide-80 {
		t.Fatalf("drawer width after dragging right = %.0f, want about %.0f", got, wide-100)
	}
}

// Clicking the page behind the floating tasks window closes it.
func TestTasksWindowBackdropClickCloses(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, nil, nil)
	a.tasks.task = ""
	a.tasks.detail = nil
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The panel is 90% of the window, so (6, 6) is the backdrop.
	tt.ClickAt(ui.Point{X: 6, Y: 6})
	if a.tasks.open {
		t.Fatal("clicking the backdrop left the tasks window open")
	}
}

// Clicking the list behind the detail drawer closes the drawer.
func TestTaskDetailBackdropClickCloses(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// Left of the drawer inside the panel: the list behind it.
	tt.ClickAt(ui.Point{X: 300, Y: 400})
	if a.tasks.task != "" {
		t.Fatalf("clicking behind the drawer left task %q open", a.tasks.task)
	}
	if !a.tasks.open {
		t.Fatal("clicking behind the drawer closed the whole tasks window")
	}
}

// The activity tab reads as a timeline: human labels and sentences, not raw
// event kinds and JSON payloads.
func TestTaskTimelineReadsAsSentences(t *testing.T) {
	now := time.Now()
	events := []tasks.Event{
		{Seq: 1, TS: now.Add(-2 * time.Minute), Kind: "task.state", Payload: map[string]any{"from": "queued", "to": "running"}},
		{Seq: 2, TS: now.Add(-time.Minute), Kind: "task.agent.reply", Payload: map[string]any{"text": "Done: the drawer resizes now."}},
	}
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, events)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.state.queued") + " → " + S("tasks.state.running")) {
		t.Fatalf("timeline missing the readable state change; texts = %q", tt.Texts())
	}
	if !tt.HasText("Done: the drawer resizes now.") {
		t.Fatalf("timeline missing the bot reply; texts = %q", tt.Texts())
	}
	if tt.HasText("task.state") || tt.HasText("task.agent.reply") {
		t.Fatalf("timeline shows raw event kinds; texts = %q", tt.Texts())
	}
}

// The next-step card names what the task waits on, and a review without a
// candidate offers Accept and Cancel task but no merge or push.
func TestReviewNextStepCardAndButtons(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "not_applicable", Note: "no file changes"}}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.next.review")) {
		t.Fatalf("review card missing; texts = %q", tt.Texts())
	}
	if !tt.HasText(S("tasks.action.accept")) || !tt.HasText(S("tasks.next.cancel")) {
		t.Fatalf("review card missing Accept/Cancel task; texts = %q", tt.Texts())
	}
	if tt.HasText(S("tasks.action.merge")) || tt.HasText(S("tasks.action.push")) {
		t.Fatalf("review without changes offered merge/push; texts = %q", tt.Texts())
	}
}

// A review task with a candidate offers accept, merge and push on the card.
func TestReviewNextStepCardOffersDelivery(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc1234567890"}}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.accept")) || !tt.HasText(S("tasks.action.merge")) || !tt.HasText(S("tasks.action.push")) {
		t.Fatalf("review with candidate missing Accept/Merge/Push; texts = %q", tt.Texts())
	}
}

// Accepting a review with no candidate is allowed now: a bot that answered
// without changing files is accepted like any other result.
func TestAcceptWithoutCandidateIsAllowed(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "not_applicable", Note: "no file changes"}}}, nil)
	a.taskAction("approve")
	if a.tasks.actionErr != "" {
		t.Fatalf("approve refused without a candidate: %q", a.tasks.actionErr)
	}
}

// The composer's action follows the state: a review message asks for changes,
// a running task's guides it, a queued task's leaves a note, and a settled
// task's starts it again.
func TestComposerActionByState(t *testing.T) {
	for st, want := range map[tasks.State]string{
		tasks.StateReview:   "request_changes",
		tasks.StateRunning:  "steer",
		tasks.StateQueued:   "comment",
		tasks.StateBacklog:  "followup",
		tasks.StateDone:     "followup",
		tasks.StateBlocked:  "followup",
		tasks.StateCanceled: "followup",
	} {
		if got := followActionFor(st); got != want {
			t.Fatalf("followActionFor(%s) = %q, want %q", st, got, want)
		}
	}
}
