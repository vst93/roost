package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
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
		host:   &tasks.Host{ID: "h1", Active: 0},
		task:   tk.ID, detail: &tk,
		runs: runs, events: events,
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
	// The drawer covers the whole floating window, header included.
	ph := float32(820) * 0.9
	y0 := (float32(820) - ph) / 2
	if abs32(r.Y-y0) > 1 || abs32(r.H-ph) > 1 {
		t.Fatalf("drawer handle = %+v, want full height %.0f from y=%.0f", r, ph, y0)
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
	if got := a.settings.Get().TasksDrawerWidth; got != a.tasksDrawerWidth() {
		t.Fatalf("saved width = %v, want %v", got, a.tasksDrawerWidth())
	}
	// The drawer stops at 80% of the tasks page, and that dragged width is
	// saved for the next launch.
	pageW := float32(1240) * 0.9
	r, _ = tt.Find(S("tasks.drawer.resizeHandle"))
	from = r.Center()
	tt.PressButton(from, 0, 1)
	tt.MoveTo(ui.Point{X: 0, Y: from.Y})
	tt.ReleaseButton(ui.Point{X: 0, Y: from.Y}, 0)
	if got, want := a.tasksDrawerWidth(), pageW*tasksDrawerMaxRatio; abs32(got-want) > 0.5 {
		t.Fatalf("drawer width at max = %.1f, want 80%% of the page %.1f", got, want)
	}
	if got := a.settings.Get().TasksDrawerWidth; abs32(got-pageW*tasksDrawerMaxRatio) > 0.5 {
		t.Fatalf("saved max width = %.1f, want %.1f", got, pageW*tasksDrawerMaxRatio)
	}
	tt.Resize(720, 820)
	tt.Frame()
	r, ok = tt.Find(S("tasks.drawer.resizeHandle"))
	if !ok || abs32(r.X+r.W-(36+(float32(720)*0.9)*(1-tasksDrawerMaxRatio))) > 1 {
		t.Fatalf("resized handle = %+v, want the 80%% max left inside the panel", r)
	}
	tt.Resize(1240, 820)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	r, _ = tt.Find(S("tasks.drawer.resizeHandle"))
	tt.ClickAt(r.Center())
	tt.ClickCount(r.Center(), 2)
	if got := a.settings.Get().TasksDrawerWidth; got != start {
		t.Fatalf("double click saved %v, want %v", got, start)
	}
	tt.Resize(640, 820)
	tt.Frame()
	if _, ok := tt.Find(S("tasks.drawer.resizeHandle")); ok || !tt.HasText(S("tasks.detail.close")) {
		t.Fatal("narrow window should show a dismissible full-panel detail")
	}
}

