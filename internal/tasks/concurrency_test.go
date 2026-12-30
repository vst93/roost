package tasks

import (
	"context"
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

// TestHostConcurrencyLimitHolds checks that two runnable tasks in different
// spaces still respect MaxConcurrency=1: one runs, the other stays queued with
// concurrency:host as its explain reason.
func TestHostConcurrencyLimitHolds(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)

	if err := st.SetHostSettings(ctx, HostSettings{MaxConcurrency: 1}); err != nil {
		t.Fatal(err)
	}
	sp1, err := st.CreateSpace(ctx, Space{
		Name: "one", BaseDir: t.TempDir(), Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sp2, err := st.CreateSpace(ctx, Space{
		Name: "two", BaseDir: t.TempDir(), Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t1 := createQueuedTask(t, st, sp1.ID, "first space task")
	t2 := createQueuedTask(t, st, sp2.ID, "second space task")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)

	var waiting Task
	deadline := time.Now().Add(5 * time.Second)
	for {
		g1, err1 := st.GetTask(ctx, t1.ID)
		g2, err2 := st.GetTask(ctx, t2.ID)
		if err1 != nil || err2 != nil {
			t.Fatalf("get tasks: %v / %v", err1, err2)
		}
		if g1.State == StateRunning && g2.State == StateQueued {
			waiting = g2
			break
		}
		if g2.State == StateRunning && g1.State == StateQueued {
			waiting = g1
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task states = %s / %s, want one running and one queued", g1.State, g2.State)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if n := maxActiveDuring(t, mod, 250*time.Millisecond); n != 1 {
		t.Fatalf("max active runs = %d, want 1", n)
	}
	if n := totalRuns(t, st, t1.ID, t2.ID); n != 1 {
		t.Fatalf("runs created = %d, want 1", n)
	}
	got, err := st.GetTask(ctx, waiting.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateQueued {
		t.Fatalf("waiting task state = %s, want queued", got.State)
	}
	exp, err := explainTask(ctx, st, got)
	if err != nil {
		t.Fatal(err)
	}
	if exp.BlockedReason != "concurrency:host" {
		t.Fatalf("explain blocked_reason = %q, want concurrency:host", exp.BlockedReason)
	}
	if creates := len(herdr.callsOf("workspace.create")); creates != 1 {
		t.Fatalf("workspace.create calls = %d, want 1", creates)
	}
}

// TestSpaceConcurrencyLimitHolds checks that a space with Concurrency=1 runs
// at most one task even when the host allows four and three are queued.
func TestSpaceConcurrencyLimitHolds(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	if err := st.SetHostSettings(ctx, HostSettings{MaxConcurrency: 4}); err != nil {
		t.Fatal(err)
	}
	sp, err := st.CreateSpace(ctx, Space{
		Name: "serial", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, HumanReview: true,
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

	if err := st.SetHostSettings(ctx, HostSettings{MaxConcurrency: 4}); err != nil {
		t.Fatal(err)
	}
	sp, err := st.CreateSpace(ctx, Space{
		Name: "reload", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, HumanReview: true,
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
