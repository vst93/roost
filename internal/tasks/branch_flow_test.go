package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Auto-accept without auto-merge finishes the task without touching the target
// branch; the verified task branch and worktree stay for a manual merge, and
// no feature branch is pushed to the remote.
func TestAutoAcceptWithoutAutoMergeKeepsBranchForManualMerge(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("push initial main: %v", err)
	}
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "accepted.txt"), []byte("accepted\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "auto-accept", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", Isolation: "worktree", AutoSchedule: true, AutoCommit: true,
		AutoPushTarget: true, AutoMerge: false, HumanReview: false, Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Accept without merging")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateDone)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.Integration != "unmerged" || run.Delivery.BranchPushed || run.Delivery.Pushed {
		t.Fatalf("delivery = %+v, want unmerged and not pushed", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main = %s, want untouched %s", got, mainBefore)
	}
	branch := "roost/task-" + task.ID
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("task branch missing after auto accept without merge")
	}
	if got := LocalRefSHA(ctx, bare, branch); got != "" {
		t.Fatalf("remote feature branch = %q, want absent", got)
	}

	body := `{"candidate_sha":"` + run.Delivery.CandidateSHA + `"}`
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got == mainBefore {
		t.Fatal("main did not move after manual merge")
	}
	if _, err := os.Stat(filepath.Join(repo, "accepted.txt")); err != nil {
		t.Fatalf("merged file missing from target checkout: %v", err)
	}
}

// AutoPushTarget pushes the target branch after the merge, not the feature
// branch.
func TestAutoPushTargetPushesMergedBranch(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "target.txt"), []byte("merged\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "target-push", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", Isolation: "worktree", AutoSchedule: true, AutoCommit: true,
		AutoMerge: true, AutoPushTarget: true, HumanReview: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Push after merge")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateDone)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.BranchPushed || !run.Delivery.Pushed || run.Delivery.Integration != "merged" {
		t.Fatalf("delivery = %+v, want branch not pushed, target pushed, merged", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s, want %s", got, run.Delivery.FinalSHA)
	}
	if got := LocalRefSHA(ctx, bare, "roost/task-"+task.ID); got != "" {
		t.Fatalf("remote feature branch = %q, want absent", got)
	}
	if !taskHasEvent(t, st, task.ID, "task.pushed", func(p map[string]any) bool {
		return p["remote"] == "origin" && p["sha"] == run.Delivery.FinalSHA
	}) {
		t.Fatal("target push wrote no task.pushed event")
	}
}

// Turning auto commit off keeps the worktree changes uncommitted and blocks
// auto merge instead of silently committing them.
func TestWorktreeAutoCommitOffLeavesChangesUncommitted(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "draft.txt"), []byte("draft\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "no-commit", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", Isolation: "worktree", AutoSchedule: true, AutoCommit: false,
		AutoMerge: true, AutoPushTarget: true, HumanReview: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Leave work uncommitted")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.Integration != "uncommitted" || run.Delivery.BranchPushed || run.Delivery.Pushed {
		t.Fatalf("delivery = %+v, want uncommitted and not pushed", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main = %s, want untouched %s", got, mainBefore)
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	if status := strings.TrimSpace(gitIn(t, wt, "status", "--porcelain")); !strings.Contains(status, "draft.txt") {
		t.Fatalf("worktree status = %q, want uncommitted draft.txt", status)
	}
	if got := LocalRefSHA(ctx, bare, "roost/task-"+task.ID); got != "" {
		t.Fatalf("remote feature branch = %q, want absent when auto commit is off", got)
	}
}

func TestSpaceBranchFlowSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Auto accept without auto merge is an independent combination.
	body := `{"name":"flow","base_dir":` + javason(t.TempDir()) + `,"agent":"codex","target_branch":"main","isolation":"worktree","auto_commit":true,"auto_merge":false,"auto_push_target":true,"human_review":false}`
	rec := doJSON(t, NewHandler(store), "POST", "/task-spaces", body, nil)
	if rec.Code != 201 {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct{ Space Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	got := created.Space
	if !got.AutoCommit || got.AutoMerge || !got.AutoPushTarget || got.HumanReview {
		t.Fatalf("created flags = %+v, want commit+target push on, merge off and auto accept", got)
	}
	if got.Delivery != "auto" {
		t.Fatalf("created delivery = %q, want auto (no review)", got.Delivery)
	}

	// Review, then merge on acceptance: the independent auto_merge switch can
	// wait for review without losing the automatic merge.
	patch := `{"revision":1,"name":"flow","base_dir":` + javason(got.BaseDir) + `,"agent":"codex","target_branch":"main","isolation":"worktree","auto_commit":false,"auto_merge":true,"auto_push_target":false,"human_review":true}`
	rec = doJSON(t, NewHandler(store), "PATCH", "/task-spaces/"+got.ID, patch, nil)
	if rec.Code != 200 {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	updated, err := store.GetSpace(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.AutoCommit || !updated.AutoMerge || updated.AutoPushTarget || !updated.HumanReview || !updated.ManualAccept {
		t.Fatalf("updated flags = %+v, want manual accept then auto merge", updated)
	}
	if updated.Delivery != "manual" {
		t.Fatalf("updated delivery = %q, want manual", updated.Delivery)
	}

	// Turning review off keeps auto merge on and drops manual acceptance.
	patch = `{"revision":2,"name":"flow","base_dir":` + javason(got.BaseDir) + `,"agent":"codex","target_branch":"main","isolation":"worktree","auto_commit":true,"auto_merge":true,"auto_push_target":true,"human_review":false}`
	rec = doJSON(t, NewHandler(store), "PATCH", "/task-spaces/"+got.ID, patch, nil)
	if rec.Code != 200 {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	updated, err = store.GetSpace(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.AutoCommit || !updated.AutoMerge || !updated.AutoPushTarget || updated.HumanReview || updated.ManualAccept {
		t.Fatalf("updated flags = %+v, want auto accept and merge", updated)
	}
	if updated.Delivery != "auto" {
		t.Fatalf("updated delivery = %q, want auto", updated.Delivery)
	}
}

func javason(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