func TestTaskEventPages(t *testing.T) {
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("task_id") != "t1" {
			t.Error("missing task filter")
		}
		switch r.URL.Query().Get("after") {
		case "":
			events := make([]tasks.Event, 200)
			for i := range events {
				events[i].Seq = int64(i + 1)
			}
			json.NewEncoder(w).Encode(map[string]any{"events": events, "last": 200})
		case "200":
			fmt.Fprint(w, `{"events":[{"seq":210,"kind":"task.agent.reply"}],"last":210}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()
	events, err := taskEventsAfter(t.Context(), tasks.NewClient(svc.URL, svc.Client(), ""), "t1", 0)
	if err != nil || len(events) != 201 || events[200].Seq != 210 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
}

func TestTaskDetailBlockers(t *testing.T) {
	list := []tasks.Task{{ID: "q", SpaceID: "sp1", Number: 1, Title: "Ship", State: tasks.StateQueued}, {ID: "dep", SpaceID: "sp1", Number: 2, Title: "Verify worktree", State: tasks.StateBlocked}}
	base, _ := queueMockServer(t, list, map[string]tasks.TaskExplain{"q": {State: tasks.StateQueued, BlockedReason: "deps", DepsBlocking: []string{"dep"}}}, map[string][]tasks.Run{"dep": {{ID: "run", Seq: 1, State: tasks.RunFailed, Delivery: tasks.Delivery{Note: "verify failed: missing file"}}}})
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/task-events" {
			fmt.Fprint(w, `{"events":[]}`)
			return
		}
		base.Config.Handler.ServeHTTP(w, r)
	}))
	defer svc.Close()
	a := newTasksMockApp(t, svc, "board")
	a.tasks.list = list
	a.openTaskDetail("q")
	waitForApp(t, a, func() bool { return a.tasks.detail != nil })
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText(S("tasks.queue.reason.deps")) {
		t.Fatalf("missing reason: %q", tt.Texts())
	}
	if err := tt.Click("#2 Verify worktree"); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool { return a.tasks.detail != nil && a.tasks.detail.ID == "dep" })
	tt.Frame()
	if !tt.HasText("verify failed: missing file") {
		t.Fatalf("missing note: %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.run.log")); err != nil {
		t.Fatal(err)
	}
	if a.tasks.detailTab != "runs" || a.tasks.expandedRun != "run" {
		t.Fatal("did not open failed run")
	}
}

func TestTaskHistoryFiltersAndRunLog(t *testing.T) {
	reply := strings.Repeat("长", 1300) + "end of reply"
	events := []tasks.Event{
		{Seq: 1, RunID: "old", Kind: "task.agent.reply", Payload: map[string]any{"text": reply}},
		{Seq: 2, RunID: "new", Kind: "run.timeout", Payload: map[string]any{"seconds": float64(90)}},
	}
	runs := []tasks.Run{{ID: "old", Seq: 1}, {ID: "two", Seq: 2}, {ID: "three", Seq: 3}, {ID: "new", Seq: 4}}
	a := detailTestApp(t, tasks.StateDone, runs, events)
	tt := ui.NewTester(a.View, 1240, 1100)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if tt.HasText("end of reply") {
		t.Fatal("long reply was not collapsed")
	}
	click(S("tasks.events.issues"))
	if tt.HasExactText(S("tasks.event.agentReply")) || !tt.HasExactText(S("tasks.ev.timeoutLabel")) {
		t.Fatalf("wrong issue filter: %s %q", a.tasks.eventFilter, tt.Texts())
	}
	click(S("tasks.events.messages"))
	click(S("event.expand"))
	if !tt.HasText("end of reply") || tt.HasText(S("tasks.ev.timeoutLabel")) {
		t.Fatal("missing reply tail or wrong message filter")
	}
	click(fmt.Sprintf(S("tasks.runNumber"), 1))
	if a.tasks.detailTab != "runs" || !tt.HasText("end of reply") || tt.HasText(S("tasks.ev.timeoutLabel")) || !tt.HasText(fmt.Sprintf(S("tasks.runNumber"), 4)) {
		t.Fatal("wrong run log or missing history")
	}
}

func TestTaskChangesCommitAndEmptyPatch(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{Delivery: tasks.Delivery{CandidateSHA: "abc123"}}}, nil)
	d := a.tasks
	d.detailTab = "changes"
	d.changes = &tasks.TaskChanges{Git: true}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.changes.noFiles")) || tt.HasText(S("tasks.changes.noChanges")) {
		t.Fatal("missing candidate-only message")
	}
	d.changes.Files = []tasks.ChangeFile{{Path: "logo.png", Status: "A"}}
	d.patchPath = "logo.png"
	d.patchLoaded = true
	a.refresh()
	tt.Frame()
	if !tt.HasText(S("tasks.changes.A")) || !tt.HasText(S("tasks.changes.noPatch")) {
		t.Fatal("empty file patch appears to still be loading")
	}
}

// The Changes tab is unavailable once a task has no file changes to show:
// done and canceled tasks have already pushed, merged or discarded their git
// records, and an empty loaded file list has nothing to browse.
func TestTaskDetailChangesTabDisabledWithoutFiles(t *testing.T) {
	cases := []struct {
		name         string
		state        tasks.State
		changes      *tasks.TaskChanges
		wantDisabled bool
	}{
		{"done", tasks.StateDone, nil, true},
		{"canceled", tasks.StateCanceled, nil, true},
		{"empty files", tasks.StateReview, &tasks.TaskChanges{Git: true, Files: []tasks.ChangeFile{}, Commits: []tasks.ChangeCommit{}}, true},
		{"files", tasks.StateReview, &tasks.TaskChanges{Git: true, Files: []tasks.ChangeFile{{Path: "a.txt", Status: "M"}}}, false},
		{"done with unmerged files", tasks.StateDone, &tasks.TaskChanges{Git: true, Integration: "unmerged", Files: []tasks.ChangeFile{{Path: "a.txt", Status: "M"}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := detailTestApp(t, tc.state, nil, nil)
			a.tasks.changes = tc.changes
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			radio, ok := tt.AccessByRole(ui.RoleRadio, S("tasks.tab.changes"))
			if !ok {
				t.Fatalf("missing changes segment; texts = %q", tt.Texts())
			}
			if radio.Disabled != tc.wantDisabled {
				t.Fatalf("changes disabled = %v, want %v", radio.Disabled, tc.wantDisabled)
			}
			if tc.wantDisabled {
				a.selectDetailTab("changes")
				if a.tasks.detailTab == "changes" {
					t.Fatal("selectDetailTab entered Changes with no files")
				}
				_ = tt.Click(S("tasks.tab.changes"))
				tt.Frame()
				if a.tasks.detailTab == "changes" {
					t.Fatal("clicking disabled Changes switched tab")
				}
				a.tasks.detailTab = "changes"
				a.tasks.normalizeDetailTab()
				if a.tasks.detailTab != "activity" {
					t.Fatalf("empty changes kept tab %q, want activity", a.tasks.detailTab)
				}
				return
			}
			a.tasks.task = ""
			a.selectDetailTab("changes")
			if a.tasks.detailTab != "changes" {
				t.Fatal("selectDetailTab refused Changes with files")
			}
		})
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

// Clicking the area behind the detail drawer closes the drawer, even where
// the window header used to show above it.
func TestTaskDetailBackdropClickCloses(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// Left of the drawer inside the panel, in the band the header used to
	// occupy: the scrim covers the whole window behind the drawer.
	tt.ClickAt(ui.Point{X: 300, Y: 55})
	if a.tasks.task != "" {
		t.Fatalf("clicking behind the drawer left task %q open", a.tasks.task)
	}
	if !a.tasks.open {
		t.Fatal("clicking behind the drawer closed the whole tasks window")
	}
}

// Clicking a blank part of the detail drawer itself keeps it open; only the
// page outside it dismisses.
func TestTaskDetailPanelClickInsideKeepsOpen(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The drawer's right padding strip, inside the panel and clear of children.
	tt.ClickAt(ui.Point{X: 1174, Y: 450})
	if a.tasks.task != "t1" {
		t.Fatalf("clicking inside the detail panel closed task %q", a.tasks.task)
	}
	if !a.tasks.open {
		t.Fatal("clicking inside the detail panel closed the whole tasks window")
	}
}

// The detail's text shares one selection, so the title, run details and notes
// can be selected and copied with the mouse and Cmd+C.
func TestTaskDetailTextIsSelectableAndCopyable(t *testing.T) {
	runs := []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunFailed, Delivery: tasks.Delivery{Note: "verify failed: missing file"}}}
	a := detailTestApp(t, tasks.StateBlocked, runs, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The board behind the drawer also shows the same title as a truncated
	// card line; pick the drawer's wide title, not that covered card.
	var title ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Name == "Fix the space switcher" && n.Bounds.W > title.W {
			title = n.Bounds
		}
	}
	if title.W <= 0 {
		t.Fatal("no detail title to select")
	}
	tt.ClickAt(title.Center())
	tt.Key(ui.Cmd, ui.KeyA)
	tt.SetClipboard("")
	tt.Key(ui.Cmd, ui.KeyC)
	got := tt.Clipboard()
	for _, want := range []string{"Fix the space switcher", "verify failed: missing file"} {
		if !strings.Contains(got, want) {
			t.Fatalf("copied selection %q, missing %q", got, want)
		}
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

// The timeline's first entry is the task as it was filed: the whole
// description, since nowhere else in the UI reads it back. Long text starts
// collapsed and the expand button opens the rest.
func TestTaskCreatedTimelineKeepsWholeDescription(t *testing.T) {
	body := "任务详情的时间线中，排在第一个的“创建”这一步的具体内容现在会被截断。" + strings.Repeat("最好能全部展示出来。", 60) + "end of description"
	events := []tasks.Event{{
		Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.created",
		Payload: map[string]any{"title": "时间线", "body": body, "state": "backlog"},
	}}
	a := detailTestApp(t, tasks.StateBacklog, nil, events)
	tt := ui.NewTester(a.View, 1240, 1100)
	tt.Frame()
	if !tt.HasText("排在第一个的“创建”这一步") {
		t.Fatalf("created entry lost the description; texts = %q", tt.Texts())
	}
	if tt.HasText("end of description") {
		t.Fatal("long created description was not collapsed")
	}
	if err := tt.Click(S("event.expand")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("end of description") {
		t.Fatalf("expanded created description lost its tail; texts = %q", tt.Texts())
	}
}

// A created event recorded before the payload kept a body still reads the open
// task's description.
func TestTaskCreatedTimelineFallsBackToTheTask(t *testing.T) {
	events := []tasks.Event{{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.created", Payload: map[string]any{"title": "时间线", "state": "backlog"}}}
	a := detailTestApp(t, tasks.StateBacklog, nil, events)
	a.tasks.detail.Body = "old task description"
	tt := ui.NewTester(a.View, 1240, 1100)
	tt.Frame()
	if !tt.HasText("old task description") {
		t.Fatalf("created entry missing the task's body; texts = %q", tt.Texts())
	}
}

// A message is folded by how tall it renders, not by a fixed character
// count: 300 wrapped characters are a preview, while a short note stays whole,
// and the control opens and closes the rest.
func TestTaskTimelineFoldsByHeightAndExpands(t *testing.T) {
	body := strings.Repeat("长", 300) + "tail-marker"
	events := []tasks.Event{{Seq: 1, TS: time.Now(), Kind: "task.agent.reply", Payload: map[string]any{"text": body}}}
	a := detailTestApp(t, tasks.StateReview, nil, events)
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	if tt.HasText("tail-marker") || !tt.HasText(S("event.expand")) {
		t.Fatalf("tall message was not folded; expand=%v texts=%d", tt.HasText(S("event.expand")), len(tt.Texts()))
	}
	if err := tt.Click(S("event.expand")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("tail-marker") || !tt.HasText(S("queue.collapse")) {
		t.Fatalf("expanded message lost its tail or its collapse control; texts=%d", len(tt.Texts()))
	}
	if err := tt.Click(S("queue.collapse")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("tail-marker") {
		t.Fatal("collapsed message kept its tail visible")
	}

	short := []tasks.Event{{Seq: 1, TS: time.Now(), Kind: "task.agent.reply", Payload: map[string]any{"text": strings.Repeat("短", 60)}}}
	a2 := detailTestApp(t, tasks.StateReview, nil, short)
	tt2 := ui.NewTester(a2.View, 1240, 1000)
	tt2.Frame()
	if tt2.HasText(S("event.expand")) {
		t.Fatal("short message was folded")
	}
}

func TestTaskSteerTimelineShowsDeliveryStatus(t *testing.T) {
	events := []tasks.Event{
		{Seq: 1, Kind: "task.steer", RunID: "done", Payload: map[string]any{"text": "already delivered"}},
		{Seq: 2, Kind: "task.steer.delivered", RunID: "done", Payload: map[string]any{"steer_seq": float64(1)}},
		{Seq: 3, Kind: "task.steer", RunID: "running", Payload: map[string]any{"text": "still waiting"}},
		{Seq: 4, Kind: "task.steer", RunID: "ended", Payload: map[string]any{"text": "missed this round"}},
		{Seq: 5, Kind: "task.steer.delivered", Payload: map[string]any{"steer_seq": float64(4)}},
		{Seq: 6, Kind: "task.steer", Payload: map[string]any{"text": "legacy guidance", "delivered": true}},
	}
	runs := []tasks.Run{
		{ID: "done", State: tasks.RunDone},
		{ID: "running", State: tasks.RunRunning},
		{ID: "ended", State: tasks.RunDone},
	}
	a := detailTestApp(t, tasks.StateRunning, runs, events)
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText("already delivered · " + S("tasks.ev.steerDelivered")) {
		t.Fatalf("missing delivered steer status: %q", tt.Texts())
	}
	if !tt.HasText("still waiting · " + S("tasks.ev.steerPending")) {
		t.Fatalf("missing pending steer status: %q", tt.Texts())
	}
	if !tt.HasText("missed this round · " + S("tasks.ev.steerMissed")) {
		t.Fatalf("missing missed steer status: %q", tt.Texts())
	}
	if !tt.HasText("legacy guidance · "+S("tasks.ev.steerPending")) || tt.HasText("legacy guidance · "+S("tasks.ev.steerDelivered")) {
		t.Fatalf("legacy steer made an unsupported delivery claim: %q", tt.Texts())
	}
	if tt.HasText("steer_seq") || strings.Count(strings.Join(tt.Texts(), "\n"), S("tasks.ev.steerDelivered")) != 1 {
		t.Fatalf("receipt leaked or was duplicated: %q", tt.Texts())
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

// A review task whose auto accept failed because nothing changed says so in
// the next-step card, so the person knows why it is waiting on them.
func TestReviewNextStepCardShowsAutoAcceptFailure(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "not_applicable", Note: tasks.AutoAcceptFailedNoChangesNote}}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(tasks.AutoAcceptFailedNoChangesNote) {
		t.Fatalf("review card missing auto accept failure hint; texts = %q", tt.Texts())
	}
}

// The recommended action follows the workflow, not a fixed state: once a task
// is done with delivery left, Merge or Push takes the leading primary slot and
// Reopen becomes a neutral follow-up; cancellation always sits last and is
// styled as danger rather than the recommendation.
func TestNextStepActionsFollowDeliveryFlow(t *testing.T) {
	doneUnmerged := detailTestApp(t, tasks.StateDone, []tasks.Run{{
		ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Workspace: tasks.Workspace{Kind: "worktree", WorkspaceID: "w1", Branch: "roost/task-t1"},
		Delivery:  tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc1234567890"},
	}}, nil)
	actions, cancel := doneUnmerged.taskNextActionPlan(doneUnmerged.tasks, doneUnmerged.tasks.detail)
	if len(actions) != 2 || actions[0].action != "merge" || actions[0].kind != taskActionPrimary ||
		actions[1].action != "reopen" || actions[1].kind != taskActionNeutral || cancel != nil {
		t.Fatalf("done/unmerged plan = %+v cancel=%+v", actions, cancel)
	}
	tt := ui.NewTester(doneUnmerged.View, 1240, 820)
	tt.Frame()
	mergeBtn, ok := tt.AccessByRole(ui.RoleButton, S("tasks.action.merge"))
	if !ok {
		t.Fatalf("done/unmerged missing Merge; texts = %q", tt.Texts())
	}
	reopenBtn, ok := tt.AccessByRole(ui.RoleButton, S("tasks.action.reopen"))
	if !ok {
		t.Fatalf("done/unmerged missing Reopen; texts = %q", tt.Texts())
	}
	if mergeBtn.Bounds.X >= reopenBtn.Bounds.X || abs32(mergeBtn.Bounds.Center().Y-reopenBtn.Bounds.Center().Y) > 0.5 {
		t.Fatalf("Merge %+v should be first, before Reopen %+v", mergeBtn.Bounds, reopenBtn.Bounds)
	}
	img := tt.Image()
	bio := func(r ui.Rect) (uint32, uint32) {
		rr, _, bb, _ := img.At(int(r.X+6), int(r.Y+r.H/2)).RGBA()
		return rr, bb
	}
	if mr, mb := bio(mergeBtn.Bounds); mb < mr+0x3000 {
		t.Fatalf("Merge button is not blue: red=%d blue=%d", mr, mb)
	}
	if rr, rb := bio(reopenBtn.Bounds); rb > rr+0x3000 {
		t.Fatalf("Reopen button borrowed the primary blue: red=%d blue=%d", rr, rb)
	}

	doneMerged := detailTestApp(t, tasks.StateDone, []tasks.Run{{
		ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Workspace: tasks.Workspace{Kind: "worktree", WorkspaceID: "w1", Branch: "roost/task-t1"},
		Delivery:  tasks.Delivery{Integration: "merged", Pushed: false},
	}}, nil)
	doneMerged.tasks.spaces[0].Remote = "origin"
	actions, cancel = doneMerged.taskNextActionPlan(doneMerged.tasks, doneMerged.tasks.detail)
	if len(actions) != 2 || actions[0].action != "push" || actions[0].kind != taskActionPrimary ||
		actions[1].action != "reopen" || actions[1].kind != taskActionNeutral || cancel != nil {
		t.Fatalf("done/merged plan = %+v cancel=%+v", actions, cancel)
	}

	review := detailTestApp(t, tasks.StateReview, []tasks.Run{{
		ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc1234567890"},
	}}, nil)
	actions, cancel = review.taskNextActionPlan(review.tasks, review.tasks.detail)
	if len(actions) != 2 || actions[0].action != "approve" || actions[0].kind != taskActionPrimary ||
		actions[1].action != "merge" || actions[1].kind != taskActionNeutral ||
		cancel == nil || cancel.action != "cancel" || cancel.kind != taskActionDanger {
		t.Fatalf("review plan = %+v cancel=%+v", actions, cancel)
	}

	queued := detailTestApp(t, tasks.StateQueued, nil, nil)
	actions, cancel = queued.taskNextActionPlan(queued.tasks, queued.tasks.detail)
	if len(actions) != 0 || cancel == nil || cancel.action != "cancel" || cancel.kind != taskActionDanger {
		t.Fatalf("queued plan = %+v cancel=%+v", actions, cancel)
	}

	running := detailTestApp(t, tasks.StateRunning, nil, nil)
	actions, cancel = running.taskNextActionPlan(running.tasks, running.tasks.detail)
	if len(actions) != 1 || actions[0].action != "stop" || actions[0].kind != taskActionDanger || cancel != nil {
		t.Fatalf("running plan = %+v cancel=%+v", actions, cancel)
	}
}

// An unmerged candidate cannot be pushed as the target branch yet.
func TestReviewNextStepCardOffersDelivery(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc1234567890"}}}, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.accept")) || !tt.HasText(S("tasks.action.merge")) || tt.HasText(S("tasks.action.push")) {
		t.Fatalf("unmerged review should offer Accept/Merge only; texts = %q", tt.Texts())
	}
}

// A done or blocked task whose merge failed or whose worktree was cleaned still
// offers Merge: the saved branch commit remains mergeable even without a live
// worktree or a file list.
func TestDetailOffersMergeWhenWorktreeCleaned(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state tasks.State
		integ string
	}{
		{"done conflict", tasks.StateDone, "conflict"},
		{"done unmerged", tasks.StateDone, "unmerged"},
		{"blocked conflict", tasks.StateBlocked, "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := detailTestApp(t, tc.state, []tasks.Run{{
				ID: "r1", TaskID: "t1", State: tasks.RunDone,
				Workspace: tasks.Workspace{Kind: "worktree", Branch: "roost/task-t1"},
				Delivery:  tasks.Delivery{Integration: tc.integ, CandidateSHA: "abc1234567890"},
			}}, nil)
			a.tasks.changes = &tasks.TaskChanges{Git: false}
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			if !tt.HasText(S("tasks.action.merge")) {
				t.Fatalf("%s task missing Merge; texts = %q", tc.name, tt.Texts())
			}
		})
	}
}

// A legacy run with only a source commit (no candidate) still binds Merge to
// that commit instead of sending an empty candidate.
func TestMergeActionFallsBackToSourceSHA(t *testing.T) {
	var mu sync.Mutex
	var mergeBody string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks/t1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": tasks.Task{ID: "t1", SpaceID: "s1", Title: "legacy", State: tasks.StateDone, Revision: 1},
				"runs": []tasks.Run{{
					ID: "r1", TaskID: "t1", State: tasks.RunDone,
					Workspace: tasks.Workspace{Kind: "worktree", Branch: "roost/task-t1"},
					Delivery:  tasks.Delivery{Integration: "unmerged", SourceSHA: "src1234567890"},
				}},
			})
		case r.URL.Path == "/v1/tasks/t1/merge" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			mergeBody = string(b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: "t1", State: tasks.StateDone}})
		case r.URL.Path == "/v1/task-events":
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case r.URL.Path == "/v1/tasks/t1/changes":
			_, _ = w.Write([]byte(`{"changes":{"git":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail("t1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && len(a.tasks.runs) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.action.merge")); err != nil {
		t.Fatalf("click merge: %v", err)
	}
	tt.Frame()
	if !a.confirm.open || !tt.HasText(S("tasks.confirm.mergeTitle")) {
		t.Fatal("merging did not ask for confirmation")
	}
	if err := tt.Click(S("tasks.confirm.mergeAction")); err != nil {
		t.Fatalf("confirm merge: %v", err)
	}
	waitForApp(t, a, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return mergeBody != ""
	})
	mu.Lock()
	got := mergeBody
	mu.Unlock()
	if got != `{"candidate_sha":"src1234567890"}` {
		t.Fatalf("merge body = %s, want source fallback candidate", got)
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
	a := detailTestApp(t, tasks.StateReview, nil, nil)
	a.platform = "android"
	a.tasks.followUpErr = "Could not send this message"
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText(a.tasks.followUpErr) {
		t.Fatal("missing send error on phone")
	}
	if err := tt.Click(S("tasks.tab.runs")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tasks.detailTab != "runs" {
		t.Fatal("phone tab did not switch")
	}
}

// The detail's follow-up composer behaves like the conversation composer:
// a bounded multiline editor where plain Enter adds a line and Ctrl/Cmd+Enter
// submits the text in the native editor. It used to be a single-line TextInput
// whose OnSubmit ran on plain Enter and read the watched draft before the next
// binding pass; macOS WeChat voice input composes/commits with Return and
// newlines, so it submitted early, lost line breaks or sent a stale draft.
func TestTaskDetailComposerMatchesChatComposer(t *testing.T) {
	type post struct{ path, text string }
	posts := make(chan post, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/tasks/") {
			var payload struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			posts <- post{r.URL.Path, payload.Text}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a := detailTestApp(t, tasks.StateRunning, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunRunning}}, nil)
	a.localTasks = &localTasks{base: srv.URL, token: "t"}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	field, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.composer.label"))
	if !ok || !strings.Contains(field.Description, "Enter") {
		t.Fatalf("task composer field = %+v, want a multiline editor with key guidance", field)
	}
	if err := tt.Click(S("tasks.composer.label")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Default: Enter adds a line instead of sending, and the text keeps it.
	tt.Type("first line")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.tasks.followUpSig.Peek(); got != "first line\n" {
		t.Fatalf("plain Enter left %q, want a newline", got)
	}
	select {
	case p := <-posts:
		t.Fatalf("plain Enter submitted the follow-up: %+v", p)
	default:
	}
	// WeChat voice input sends partial marked text and rewrites it as the
	// selection stays put, then commits in one go and presses the send chord
	// before the watched field has seen a binding pass.
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("task composer has no text input client")
	}
	setter, ok := client.(interface{ SetTextSelection(ui.TextInputRange) })
	if !ok {
		t.Fatal("task composer client cannot set the selection")
	}
	for _, partial := range []string{"语", "语音", "语音输", "语音输入", "语音输入。"} {
		n := ui.UTF16Len(partial)
		client.SetMarkedText(nil, partial, ui.TextInputRange{Start: n, End: n})
		setter.SetTextSelection(client.Selection().Range)
		tt.Frame()
	}
	client.ReplaceText(nil, "语音输入。")
	tt.Key(ui.Ctrl, ui.KeyEnter)
	select {
	case p := <-posts:
		if !strings.HasSuffix(p.path, "/steer") || p.text != "first line\n语音输入。" {
			t.Fatalf("voice-input follow-up posted %+v", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Ctrl+Enter did not submit the voice-input draft")
	}
}

// A task poll refreshes the detail's runs, events and revision. The follow-up
// composer must stay mounted through that, as the conversation composer does:
// remaking its TextArea drops the platform text client and the input method's
// composition, which breaks macOS WeChat voice input mid-dictation.
func TestTaskDetailComposerSurvivesTaskRefresh(t *testing.T) {
	for _, tc := range []struct {
		name   string
		phone  bool
		width  float32
		height float32
	}{
		{name: "desktop", width: 1240, height: 820},
		{name: "phone", phone: true, width: 390, height: 844},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := detailTestApp(t, tasks.StateRunning, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunRunning}}, nil)
			if tc.phone {
				a.platform = "ios"
			}
			tt := ui.NewTester(a.View, tc.width, tc.height)
			tt.Frame()
			if err := tt.Click(S("tasks.composer.label")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Type("draft ")
			st := tt.TextInputState()
			if !st.Active || st.Client == nil {
				t.Fatalf("composer not focused: %+v", st)
			}
			client := st.Client
			client.SetMarkedText(nil, "语音", ui.TextInputRange{Start: 2, End: 2})
			tt.Frame()
			if _, marked := client.MarkedRange(); !marked {
				t.Fatal("test client did not keep the composition")
			}
			sigBefore := a.tasksSignature()
			a.tasks.events = append(a.tasks.events, tasks.Event{Seq: 99, Kind: "task.agent.reply"})
			a.tasks.detail.Revision++
			a.tasks.detail.Title = "Updated while dictating"
			a.bump()
			tt.Frame()
			if a.tasksSignature() == sigBefore {
				t.Fatal("refresh did not change the task signature")
			}
			after := tt.TextInputState()
			if !after.Active || after.Client != client {
				t.Fatalf("refresh remade or unfocused the composer: active=%v sameClient=%v", after.Active, after.Client == client)
			}
			if _, marked := client.MarkedRange(); !marked {
				t.Fatal("refresh dropped the input method's composition")
			}
			if !tt.HasText("Updated while dictating") {
				t.Fatal("detail content did not update after the refresh")
			}
			client.ReplaceText(nil, "语音输入。")
			tt.Frame()
			if got := a.tasks.followUpSig.Peek(); got != "draft 语音输入。" {
				t.Fatalf("committed voice input = %q", got)
			}
		})
	}
}

// A failed detail or changes read keeps the last task, file list and diff on
// screen and reports the failure instead of clearing them.
func TestTaskDetailRefreshFailureKeepsRenderedData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "relay unreachable", http.StatusBadGateway)
	}))
	defer srv.Close()

	runs := []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone, Delivery: tasks.Delivery{CandidateSHA: "abc123"}}}
	events := []tasks.Event{{Seq: 1, Kind: "task.agent.reply", Payload: map[string]any{"text": "keep me"}}}
	a := detailTestApp(t, tasks.StateReview, runs, events)
	a.localTasks = &localTasks{base: srv.URL, token: "t"}
	a.tasks.detailTab = "changes"
	a.tasks.changes = &tasks.TaskChanges{Git: true, Files: []tasks.ChangeFile{{Path: "a.txt", Status: "M"}}}
	a.tasks.patchPath = "a.txt"
	a.tasks.patchLoaded = true
	a.tasks.patch = "+old"

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	a.reloadTaskDetail("t1")
	waitForApp(t, a, func() bool {
		return !a.tasks.changesBusy && a.tasks.detailErr != "" && a.tasks.changesErr != ""
	})
	if a.tasks.detail == nil || a.tasks.detail.Title != "Fix the space switcher" ||
		len(a.tasks.runs) != 1 || len(a.tasks.events) != 1 {
		t.Fatalf("failed detail refresh cleared data: detail=%+v runs=%d events=%d",
			a.tasks.detail, len(a.tasks.runs), len(a.tasks.events))
	}
	if a.tasks.changes == nil || len(a.tasks.changes.Files) != 1 {
		t.Fatalf("failed changes refresh cleared files: %+v", a.tasks.changes)
	}

	a.loadTaskPatch()
	waitForApp(t, a, func() bool { return !a.tasks.patchBusy && a.tasks.patchErr != "" })
	if !a.tasks.patchLoaded || a.tasks.patch != "+old" {
		t.Fatalf("failed patch refresh cleared the diff: loaded=%t patch=%q", a.tasks.patchLoaded, a.tasks.patch)
	}
	tt.Frame()
	if !tt.HasText(S("tasks.error")) || !tt.HasText("Fix the space switcher") || !tt.HasText("a.txt") || !tt.HasText("+old") {
		t.Fatalf("failed detail refresh blanked the view; texts = %q", tt.Texts())
	}
}

