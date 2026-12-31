package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// recordingHerdr is a fake herdr that records calls and lets the agent write
// into the worktree the prompt names before going idle.
func recordingHerdr(t *testing.T, onPrompt func(workDir string)) (*fakeHerdrState, string) {
	t.Helper()
	st := &fakeHerdrState{}
	workDirOf := func(text string) string {
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "Work directory: ") {
				return strings.TrimSpace(strings.TrimPrefix(line, "Work directory: "))
			}
		}
		return ""
	}
	sock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.calls = append(st.calls, herdrSeen{method, params})
		switch method {
		case "pane.list":
			return map[string]any{"panes": append([]herdrPane(nil), st.panes...)}, nil
		case "workspace.create":
			st.next++
			ws, pn := "ws_"+itoa(st.next), "pn_"+itoa(st.next)
			st.panes = append(st.panes, herdrPane{PaneID: pn, WorkspaceID: ws, Agent: "codex", AgentStatus: "running"})
			return map[string]any{
				"workspace": map[string]any{"workspace_id": ws},
				"root_pane": map[string]any{"pane_id": pn},
			}, nil
		case "agent.start", "workspace.close":
			return map[string]any{"ok": true}, nil
		case "agent.prompt":
			text, _ := params["text"].(string)
			if onPrompt != nil {
				onPrompt(workDirOf(text))
			}
			for i := range st.panes {
				if st.panes[i].PaneID == params["target"] {
					st.panes[i].AgentStatus = "idle"
				}
			}
			return map[string]any{"ok": true}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	return st, sock
}

