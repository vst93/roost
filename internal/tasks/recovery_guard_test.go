package tasks

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stopping a running task parks it in review and preserves the worktree,
// branch and agent changes instead of canceling and cleaning them up.
func TestStopRunningTaskPreservesWorkInReview(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "stop", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Pause safely")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	waitTaskState(t, st, task.ID, StateRunning)

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/stop", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"review"`) {
		t.Fatalf("stop status=%d body=%s", rec.Code, rec.Body.String())
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil || got.State != StateReview {
		t.Fatalf("task after stop = %+v err=%v, want review", got, err)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v, want 1", runs, err)
	}
	if runs[0].State != RunReview || runs[0].Phase != "stopped" {
		t.Fatalf("run after stop = %+v, want review/stopped", runs[0])
	}
	if runs[0].Delivery.Integration != "unmerged" || runs[0].Delivery.CandidateSHA == "" {
		t.Fatalf("delivery after stop = %+v, want unmerged candidate", runs[0].Delivery)
	}
	wt := filepath.Join(mod.dir, "worktrees", sp.ID, task.ID)
	if _, err := os.Stat(filepath.Join(wt, "agent-change.txt")); err != nil {
		t.Fatalf("worktree or agent change lost after stop: %v", err)
	}
	if !HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("task branch deleted by stop")
	}
	if out := strings.TrimSpace(gitIn(t, repo, "show", "roost/task-"+task.ID+":agent-change.txt")); out != "x" {
		t.Fatalf("committed snapshot = %q, want x", out)
	}
	if hasEventKind(t, st, task.ID, "cleanup.done") {
		t.Fatal("stop wrote cleanup.done")
	}
	if opens := herdr.callsOf("workspace.close"); len(opens) != 0 {
		t.Fatalf("stop closed the workspace %d times", len(opens))
	}
}

// cancel on an integrating task is guarded: the branch and worktree are kept
// and the task moves to review rather than being discarded.
func TestCancelIntegratingParksReviewAndPreservesSite(t *testing.T) {
	ctx := context.Background()
	repo, base := initRepoWithCommit(t)
	_, sock := newFakeHerdrState(t)
	st, mod, dir := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "integrating", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Stuck finishing"})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateIntegrating} {
		if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if _, err := CreateWorktree(ctx, repo, wt, branch, base); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "keep.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunRunning, Phase: "integrating",
		Workspace: Workspace{Path: wt, Branch: branch, BaseSHA: base, WorkspaceID: "ws_keep", Kind: "worktree"},
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/cancel", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"review"`) {
		t.Fatalf("cancel integrating status=%d body=%s", rec.Code, rec.Body.String())
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].State != RunReview || runs[0].Phase != "stopped" {
		t.Fatalf("run after guarded cancel = %+v, want review/stopped", runs[0])
	}
	if runs[0].Delivery.Integration != "unmerged" || runs[0].Delivery.CandidateSHA == "" {
		t.Fatalf("delivery = %+v, want unmerged candidate", runs[0].Delivery)
	}
	if _, err := os.Stat(filepath.Join(wt, "keep.txt")); err != nil {
		t.Fatalf("worktree lost after guarded cancel: %v", err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("branch lost after guarded cancel")
	}
	if out := strings.TrimSpace(gitIn(t, repo, "show", branch+":keep.txt")); out != "keep" {
		t.Fatalf("branch snapshot = %q, want keep", out)
	}
	if hasEventKind(t, st, task.ID, "cleanup.done") {
		t.Fatal("guarded cancel wrote cleanup.done")
	}
}