// The desktop detail header carries the same card actions as a card's "⋯"
// menu, so deleting or moving the open task stays one click away.
func TestTaskDetailHeaderMoreMenuOffersCardActions(t *testing.T) {
	a := detailTestApp(t, tasks.StateDone, nil, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var more ui.AccessInfo
	found := false
	for _, info := range tt.AccessAll() {
		if info.Name == S("tasks.card.more") {
			if !found || info.Bounds.X > more.Bounds.X {
				more, found = info, true
			}
		}
	}
	if !found {
		t.Fatalf("detail header has no more button; texts = %q", tt.Texts())
	}
	c := more.Bounds.Center()
	tt.ClickAt(c)
	tt.Frame()
	if tt.HasText(S("tasks.card.open")) {
		t.Fatalf("detail header menu offered opening the already open task; texts = %q", tt.Texts())
	}
	if !tt.HasText(S("tasks.card.move.review")) || !tt.HasText(S("tasks.card.delete")) {
		t.Fatalf("detail header menu missing card actions; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.card.delete")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.confirm.open {
		t.Fatal("deleting from the detail header did not ask for confirmation")
	}
}

// Stopping, cancelling, merging and pushing from the detail page all ask
// before they touch the task, branch or remote.
func TestTaskDetailDangerousActionsAskForConfirmation(t *testing.T) {
	for _, action := range []string{"stop", "cancel", "merge", "push"} {
		a := detailTestApp(t, tasks.StateRunning, nil, nil)
		a.taskAction(action)
		if !a.confirm.open {
			t.Fatalf("%s did not ask for confirmation", action)
		}
		if a.tasks.busy {
			t.Fatalf("%s ran before confirmation", action)
		}
		if a.confirm.title == "" || a.confirm.body == "" || a.confirm.action == "" || a.confirm.onYes == nil {
			t.Fatalf("%s confirmation is incomplete: %+v", action, a.confirm)
		}
	}
	if _, _, _, ok := taskActionConfirmation("start"); ok {
		t.Fatal("starting a task asked for confirmation")
	}
}

// Moving a task to canceled from the detail header asks first too.
func TestTaskDetailCancelMoveAsksForConfirmation(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, nil, nil)
	a.confirmTaskCancel(*a.tasks.detail, func() {})
	if !a.confirm.open || a.confirm.title != S("tasks.confirm.cancelTitle") {
		t.Fatalf("cancel move confirmation = %+v", a.confirm)
	}
}
