package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) (*Store, Space) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sp, err := st.CreateSpace(context.Background(), validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	return st, sp
}

func TestTaskCRUDAndPaging(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)

	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: " first ", Priority: 3})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(tk.ID, "tk_") || len(tk.ID) != 15 || tk.Revision != 1 || tk.State != StateBacklog {
		t.Fatalf("unexpected task: %+v", tk)
	}
	if tk.Title != "first" || tk.Deps == nil || len(tk.Deps) != 0 {
		t.Fatalf("normalized task = %+v", tk)
	}

	got, err := st.GetTask(ctx, tk.ID)
	if err != nil || got.Title != "first" || got.Priority != 3 {
		t.Fatalf("get = %+v, err = %v", got, err)
	}
	if _, err := st.GetTask(ctx, "tk_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get missing err = %v", err)
	}

	var ids []string
	for _, title := range []string{"b", "c", "d"} {
		created, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.ID)
	}
	// Same created_at second: paging breaks ties by id DESC, so all rows are distinct.
	page1, next, err := st.ListTasks(ctx, TaskFilter{SpaceID: sp.ID, Limit: 2})
	if err != nil || len(page1) != 2 || next == "" {
		t.Fatalf("page1 = %d next=%q err=%v", len(page1), next, err)
	}
	seen := map[string]bool{}
	for _, task := range page1 {
		seen[task.ID] = true
	}
	page2, next2, err := st.ListTasks(ctx, TaskFilter{SpaceID: sp.ID, Limit: 2, Cursor: next})
	if err != nil || len(page2) == 0 {
		t.Fatalf("page2 = %d next=%q err=%v", len(page2), next2, err)
	}
	for _, task := range page2 {
		if seen[task.ID] {
			t.Fatalf("duplicate task %s across pages", task.ID)
		}
		seen[task.ID] = true
	}
	if len(seen) != 4 {
		t.Fatalf("saw %d distinct tasks, want 4", len(seen))
	}
	if _, _, err := st.ListTasks(ctx, TaskFilter{State: "done"}); err != nil {
		t.Fatal(err)
	}

	upd := got
	upd.Title = "renamed"
	upd.Body = "details"
	updated, err := st.UpdateTask(ctx, upd)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Revision != 2 || updated.Title != "renamed" || updated.Body != "details" {
		t.Fatalf("updated = %+v", updated)
	}
	stale := got
	stale.Title = "stale"
	if _, err := st.UpdateTask(ctx, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}
}

func TestTaskStateMachine(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "flow"})
	if err != nil {
		t.Fatal(err)
	}
	countEvents := func(kind string) int {
		t.Helper()
		events, _, err := st.ListEvents(ctx, EventFilter{TaskID: tk.ID, Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, ev := range events {
			if ev.Kind == kind {
				n++
			}
		}
		return n
	}
	step := func(to State) Task {
		t.Helper()
		before := countEvents("task.state")
		got, err := st.TransitionTask(ctx, tk.ID, to)
		if err != nil {
			t.Fatalf("transition to %s: %v", to, err)
		}
		if got.State != to {
			t.Fatalf("state = %s, want %s", got.State, to)
		}
		if countEvents("task.state") != before+1 {
			t.Fatalf("transition to %s did not record task.state", to)
		}
		return got
	}
	step(StateQueued)
	step(StateRunning)
	step(StateReview)
	step(StateDone)
	if _, err := st.TransitionTask(ctx, tk.ID, StateQueued); !errors.Is(err, ErrConflict) {
		t.Fatalf("done→queued err = %v, want ErrConflict", err)
	}
	if reopened, err := st.ReopenTask(ctx, tk.ID); err != nil || reopened.State != StateQueued {
		t.Fatalf("reopen done = %+v, err = %v", reopened, err)
	}
	step(StateRunning)
	step(StateReview)
	step(StateQueued) // reopen from review
	step(StateCanceled)

	beforeCancelEvents := countEvents("task.state")
	if _, err := st.TransitionTask(ctx, tk.ID, StateCanceled); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel terminal err = %v, want ErrConflict", err)
	}
	if countEvents("task.state") != beforeCancelEvents {
		t.Fatal("rejected transition recorded an event")
	}
	// Another task: illegal transitions and terminal lock.
	other, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "illegal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, other.ID, StateDone); !errors.Is(err, ErrConflict) {
		t.Fatalf("backlog→done err = %v, want ErrConflict", err)
	}
	if _, err := st.TransitionTask(ctx, other.ID, StateQueued); err != nil {
		t.Fatal(err)
	}
	stepDone, err := st.TransitionTask(ctx, other.ID, StateCanceled)
	if err != nil || stepDone.State != StateCanceled {
		t.Fatalf("queued→canceled = %+v, err = %v", stepDone, err)
	}
	if _, err := st.TransitionTask(ctx, other.ID, StateQueued); !errors.Is(err, ErrConflict) {
		t.Fatalf("canceled→queued err = %v, want ErrConflict", err)
	}
	if _, err := st.TransitionTask(ctx, other.ID, StateCanceled); !errors.Is(err, ErrConflict) {
		t.Fatalf("canceled→canceled err = %v, want ErrConflict", err)
	}
}