// the periodic safety sweep hands an integrating task with no finish worker
// back to review with its branch/worktree preserved.
func TestMaintainRecoversStaleIntegratingToReview(t *testing.T) {
	ctx := context.Background()
	repo, base := initRepoWithCommit(t)
	_, sock := newFakeHerdrState(t)
	st, mod, dir := startScheduler(t, sock)
	mod.staleGrace = 0

	sp, err := st.CreateSpace(ctx, Space{
		Name: "sweep", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Stale integrating"})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateIntegrating} {
		if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if _, err := CreateWorktree(ctx, repo, wt, branch, base); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "saved.txt"), []byte("saved\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunRunning, Phase: "integrating",
		Workspace: Workspace{Path: wt, Branch: branch, BaseSHA: base, WorkspaceID: "ws_stale", Kind: "worktree"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Age the run so the sweep sees it as stale even with a default clock.
	if _, err := st.db.ExecContext(ctx, `UPDATE runs SET updated_at = ? WHERE id = ?`,
		formatTime(nowUTC().Add(-time.Minute)), run.ID); err != nil {
		t.Fatal(err)
	}

	mod.maintain(ctx)

	got, err := st.GetTask(ctx, task.ID)
	if err != nil || got.State != StateReview {
		t.Fatalf("task after sweep = %+v err=%v, want review", got, err)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].State != RunReview {
		t.Fatalf("runs after sweep = %+v err=%v, want review", runs, err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("sweep deleted branch")
	}
	if _, err := os.Stat(filepath.Join(wt, "saved.txt")); err != nil {
		t.Fatalf("sweep lost worktree: %v", err)
	}
	if out := strings.TrimSpace(gitIn(t, repo, "show", branch+":saved.txt")); out != "saved" {
		t.Fatalf("sweep snapshot = %q, want saved", out)
	}
	if !taskHasEvent(t, st, task.ID, "task.stopped", func(p map[string]any) bool {
		auto, _ := p["auto"].(bool)
		return auto
	}) {
		t.Fatal("sweep wrote no auto task.stopped event")
	}
	if hasEventKind(t, st, task.ID, "cleanup.done") {
		t.Fatal("sweep wrote cleanup.done")
	}
}

// a slow verify hook no longer freezes the scheduler in integrating forever:
// the periodic sweep cancels it and parks the task in review with work intact.
func TestMaintainStopsHungIntegration(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)
	mod.integrationGrace = 150 * time.Millisecond
	mod.maintainEvery = 30 * time.Millisecond
	mod.staleGrace = 0

	sp, err := st.CreateSpace(ctx, Space{
		Name: "hung", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
		Hooks: Hooks{Verify: "exec sleep 5"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Slow verify")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateIntegrating)

	got := waitTaskState(t, st, task.ID, StateReview)
	if got.State != StateReview {
		t.Fatalf("task after hung integration = %s, want review", got.State)
	}
	wt := filepath.Join(mod.dir, "worktrees", sp.ID, task.ID)
	if _, err := os.Stat(filepath.Join(wt, "agent-change.txt")); err != nil {
		t.Fatalf("worktree lost by hung integration sweep: %v", err)
	}
	if !HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("branch lost by hung integration sweep")
	}
	if hasEventKind(t, st, task.ID, "cleanup.done") {
		t.Fatal("hung integration sweep wrote cleanup.done")
	}
}

// herdr's cleared/exited statuses and a pane that fell back to an empty shell
// all count as the agent finishing instead of leaving the task running.
func TestPollDetectsFinishedAgentVariants(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*fakeHerdrState)
	}{
		{name: "clear", mutate: func(h *fakeHerdrState) { h.setStatus("clear") }},
		{name: "exited shell", mutate: func(h *fakeHerdrState) {
			h.mu.Lock()
			defer h.mu.Unlock()
			for i := range h.panes {
				h.panes[i].Agent = ""
				h.panes[i].AgentStatus = ""
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo, _ := initRepoWithCommit(t)
			herdr, sock := newFakeHerdrState(t)
			herdr.writeOnPrompt()
			st, mod, _ := startScheduler(t, sock)

			sp, err := st.CreateSpace(ctx, Space{
				Name: "detect", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
				Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			task := createQueuedTask(t, st, sp.ID, "Finished later")

			runCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			mod.Start(runCtx)
			defer mod.Close()

			waitPrompted(t, herdr)
			waitTaskState(t, st, task.ID, StateRunning)
			tc.mutate(herdr)
			waitTaskState(t, st, task.ID, StateReview)
		})
	}
}

// an agent that stops on an input dialog mid-run moves the task to blocked
// with its worktree preserved instead of sitting in running forever.
func TestPollBlocksAgentWaitingForInput(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, dir := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "blocked", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Needs approval")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	waitTaskState(t, st, task.ID, StateRunning)
	herdr.setStatus("blocked")
	waitTaskState(t, st, task.ID, StateBlocked)

	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	if _, err := os.Stat(filepath.Join(wt, "agent-change.txt")); err != nil {
		t.Fatalf("worktree lost after mid-run block: %v", err)
	}
	if !HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("branch lost after mid-run block")
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 || !strings.Contains(runs[0].Error, "waiting for input") {
		t.Fatalf("runs = %+v err=%v, want waiting-for-input failure", runs, err)
	}
}
