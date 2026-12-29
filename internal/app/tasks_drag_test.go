package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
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

	a.taskDropGroups = map[tasks.State]ui.Element{}
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Gap(20)).Children(func() {
			for _, st := range []tasks.State{tasks.StateBacklog, tasks.StateQueued, tasks.StateDone} {
				a.taskDropGroups[st] = ui.Box().Style(s.Width(200), s.Height(400))
			}
		})
	}, 680, 400)
	tt.Frame()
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
	if got := calls()[0]; got != `POST /v1/tasks/tb1/move {"before_id":"","from":"backlog","state":"queued"}` {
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
	// Change runs before the lookup callback is delivered, even if a new
	// run reuses the previous workspace.
	a.tasks.runs[0].ID = "r2"
	waitForApp(t, nil, func() bool { return !a.drainQueueEmpty() })
	a.drainPending()
	if !a.tasks.open {
		t.Fatal("old lookup closed a newer run")
	}
	a.openTaskSession(a.tasks)
	a.closeTasks()
	a.tasks.open = true
	a.screen.Set(ScreenTasks)
	waitForApp(t, nil, func() bool { return !a.drainQueueEmpty() })
	a.drainPending()
	if !a.tasks.open {
		t.Fatal("old lookup closed a reopened window")
	}
	a.openTaskSession(a.tasks)
	a.tasks.detailRev++ // Ordinary polling must not swallow the click.
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.open && a.screen.Peek() == ScreenChat
	})
}

// Dragging a list card onto another state's group moves it there.
func TestListDragBetweenGroups(t *testing.T) {
	list := []tasks.Task{
		{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 1, Title: "Queued one", State: tasks.StateQueued},
		{ID: "tb2", SpaceID: "sp1", Number: 2, Position: 2, Title: "Backlog one", State: tasks.StateBacklog},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	from, ok := tt.Find("#2 Backlog one")
	if !ok {
		t.Fatalf("list missing the backlog card")
	}
	group, ok := a.taskDropGroups[tasks.StateQueued]
	target := group.Bounds()
	if !ok {
		t.Fatalf("no queued drop target recorded: view=%q texts=%q", a.tasks.view, tt.Texts())
	}
	p0 := ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}
	p1 := ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2}
	tt.Press(p0, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: p0.X + 12, Y: p0.Y + 12})
	tt.Frame()
	tt.MoveTo(p1)
	tt.Frame()
	tt.Release(p1)
	tt.Frame()
	for i := 0; i < 50 && len(calls()) == 0; i++ {
		tt.Frame()
	}
	if len(calls()) == 0 {
		t.Fatalf("list drag posted nothing; hint=%q", a.taskDragHint)
	}
	if got := calls()[0]; got != `POST /v1/tasks/tb2/move {"before_id":"tq1","from":"backlog","state":"queued"}` {
		t.Fatalf("move call = %s", got)
	}
}

