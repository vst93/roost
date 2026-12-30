package tasks

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// maxActiveDuring samples active runs (starting/running) for d and returns the
// highest count seen. Any concurrency limit violation shows up here.
func maxActiveDuring(t *testing.T, mod *Module, d time.Duration) int {
	t.Helper()
	ctx := context.Background()
	maxN := 0
	deadline := time.Now().Add(d)
	for {
		runs, err := mod.activeRuns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) > maxN {
			maxN = len(runs)
		}
		if time.Now().After(deadline) {
			return maxN
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func totalRuns(t *testing.T, st *Store, taskIDs ...string) int {
	t.Helper()
	n := 0
	for _, id := range taskIDs {
		runs, err := st.ListRuns(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		n += len(runs)
	}
	return n
}

// TestSpaceConcurrencyIsNotCappedByHost checks that a space's own concurrency
// is the only cap: five runnable tasks in one space with Concurrency=5 all run
// at once, with no server-wide limit holding the rest back.
func TestSpaceConcurrencyIsNotCappedByHost(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "wide", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 5,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tasks := make([]Task, 5)
	for i := range tasks {
		tasks[i] = createQueuedTask(t, st, sp.ID, fmt.Sprintf("task %d", i))
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitCallCount(t, herdr, "workspace.create", 5)
	for _, task := range tasks {
		waitTaskState(t, st, task.ID, StateRunning)
	}
	if n := maxActiveDuring(t, mod, 250*time.Millisecond); n != 5 {
		t.Fatalf("max active runs = %d, want 5", n)
	}
	if n := totalRuns(t, st, tasks[0].ID, tasks[1].ID, tasks[2].ID, tasks[3].ID, tasks[4].ID); n != 5 {
		t.Fatalf("runs created = %d, want 5", n)
	}
}

// TestSpaceConcurrencyLimitHolds checks that a space with Concurrency=1 runs
// at most one task even when the host allows four and three are queued.
func TestSpaceConcurrencyLimitHolds(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "serial", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	a := createQueuedTask(t, st, sp.ID, "A")
	b := createQueuedTask(t, st, sp.ID, "B")
	c := createQueuedTask(t, st, sp.ID, "C")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	if n := maxActiveDuring(t, mod, 250*time.Millisecond); n != 1 {
		t.Fatalf("max active runs = %d, want 1", n)
	}
	if n := totalRuns(t, st, a.ID, b.ID, c.ID); n != 1 {
		t.Fatalf("runs created = %d, want 1", n)
	}
	gotA, err := st.GetTask(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotA.State != StateRunning {
		t.Fatalf("task A state = %s, want running", gotA.State)
	}
	for _, id := range []string{b.ID, c.ID} {
		got, err := st.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != StateQueued {
			t.Fatalf("task %s state = %s, want queued", id, got.State)
		}
		exp, err := explainTask(ctx, st, got)
		if err != nil {
			t.Fatal(err)
		}
		if exp.BlockedReason != "concurrency:space" {
			t.Fatalf("task %s explain blocked_reason = %q, want concurrency:space", id, exp.BlockedReason)
		}
	}
	if creates := len(herdr.callsOf("workspace.create")); creates != 1 {
		t.Fatalf("workspace.create calls = %d, want 1", creates)
	}
}

// TestNoDuplicateRunOnRepeatedStart posts start five times for one task (some
// before dispatch, some while it runs) and checks only one run is created.
func TestNoDuplicateRunOnRepeatedStart(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "dup", BaseDir: t.TempDir(), Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "start me once"})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(st)

	// Three starts before the scheduler runs: first queues, the rest are idempotent.
	for i := 0; i < 3; i++ {
		rec := doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/start", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("start #%d status = %d body=%s", i+1, rec.Code, rec.Body.String())
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	// Two more starts while the task is already running.
	for i := 0; i < 2; i++ {
		rec := doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/start", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("running start #%d status = %d body=%s", i+1, rec.Code, rec.Body.String())
		}
	}

	waitCallCount(t, herdr, "agent.start", 1)
	time.Sleep(200 * time.Millisecond)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1: %+v", len(runs), runs)
	}
	if n := len(herdr.callsOf("agent.start")); n != 1 {
		t.Fatalf("agent.start calls = %d, want 1", n)
	}
	if n := len(herdr.callsOf("workspace.create")); n != 1 {
		t.Fatalf("workspace.create calls = %d, want 1", n)
	}
}

// TestFinishedTaskIsNotRedispatched runs a task to done and then lets several
// ticks pass: no new run may appear and no new agent may be started.
func TestFinishedTaskIsNotRedispatched(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "once", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "finish and stay finished")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateDone)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs after done = %d, want 1", len(runs))
	}

	time.Sleep(250 * time.Millisecond)

	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs after extra ticks = %d, want 1", len(runs))
	}
	if n := len(herdr.callsOf("agent.start")); n != 1 {
		t.Fatalf("agent.start calls = %d, want 1", n)
	}
	if n := len(herdr.callsOf("workspace.create")); n != 1 {
		t.Fatalf("workspace.create calls = %d, want 1", n)
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDone {
		t.Fatalf("task state = %s, want done", got.State)
	}
}

// TestSpaceConfigImmediate updates a space's concurrency
// while the scheduler tick is effectively disabled and checks that queued
// tasks start right away instead of waiting for the next tick.
func TestSpaceConfigImmediate(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)
	mod.tick = time.Hour

	sp, err := st.CreateSpace(ctx, Space{
		Name: "reload", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	a := createQueuedTask(t, st, sp.ID, "A")
	b := createQueuedTask(t, st, sp.ID, "B")
	c := createQueuedTask(t, st, sp.ID, "C")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, a.ID, StateRunning)
	if n := totalRuns(t, st, a.ID, b.ID, c.ID); n != 1 {
		t.Fatalf("runs before config change = %d, want 1", n)
	}
	got, err := st.GetSpace(ctx, sp.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.Concurrency = 3
	if _, err := st.UpdateSpace(ctx, got); err != nil {
		t.Fatal(err)
	}

	waitTaskState(t, st, b.ID, StateRunning)
	waitTaskState(t, st, c.ID, StateRunning)
	if n := totalRuns(t, st, a.ID, b.ID, c.ID); n != 3 {
		t.Fatalf("runs after config change = %d, want 3", n)
	}
	if n := maxActiveDuring(t, mod, 50*time.Millisecond); n != 3 {
		t.Fatalf("max active runs = %d, want 3", n)
	}
	waitCallCount(t, herdr, "workspace.create", 3)
}
