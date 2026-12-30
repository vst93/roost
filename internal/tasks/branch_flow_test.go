package tasks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Auto push moves only the run's feature branch; the target branch is pushed
// later, and only when AutoPushTarget is enabled.
func TestAutoPushPushesFeatureBranchWithoutTarget(t *testing.T) {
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
		if err := os.WriteFile(filepath.Join(workDir, "feature.txt"), []byte("feature\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "feature-push", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", Isolation: "worktree", AutoSchedule: true, AutoCommit: true,
		AutoPush: true, AutoMerge: true, AutoPushTarget: false, HumanReview: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Push the feature branch")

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
	branch := "roost/task-" + task.ID
	if !run.Delivery.BranchPushed || run.Delivery.Pushed || run.Delivery.Integration != "merged" {
		t.Fatalf("delivery = %+v, want branch pushed, target not pushed, merged", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/"+branch)); got != run.Delivery.SourceSHA {
		t.Fatalf("remote feature branch = %s, want %s", got, run.Delivery.SourceSHA)
	}
	// The merge is local because AutoPushTarget is off.
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != mainBefore {
		t.Fatalf("remote main = %s, want unchanged %s", got, mainBefore)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != run.Delivery.FinalSHA {
		t.Fatalf("local main = %s, want merged %s", got, run.Delivery.FinalSHA)
	}
	if !taskHasEvent(t, st, task.ID, "task.branch_pushed", func(p map[string]any) bool {
		return p["remote"] == "origin" && p["branch"] == branch && p["sha"] == run.Delivery.SourceSHA
	}) {
		t.Fatal("auto push wrote no task.branch_pushed event")
	}
}

// AutoPushTarget pushes the target branch after the merge, independently from
// the feature-branch push.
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
		AutoPush: false, AutoMerge: true, AutoPushTarget: true, HumanReview: false,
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
		t.Fatalf("remote feature branch = %q, want absent when AutoPush is off", got)
	}
	if !taskHasEvent(t, st, task.ID, "task.pushed", func(p map[string]any) bool {
		return p["remote"] == "origin" && p["sha"] == run.Delivery.FinalSHA
	}) {
		t.Fatal("target push wrote no task.pushed event")
	}
}

// Turning auto commit off keeps the worktree changes uncommitted and blocks
// auto push and auto merge instead of silently committing them.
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
		AutoPush: true, AutoMerge: true, AutoPushTarget: true, HumanReview: false,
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

	body := `{"name":"flow","base_dir":` + javason(t.TempDir()) + `,"agent":"codex","target_branch":"main","isolation":"worktree","auto_commit":true,"auto_push":true,"auto_merge":false,"auto_push_target":true}`
	rec := doJSON(t, NewHandler(store), "POST", "/task-spaces", body, nil)
	if rec.Code != 201 {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct{ Space Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	got := created.Space
	if !got.AutoCommit || !got.AutoPush || got.AutoMerge || !got.AutoPushTarget {
		t.Fatalf("created flags = %+v, want commit+feature push+target push on and merge off", got)
	}
	if got.Delivery != "manual" || !got.HumanReview {
		t.Fatalf("created delivery = %q human_review=%v, want manual review", got.Delivery, got.HumanReview)
	}

	// Updating with explicit false/true values must stay independent.
	patch := `{"revision":1,"name":"flow","base_dir":` + javason(got.BaseDir) + `,"agent":"codex","target_branch":"main","isolation":"worktree","auto_commit":false,"auto_push":false,"auto_merge":true,"auto_push_target":false}`
	rec = doJSON(t, NewHandler(store), "PATCH", "/task-spaces/"+got.ID, patch, nil)
	if rec.Code != 200 {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	updated, err := store.GetSpace(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.AutoCommit || updated.AutoPush || !updated.AutoMerge || updated.AutoPushTarget {
		t.Fatalf("updated flags = %+v, want only auto merge on", updated)
	}
	if updated.Delivery != "auto" || updated.HumanReview {
		t.Fatalf("updated delivery = %q human_review=%v, want auto merge", updated.Delivery, updated.HumanReview)
	}
}

func javason(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