func TestTaskListFetchesLaterPages(t *testing.T) {
	base, _, _ := cardMenuMockServer(t, nil)
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/explain") {
			t.Errorf("redundant explanation request: %s", r.URL.Path)
		}
		if r.URL.Path != "/v1/tasks" {
			base.Config.Handler.ServeHTTP(w, r)
			return
		}
		if r.URL.Query().Get("space_id") != "sp1" {
			t.Error("missing space filter")
		}
		if r.URL.Query().Get("explain") == "1" {
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"tasks":[{"id":"a","state":"queued"}],"next":"a","explain":{"a":{"blocked_reason":"deps"}}}`)
			} else {
				fmt.Fprint(w, `{"tasks":[{"id":"b","state":"queued"}],"explain":{"b":{"blocked_reason":"dir_busy"}}}`)
			}
			return
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"tasks":[{"id":"a","state":"queued","position":4}],"next":"a"}`)
		case "a":
			fmt.Fprint(w, `{"tasks":[{"id":"b","state":"queued","position":2}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return !a.tasks.loading })
	got := a.filteredTasks(a.tasks)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Fatalf("paged queue: %+v", got)
	}
	a.selectTasksView("queue")
	waitForApp(t, a, func() bool { return !a.tasks.loading })
	if ex := a.tasks.explain; ex["a"].BlockedReason != "deps" || ex["b"].BlockedReason != "dir_busy" {
		t.Fatalf("missing paged explanations: %+v", ex)
	}
}

func TestTaskDragWithinStage(t *testing.T) {
	for _, view := range []string{"board", "list"} {
		t.Run(view, func(t *testing.T) {
			list := []tasks.Task{{ID: "later", Title: "Later", SpaceID: "sp1", State: tasks.StateQueued, Position: 12}, {ID: "first", Title: "First", SpaceID: "sp1", State: tasks.StateQueued, Position: 4}}
			svc, calls, _ := cardMenuMockServer(t, list)
			a := newTasksMockApp(t, svc, view)
			a.refreshTasks()
			waitForApp(t, a, func() bool { return len(a.tasks.list) == 2 && !a.tasks.loading })
			tt := ui.NewTester(a.View, 1400, 920)
			tt.Frame()
			tt.Advance(time.Second)
			first, later := a.taskCards["first"].Bounds(), a.taskCards["later"].Bounds()
			if first.Y >= later.Y {
				t.Fatal("stage ignored dispatch order")
			}
			target := ui.Point{X: first.Center().X, Y: first.Y + 4}
			tt.Press(later.Center(), 0)
			tt.MoveTo(target)
			tt.Frame()
			if d := a.taskDropPreview.Peek(); !d.reorder || !d.slot || d.before != "first" {
				t.Fatalf("wrong slot: %+v", d)
			}
			tt.Release(target)
			waitForApp(t, a, func() bool { return len(calls()) != 0 })
			if got := calls()[0]; got != `POST /v1/tasks/later/reorder {"before_id":"first","position":0,"state":"queued"}` {
				t.Fatalf("reorder: %s", got)
			}
		})
	}
}

func TestTaskDragEdgeScroll(t *testing.T) {
	for _, view := range []string{"board", "list"} {
		t.Run(view, func(t *testing.T) {
			var list []tasks.Task
			for i := 0; i < 24; i++ {
				id := fmt.Sprintf("item-%d", i)
				list = append(list, tasks.Task{ID: id, Title: id, SpaceID: "sp1", State: tasks.StateBacklog})
			}
			svc, calls, _ := cardMenuMockServer(t, list)
			a := newTasksMockApp(t, svc, view)
			a.refreshTasks()
			waitForApp(t, a, func() bool { return len(a.tasks.list) == 24 && !a.tasks.loading })
			tt := ui.NewTester(a.View, 1180, 820)
			tt.Frame()
			tt.Advance(time.Second)
			start := a.taskCards["item-0"].Bounds().Center()
			r := a.taskViewport.Bounds()
			vertical := a.tasks.cardsScroll
			if view == "board" {
				vertical = a.tasks.columnScroll[tasks.StateBacklog]
			}
			tt.Press(start, 0)
			tt.MoveTo(ui.Point{X: start.X, Y: r.Y + r.H - 4})
			tt.Advance(300 * time.Millisecond)
			if vertical.Y() < 30 {
				t.Fatalf("vertical scroll=%v max=%v viewport=%+v", vertical.Y(), vertical.MaxY(), r)
			}
			if view == "board" {
				tt.MoveTo(ui.Point{X: r.X + r.W - 4, Y: r.Center().Y})
				tt.Advance(400 * time.Millisecond)
				if a.tasks.boardScroll.X() < 30 {
					t.Fatalf("board scroll=%v max=%v", a.tasks.boardScroll.X(), a.tasks.boardScroll.MaxX())
				}
			}
			tt.CancelPress()
			tt.Frame()
			y := vertical.Y()
			tt.Advance(200 * time.Millisecond)
			if a.taskScrollCancel != nil || vertical.Y() != y || len(calls()) != 0 {
				t.Fatal("drag kept scrolling or submitted after cancellation")
			}
		})
	}
}

func TestTaskDragPreviewMovesCards(t *testing.T) {
	for _, view := range []string{"board", "list"} {
		t.Run(view, func(t *testing.T) {
			list := []tasks.Task{{ID: "b", SpaceID: "sp1", Title: "Source", State: tasks.StateBacklog}, {ID: "q", SpaceID: "sp1", Title: "Target", State: tasks.StateQueued}}
			svc, calls, _ := cardMenuMockServer(t, list)
			a := newTasksMockApp(t, svc, view)
			a.refreshTasks()
			waitForApp(t, a, func() bool { return len(a.tasks.list) == 2 && !a.tasks.loading })
			tt := ui.NewTester(a.View, 1400, 920)
			tt.Frame()
			tt.Advance(time.Second)
			from := a.taskCards["b"].Bounds().Center()
			card := a.taskCards["q"].Bounds()
			target := card.Center()
			target.Y = card.Y + 2
			tt.Press(from, 0)
			tt.MoveTo(target)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			if a.taskCards["q"].Bounds().Y <= card.Y+10 {
				t.Fatalf("no room made for placeholder: before=%+v now=%+v preview=%+v", card, a.taskCards["q"].Bounds(), a.taskDropPreview.Peek())
			}
			tt.CancelPress()
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			if a.taskDragActive || len(calls()) != 0 || a.tasks.busy || abs32(a.taskCards["q"].Bounds().Y-card.Y) > 1 {
				t.Fatal("cancel left a move or slot behind")
			}
		})
	}
}

func TestTaskListDropOnEmptyDoneAcceptsReview(t *testing.T) {
	list := []tasks.Task{{ID: "review", SpaceID: "sp1", Title: "Ready", State: tasks.StateReview}}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return len(a.tasks.list) == 1 && !a.tasks.loading })
	tt := ui.NewTester(a.View, 1240, 920)
	tt.Frame()
	tt.Advance(time.Second)
	from := a.taskCards["review"].Bounds().Center()
	tt.Press(from, 0)
	tt.MoveTo(ui.Point{X: from.X + 20, Y: from.Y})
	tt.Frame()
	if a.taskCards["review"].Bounds().Center() != from {
		t.Fatal("showing empty targets shifted the source card")
	}
	target := a.taskDropGroups[tasks.StateDone].Bounds()
	if target.H <= 0 {
		t.Fatal("empty Done not offered")
	}
	tt.MoveTo(target.Center())
	tt.Frame()
	if a.taskDropGroups[tasks.StateDone].Bounds().H <= target.H {
		t.Fatal("empty Done missing placeholder")
	}
	tt.Release(target.Center())
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	if !strings.HasPrefix(calls()[0], "POST /v1/tasks/review/accept ") {
		t.Fatalf("review bypassed acceptance: %v", calls())
	}
	if taskMoveAllowed(tasks.StateBlocked, tasks.StateDone) || taskMoveAllowed(tasks.StateRunning, tasks.StateBacklog) {
		t.Fatal("unsafe stage change allowed")
	}
}

// Hovering the stage a card came from is neutral: neither a target wash nor
// the red of a refused drop.
func TestTaskDropWashIgnoresTheSourceStage(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.taskDragActive = true
	a.taskDragFrom = tasks.StateBacklog
	a.taskDragTarget = tasks.StateBacklog
	if _, ok := a.taskDropBackground(tasks.StateBacklog); ok {
		t.Fatalf("source stage showed a drop wash")
	}
	a.taskDragTarget = tasks.StateDone
	if _, ok := a.taskDropBackground(tasks.StateDone); !ok {
		t.Fatalf("refused stage showed no wash")
	}
	a.taskDragTarget = tasks.StateQueued
	col, ok := a.taskDropBackground(tasks.StateQueued)
	if !ok || col != a.pal.AccentTint {
		t.Fatalf("accepted stage wash = %v, %v", col, ok)
	}
}

// The click a card receives when a drag ends on it must not open its detail:
// only a click that is not the tail of a drag does.
func TestTaskCardClickAfterDragIsIgnored(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.tasks = &tasksOverview{open: true}
	a.taskDragEndAt = time.Now()
	a.openTaskCard("t1")
	if a.tasks.task != "" {
		t.Fatalf("card opened right after a drag")
	}
	a.taskDragEndAt = time.Now().Add(-time.Second)
	a.openTaskCard("t1")
	if a.tasks.task != "t1" {
		t.Fatalf("plain click did not open the card")
	}
}

// A drop moves the card in the list at once, before the server answers, so
// the card does not snap back to its old stage while the request is in
// flight; the toast then offers to undo the move.
func TestTaskMoveAppliesBeforeServerAnswers(t *testing.T) {
	release := make(chan struct{})
	list := []tasks.Task{{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateBacklog}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case r.URL.Path == "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","concurrency":2,"revision":1}]}`))
		case r.URL.Path == "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case r.URL.Path == "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h1","max_concurrency":2,"paused":false,"active":0,"queued":0}}`))
		case r.URL.Path == "/v1/tasks" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": list})
		case strings.HasSuffix(r.URL.Path, "/move") && r.Method == http.MethodPost:
			<-release
			_ = json.NewEncoder(w).Encode(map[string]any{"task": list[0]})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	a := newTasksMockApp(t, srv, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && len(a.tasks.list) == 1 && !a.tasks.loading })
	a.moveTaskState("tb1", tasks.StateQueued, tasks.StateBacklog, true)
	if got := a.tasks.list[0].State; got != tasks.StateQueued {
		t.Fatalf("state after drop = %s, want queued before the answer", got)
	}
	close(release)
	waitForApp(t, a, func() bool { return a.taskUndo != nil })
	if a.taskUndo.Title != "#1" || a.taskUndo.From != tasks.StateBacklog || a.taskUndo.To != tasks.StateQueued {
		t.Fatalf("undo = %+v", *a.taskUndo)
	}
}

// The toast's Undo button takes the move back through the same endpoint.
func TestTaskUndoButtonMovesBack(t *testing.T) {
	list := []tasks.Task{{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateBacklog, Revision: 1}}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && len(a.tasks.list) == 1 && !a.tasks.loading })
	a.moveTaskState("tb1", tasks.StateQueued, tasks.StateBacklog, true)
	waitForApp(t, a, func() bool { return a.taskUndo != nil && len(calls()) > 0 })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.undo")) {
		t.Fatalf("undo toast missing; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.undo")); err != nil {
		t.Fatalf("click undo: %v", err)
	}
	waitForApp(t, a, func() bool { return len(calls()) >= 2 })
	if got := calls()[1]; got != `POST /v1/tasks/tb1/move {"state":"backlog"}` {
		t.Fatalf("undo call = %s", got)
	}
	if a.tasks.list[0].State != tasks.StateBacklog {
		t.Fatalf("state after undo = %s", a.tasks.list[0].State)
	}
}