func TestTaskDepsValidation(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	otherSpace, err := st.CreateSpace(ctx, Space{
		Name: "other", BaseDir: t.TempDir(), Agent: "claude", TargetBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := st.CreateTask(ctx, Task{SpaceID: otherSpace.ID, Title: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	// Dedup of deps.
	dup, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "dup", Deps: []string{a.ID, a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(dup.Deps) != 1 {
		t.Fatalf("deps = %v, want dedup", dup.Deps)
	}
	if _, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "self", Deps: []string{"tk_self"}}); err == nil {
		t.Fatal("unknown dep accepted")
	}
	cases := []struct {
		name string
		deps []string
		self bool
	}{
		{"missing", []string{"tk_nope"}, false},
		{"cross space", []string{foreign.ID}, false},
		{"self", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "b"})
			if err != nil {
				t.Fatal(err)
			}
			deps := tc.deps
			if tc.self {
				deps = []string{b.ID}
			}
			updated := b
			updated.Deps = deps
			_, err = st.UpdateTask(ctx, updated)
			if err == nil {
				t.Fatalf("expected validation error, got nil")
			}
			var ve ValidationError
			if !errors.As(err, &ve) || ve.Field != "deps" {
				t.Fatalf("err = %v, want ValidationError on deps", err)
			}
		})
	}
}