func waitEventKind(t *testing.T, st *Store, taskID, kind string) Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		events, _, err := st.ListEvents(context.Background(), EventFilter{TaskID: taskID, Limit: 500})
		if err == nil {
			for _, ev := range events {
				if ev.Kind == kind {
					return ev
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s event for task %s", kind, taskID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func hasEventKind(t *testing.T, st *Store, taskID, kind string) bool {
	t.Helper()
	events, _, err := st.ListEvents(context.Background(), EventFilter{TaskID: taskID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

func TestCleanupAfterDone(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := recordingHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "done.txt"), []byte("done\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "auto", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, AutoMerge: true, HumanReview: false,
		Hooks: Hooks{Verify: "test -f done.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Write done.txt")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateDone)
	waitEventKind(t, st, task.ID, "cleanup.done")

	if calls := herdr.callsOf("workspace.close"); len(calls) == 0 {
		t.Fatal("fake herdr never received workspace.close")
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree %s still present: %v", wt, err)
	}
	if out := strings.TrimSpace(gitIn(t, repo, "branch", "--list", "roost/task-"+task.ID)); out != "" {
		t.Fatalf("branch left behind: %q", out)
	}
}

func TestCleanupKeepsDirtyWorktree(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	st, mod, dir := startScheduler(t, "")
	sp, err := st.CreateSpace(ctx, Space{
		Name: "dirty", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Dirty cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if _, err := CreateWorktree(ctx, repo, wt, branch, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "untracked.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateReview, StateDone} {
		if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	run, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunDone, Workspace: Workspace{Path: wt, Branch: branch}})
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitEventKind(t, st, task.ID, "cleanup.failed")
	if hasEventKind(t, st, task.ID, "cleanup.done") {
		t.Fatal("cleanup.done written for a dirty worktree")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("dirty worktree was removed: %v", err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("branch deleted even though cleanup failed")
	}
	if got := mod.cleanupStatus(ctx, run.ID); got != "cleanup.failed" {
		t.Fatalf("cleanup status = %q, want cleanup.failed", got)
	}
}

func TestCancelStopsRunning(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "cancel", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Stop me")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	waitTaskState(t, st, task.ID, StateRunning)

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/cancel", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"canceled"`) {
		t.Fatalf("cancel status=%d body=%s", rec.Code, rec.Body.String())
	}
	got, err := st.GetTask(ctx, task.ID)
	if err != nil || got.State != StateCanceled {
		t.Fatalf("task = %+v err=%v", got, err)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].State != RunCanceled {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}

	herdr.setStatus("idle")
	time.Sleep(200 * time.Millisecond)
	if got, err := st.GetTask(ctx, task.ID); err != nil || got.State != StateCanceled {
		t.Fatalf("task after idle = %+v err=%v, want canceled", got, err)
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still there after cancel (err=%v)", err)
	}
	if HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("branch still there after cancel")
	}
	if closes := herdr.callsOf("workspace.close"); len(closes) == 0 {
		t.Fatal("cancel did not close the workspace")
	}
	if !hasEventKind(t, st, task.ID, "cleanup.done") {
		t.Fatal("cancel wrote no cleanup.done event")
	}
	var sawCanceledRunState bool
	events, _, _ := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	for _, ev := range events {
		if ev.Kind != "run.state" {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		var p struct{ To string }
		_ = json.Unmarshal(raw, &p)
		if p.To == "canceled" {
			sawCanceledRunState = true
		}
	}
	if !sawCanceledRunState {
		t.Fatal("no run.state canceled event")
	}
}

func TestCleanupDeletesBranchMergedIntoLocalTarget(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)

	// A remote whose origin/main is behind the local target branch.
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("PushBranch: %v", err)
	}
	gitIn(t, repo, "fetch", "origin")
	if err := os.WriteFile(filepath.Join(repo, "local.txt"), []byte("local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := CommitAll(ctx, repo, "local only"); err != nil || !committed {
		t.Fatalf("CommitAll = (%v, %v)", committed, err)
	}

	st, mod, dir := startScheduler(t, "")
	sp, err := st.CreateSpace(ctx, Space{
		Name: "remote", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Merged locally"})
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if _, err := CreateWorktree(ctx, repo, wt, branch, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "task.txt"), []byte("task\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := CommitAll(ctx, wt, "task work"); err != nil || !committed {
		t.Fatalf("CommitAll = (%v, %v)", committed, err)
	}
	integ := filepath.Join(dir, "integ")
	if err := EnsureDetachedWorktree(ctx, repo, integ, "main"); err != nil {
		t.Fatal(err)
	}
	mergeSHA, err := MergeInto(ctx, integ, branch, "merge task")
	if err != nil {
		t.Fatal(err)
	}
	if err := FastForwardRef(ctx, repo, "main", mergeSHA); err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateReview, StateDone} {
		if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunDone, Workspace: Workspace{Path: wt, Branch: branch}}); err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitEventKind(t, st, task.ID, "cleanup.done")
	if hasEventKind(t, st, task.ID, "cleanup.failed") {
		t.Fatal("cleanup.failed written although the branch is merged into the local target")
	}
	if HasBranch(ctx, repo, branch) {
		t.Fatal("branch merged into local target was not deleted")
	}
}

func TestCleanupKeepsUnmergedBranch(t *testing.T) {
	for _, integration := range []string{"", "unmerged", "conflict"} {
		t.Run("integration="+integration, func(t *testing.T) {
			ctx := context.Background()
			repo, _ := initRepoWithCommit(t)
			st, mod, dir := startScheduler(t, "")
			sp, err := st.CreateSpace(ctx, Space{
				Name: "unmerged", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Unmerged"})
			if err != nil {
				t.Fatal(err)
			}
			wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
			branch := "roost/task-" + task.ID
			if _, err := CreateWorktree(ctx, repo, wt, branch, "main"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(wt, "task.txt"), []byte("task\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, committed, err := CommitAll(ctx, wt, "unmerged work"); err != nil || !committed {
				t.Fatalf("CommitAll = (%v, %v)", committed, err)
			}
			for _, to := range []State{StateQueued, StateRunning, StateReview, StateDone} {
				if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunDone,
				Workspace: Workspace{Path: wt, Branch: branch},
				Delivery:  Delivery{Integration: integration}}); err != nil {
				t.Fatal(err)
			}

			runCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			mod.Start(runCtx)
			defer mod.Close()
			mod.reconcileCleanup(ctx)

			if hasEventKind(t, st, task.ID, "cleanup.failed") {
				t.Fatal("cleanup.failed written for an unmerged branch")
			}
			if hasEventKind(t, st, task.ID, "cleanup.done") {
				t.Fatal("cleanup.done written for an unmerged branch")
			}
			if _, err := os.Stat(wt); err != nil {
				t.Fatalf("unmerged worktree was removed: %v", err)
			}
			if !HasBranch(ctx, repo, branch) {
				t.Fatal("unmerged branch was deleted")
			}
		})
	}
}

// A vanished herdr workspace must not keep a merged run's worktree and branch
// from being cleaned up or spam cleanup.failed on every sweep.
func TestCleanupIgnoresMissingHerdrWorkspace(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		if method == "workspace.close" {
			return nil, map[string]any{"code": "workspace_not_found", "message": "workspace wX not found"}
		}
		return map[string]any{"ok": true}, nil
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "gone-ws", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Gone workspace"})
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if _, err := CreateWorktree(ctx, repo, wt, branch, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "merged.txt"), []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := CommitAll(ctx, wt, "merged work"); err != nil || !committed {
		t.Fatalf("CommitAll = (%v, %v)", committed, err)
	}
	gitIn(t, repo, "merge", "--no-ff", branch, "-m", "merge task")
	mergeSHA := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main"))
	if mergeSHA == mainBefore {
		t.Fatal("merge did not move main")
	}
	for _, to := range []State{StateQueued, StateRunning, StateDone} {
		if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunDone,
		Workspace: Workspace{Path: wt, Branch: branch, WorkspaceID: "wX"},
		Delivery:  Delivery{Integration: "merged", TargetBranch: "main", FinalSHA: mergeSHA}}); err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitEventKind(t, st, task.ID, "cleanup.done")
	if hasEventKind(t, st, task.ID, "cleanup.failed") {
		t.Fatal("missing herdr workspace failed cleanup")
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("merged worktree still present (err=%v)", err)
	}
	if HasBranch(ctx, repo, branch) {
		t.Fatal("merged branch still present")
	}
}

func TestCleanupNoneDeliveryDeletesUnmergedBranch(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	_, sock := recordingHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "answer.txt"), []byte("42\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "none", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, Delivery: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "No delivery")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateDone)
	waitEventKind(t, st, task.ID, "cleanup.done")
	if hasEventKind(t, st, task.ID, "cleanup.failed") {
		t.Fatal("delivery none cleanup wrote cleanup.failed")
	}
	if HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("delivery none left its unmerged task branch behind")
	}
	if _, err := os.Stat(filepath.Join(dir, "worktrees", sp.ID, task.ID)); !os.IsNotExist(err) {
		t.Fatalf("delivery none left its worktree behind (err=%v)", err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s, want %s", got, mainBefore)
	}
}

func TestReconcileRetriesFailedBranchDelete(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	// HEAD on another branch makes the old git branch -d check fail.
	gitIn(t, repo, "checkout", "-b", "work")
	_, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "retry", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Already merged"})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateDone} {
		task, err = st.TransitionTask(ctx, task.ID, to)
		if err != nil {
			t.Fatal(err)
		}
	}
	branch := "roost/task-" + task.ID
	gitIn(t, repo, "branch", branch, "main")
	run, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunDone, Delivery: Delivery{
		Integration: "merged", TargetBranch: "main", FinalSHA: mainBefore,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddEvent(ctx, Event{
		Kind: "cleanup.failed", SpaceID: sp.ID, TaskID: task.ID, RunID: run.ID,
		Payload: map[string]any{"step": "delete_branch", "error": "branch is not fully merged"},
	}); err != nil {
		t.Fatal(err)
	}

	mod.reconcileCleanup(ctx)

	if HasBranch(ctx, repo, branch) {
		t.Fatal("reconcile did not retry cleanup of a merged branch")
	}
	if got := mod.cleanupStatus(ctx, run.ID); got != "cleanup.done" {
		t.Fatalf("cleanup status = %q, want cleanup.done after retry", got)
	}
}
