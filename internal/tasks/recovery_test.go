package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBootMarksOrphanRunInterruptedWithoutAutoRetry(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, AutoRetry: true, AutoCommit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Orphan")
	if _, err := st.TransitionTask(ctx, task.ID, StateRunning); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, Run{
		TaskID:  task.ID,
		State:   RunRunning,
		Phase:   "running",
		Session: SessionRef{PaneID: "pn_gone", Agent: "codex"},
	})
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateBlocked)
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].ID != run.ID || runs[0].State != RunInterrupted {
		t.Fatalf("run = %+v, want interrupted", runs[0])
	}
	if runs[0].Error != "interrupted: roostd restarted while the run was active" {
		t.Fatalf("run error = %q", runs[0].Error)
	}

	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	sawInterrupted := false
	for _, ev := range events {
		if ev.Kind != "run.interrupted" {
			continue
		}
		sawInterrupted = true
		raw, _ := json.Marshal(ev.Payload)
		var p struct {
			Reason        string `json:"reason"`
			PreviousState string `json:"previous_state"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Reason == "" || p.PreviousState != "running" {
			t.Fatalf("run.interrupted payload = %+v", p)
		}
	}
	if !sawInterrupted {
		t.Fatalf("missing run.interrupted event: %+v", events)
	}

	// No automatic retry: the task stays blocked and no new run appears over
	// several ticks even though auto_retry is on.
	time.Sleep(150 * time.Millisecond)
	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs after ticks = %+v err=%v, want 1", runs, err)
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil || got.State != StateBlocked {
		t.Fatalf("task = %+v err=%v, want blocked", got, err)
	}
	if prompts := herdr.callsOf("agent.prompt"); len(prompts) != 0 {
		t.Fatalf("interrupted run was re-executed: %+v", prompts)
	}
}

func TestBootKeepsRunningRunObserved(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Still working")
	if _, err := st.TransitionTask(ctx, task.ID, StateRunning); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, Run{
		TaskID:  task.ID,
		State:   RunRunning,
		Phase:   "running",
		Session: SessionRef{PaneID: "pn_manual", Agent: "codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	herdr.addPane("pn_manual")
	herdr.setStatus("working")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	time.Sleep(150 * time.Millisecond)
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].ID != run.ID || runs[0].State != RunRunning {
		t.Fatalf("run = %+v, want running", runs[0])
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil || got.State != StateRunning {
		t.Fatalf("task = %+v err=%v, want running", got, err)
	}
}

func TestInterruptedRunNotAutoRetried(t *testing.T) {
	ctx := context.Background()
	_, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, AutoRetry: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Interrupted")
	if _, err := st.TransitionTask(ctx, task.ID, StateRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, task.ID, StateBlocked); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		run  Run
	}{
		{"interrupted state", Run{TaskID: task.ID, State: RunInterrupted, Error: "interrupted: roostd restarted while the run was active"}},
		{"interrupted error prefix", Run{TaskID: task.ID, State: RunFailed, Error: "interrupted: something"}},
	} {
		r := tc.run
		if mod.autoRetry(ctx, &r, task, "reason", "note", true) {
			t.Fatalf("%s: autoRetry returned true", tc.name)
		}
	}
	r := Run{TaskID: task.ID, State: RunInterrupted}
	if mod.autoRetryInfra(ctx, &r, errors.New("interrupted: boom")) {
		t.Fatal("autoRetryInfra returned true for interrupted error")
	}

	got, err := st.GetTask(ctx, task.ID)
	if err != nil || got.State != StateBlocked {
		t.Fatalf("task = %+v err=%v, want blocked", got, err)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind == "task.retry" || strings.Contains(ev.Kind, "retry") {
			t.Fatalf("unexpected retry event: %+v", ev)
		}
	}
}

func TestModuleStartTwiceIsNoop(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "One loop only")

	ctx1, cancel1 := context.WithCancel(ctx)
	defer cancel1()
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()

	mod.Start(ctx1)
	mod.Start(ctx2)
	mod.mu.Lock()
	started := mod.started
	mod.mu.Unlock()
	if !started {
		t.Fatal("module not marked started")
	}

	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateReview)

	done := make(chan struct{})
	go func() {
		_ = mod.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung after duplicate Start")
	}
	if prompts := herdr.callsOf("agent.prompt"); len(prompts) != 1 {
		t.Fatalf("agent.prompt calls = %d, want 1", len(prompts))
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v, want 1", runs, err)
	}
}

func TestBootKeepsPromptingRunWhenPaneIsAlreadyWorking(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "direct", AutoCommit: true, AutoSchedule: true, Delivery: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Follow-up already accepted")
	if _, err := st.TransitionTask(ctx, task.ID, StateRunning); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, Run{
		TaskID:  task.ID,
		State:   RunRunning,
		Phase:   "prompting",
		Session: SessionRef{PaneID: "pn_manual", Agent: "codex"},
		Workspace: Workspace{
			Path: repo, Branch: "main", Kind: "direct",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	herdr.addPane("pn_manual")
	herdr.setStatus("working")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	// Working pane proves the prompt was accepted: keep observing instead of
	// interrupting the run as delivery uncertain.
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := st.GetTask(ctx, task.ID)
		if err == nil && got.State == StateBlocked {
			t.Fatal("working follow-up run was interrupted and blocked")
		}
		r, rerr := mod.getRun(ctx, run.ID)
		if rerr == nil && r.Phase == "running" && r.State == RunRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run phase = %q state = %q, want running/observing", r.Phase, r.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateDone)
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind == "run.interrupted" {
			t.Fatalf("working follow-up was interrupted: %+v", ev)
		}
	}
}