func TestRunAndEvents(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "run"})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := st.CreateRun(ctx, Run{TaskID: tk.ID, Session: SessionRef{Agent: "claude"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(r1.ID, "rn_") || len(r1.ID) != 15 || r1.Seq != 1 || r1.State != RunQueued {
		t.Fatalf("run1 = %+v", r1)
	}
	r2, err := st.CreateRun(ctx, Run{TaskID: tk.ID})
	if err != nil || r2.Seq != 2 {
		t.Fatalf("run2 seq = %d err = %v", r2.Seq, err)
	}
	runs, err := st.ListRuns(ctx, tk.ID)
	if err != nil || len(runs) != 2 || runs[0].Session.Agent != "claude" {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	moved, err := st.TransitionRun(ctx, r1.ID, RunRunning, "execute")
	if err != nil || moved.State != RunRunning || moved.Phase != "execute" {
		t.Fatalf("transition = %+v, err = %v", moved, err)
	}
	events, last, err := st.ListEvents(ctx, EventFilter{TaskID: tk.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 2 || last != events[len(events)-1].Seq {
		t.Fatalf("events = %d last=%d", len(events), last)
	}
	var sawRunState bool
	for _, ev := range events {
		if ev.Kind == "run.state" {
			sawRunState = true
			raw, _ := json.Marshal(ev.Payload)
			if !strings.Contains(string(raw), `"from":"queued"`) || !strings.Contains(string(raw), `"to":"running"`) {
				t.Fatalf("run.state payload = %s", raw)
			}
		}
	}
	if !sawRunState {
		t.Fatal("missing run.state event")
	}
	first, last1, err := st.ListEvents(ctx, EventFilter{TaskID: tk.ID, Limit: 1})
	if err != nil || len(first) != 1 || last1 != first[0].Seq {
		t.Fatalf("page1 = %+v last=%d err=%v", first, last1, err)
	}
	rest, last2, err := st.ListEvents(ctx, EventFilter{TaskID: tk.ID, After: last1})
	if err != nil || len(rest) == 0 || rest[0].Seq <= last1 || last2 <= last1 {
		t.Fatalf("page2 = %d last=%d err=%v", len(rest), last2, err)
	}
	none, lastNone, err := st.ListEvents(ctx, EventFilter{After: last2})
	if err != nil || len(none) != 0 || lastNone != last2 {
		t.Fatalf("empty page = %d last=%d err=%v", len(none), lastNone, err)
	}
	ev, err := st.AddEvent(ctx, Event{Kind: "task.comment", SpaceID: sp.ID, TaskID: tk.ID})
	if err != nil || ev.Seq == 0 || ev.TS.IsZero() || string(ev.Payload.(json.RawMessage)) != "{}" {
		t.Fatalf("add event = %+v, err = %v", ev, err)
	}

	// Cycle: x depends on y, updating y to depend on x must fail.
	x, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	y, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "y", Deps: []string{x.ID}})
	if err != nil {
		t.Fatal(err)
	}
	x.Deps = []string{y.ID}
	if _, err := st.UpdateTask(ctx, x); err == nil {
		t.Fatal("cycle accepted")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "deps" {
			t.Fatalf("cycle err = %v, want deps ValidationError", err)
		}
	}
}

func TestFollowUpBlockedIsAtomic(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "blocked"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []State{StateQueued, StateRunning, StateBlocked} {
		task, err = st.TransitionTask(ctx, task.ID, state)
		if err != nil {
			t.Fatalf("transition to %s: %v", state, err)
		}
	}

	got, event, err := st.followUp(ctx, task.ID, "try again")
	if err != nil {
		t.Fatalf("followUp: %v", err)
	}
	if got.State != StateQueued || got.Revision != task.Revision+1 {
		t.Fatalf("followup task = %+v, want queued revision %d", got, task.Revision+1)
	}
	if event.Kind != "task.comment" {
		t.Fatalf("followup event = %+v, want task.comment", event)
	}

	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, event := range events {
		if event.Kind == "task.state" || event.Kind == "task.retry" || event.Kind == "task.comment" {
			kinds = append(kinds, event.Kind)
		}
	}
	want := []string{"task.state", "task.state", "task.state", "task.state", "task.retry", "task.comment"}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("followup event kinds = %v, want %v", kinds, want)
	}
}

func TestFollowUpRollsBackStateAndRetryOnCommentFailure(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "rollback"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []State{StateQueued, StateRunning, StateBlocked} {
		task, err = st.TransitionTask(ctx, task.ID, state)
		if err != nil {
			t.Fatalf("transition to %s: %v", state, err)
		}
	}
	if _, err := st.db.ExecContext(ctx, `CREATE TRIGGER fail_followup_comment
		BEFORE INSERT ON events WHEN NEW.kind = 'task.comment'
		BEGIN SELECT RAISE(ABORT, 'followup comment rejected'); END`); err != nil {
		t.Fatal(err)
	}
	defer st.db.ExecContext(context.Background(), `DROP TRIGGER fail_followup_comment`)

	if _, _, err := st.followUp(ctx, task.ID, "must roll back"); err == nil {
		t.Fatal("followUp succeeded despite comment insert failure")
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateBlocked || got.Revision != task.Revision {
		t.Fatalf("task after rollback = %+v, want blocked revision %d", got, task.Revision)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Kind == "task.retry" || event.Kind == "task.comment" {
			t.Fatalf("event survived rollback: %+v", event)
		}
	}
}

func TestFollowUpHonorsCanceledContext(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "context"})
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := st.followUp(canceled, task.ID, "ignored"); !errors.Is(err, context.Canceled) {
		t.Fatalf("followUp error = %v, want context.Canceled", err)
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateBacklog || got.Revision != task.Revision {
		t.Fatalf("task after canceled followup = %+v, want unchanged", got)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Kind == "task.state" || event.Kind == "task.retry" || event.Kind == "task.comment" {
			t.Fatalf("event written with canceled context: %+v", event)
		}
	}
}

func TestTaskTitleFromBody(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)

	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Body: "Fix the flaky test\nmore"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if tk.Title != "Fix the flaky test" || tk.Body != "Fix the flaky test\nmore" {
		t.Fatalf("body-derived task = %+v", tk)
	}
	upd, err := st.UpdateTask(ctx, Task{ID: tk.ID, Revision: tk.Revision, Title: "  ", Body: "Line one\nline two"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.Title != "Line one" {
		t.Fatalf("update title = %q", upd.Title)
	}
	_, err = st.CreateTask(ctx, Task{SpaceID: sp.ID})
	var ve ValidationError
	if !errors.As(err, &ve) || ve.Field != "title" {
		t.Fatalf("empty create err = %v", err)
	}
}

func TestTaskNumberAndPosition(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	other, err := st.CreateSpace(ctx, Space{
		Name: "other", BaseDir: t.TempDir(), Agent: "claude", TargetBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}

	var first Task
	for i := 1; i <= 3; i++ {
		tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: fmt.Sprintf("task %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if tk.Number != i || tk.Position != i {
			t.Fatalf("task %d: number=%d position=%d", i, tk.Number, tk.Position)
		}
		got, err := st.GetTask(ctx, tk.ID)
		if err != nil || got.Number != i || got.Position != i {
			t.Fatalf("get task %d = %+v err=%v", i, got, err)
		}
		if i == 1 {
			first = tk
		}
	}

	foreign, err := st.CreateTask(ctx, Task{SpaceID: other.ID, Title: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	if foreign.Number != 1 || foreign.Position != 1 {
		t.Fatalf("cross-space task number=%d position=%d, want 1/1", foreign.Number, foreign.Position)
	}

	// A queued task in the space makes the next task queue behind it.
	if _, err := st.TransitionTask(ctx, first.ID, StateQueued); err != nil {
		t.Fatal(err)
	}
	next, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "fourth"})
	if err != nil {
		t.Fatal(err)
	}
	if next.Number != 4 || next.Position != 2 {
		t.Fatalf("next task number=%d position=%d, want 4/2", next.Number, next.Position)
	}
}

// The created event carries the description: the timeline's "Created" entry
// reads it back, and the task's body is shown nowhere else.
func TestCreatedEventKeepsTheBody(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "filed", Body: "只写在描述里的内容"})
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: tk.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[0].Kind != "task.created" {
		t.Fatalf("events = %+v, want a task.created first", events)
	}
	raw, _ := json.Marshal(events[0].Payload)
	if !strings.Contains(string(raw), "只写在描述里的内容") {
		t.Fatalf("task.created payload = %s, want the body", raw)
	}
}
