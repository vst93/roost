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

func hygieneTestRepo(t *testing.T) (string, string) {
	t.Helper()
	dir, sha := initRepoWithCommit(t)
	return dir, sha
}

// branchWithCommit creates a local branch from main with one extra commit.
func branchWithCommit(t *testing.T, repo, branch, file, content string) string {
	t.Helper()
	gitIn(t, repo, "checkout", "-q", "-b", branch, "main")
	if err := os.WriteFile(filepath.Join(repo, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-m", "work on "+branch)
	sha := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	gitIn(t, repo, "checkout", "-q", "main")
	return sha
}

func hygieneTestModule(t *testing.T) (*Store, *Module, Space, string) {
	t.Helper()
	repo, _ := hygieneTestRepo(t)
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mod := NewModule(st, t.TempDir(), "")
	sp, err := st.CreateSpace(context.Background(), Space{
		Name: "demo", BaseDir: repo, Agent: "codex", TargetBranch: "main",
		Concurrency: 2, Isolation: "worktree", AutoCommit: true, AutoSchedule: true, Delivery: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, mod, sp, repo
}

func TestHygieneScanListsUnmergedBranchesAndWorktrees(t *testing.T) {
	st, mod, sp, repo := hygieneTestModule(t)
	ctx := context.Background()

	branchWithCommit(t, repo, "feature/merged", "merged.txt", "done\n")
	gitIn(t, repo, "merge", "--no-ff", "--no-edit", "feature/merged")

	unmerged := branchWithCommit(t, repo, "feature/wip", "wip.txt", "todo\n")

	// A task branch whose task record still exists.
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "task work"})
	if err != nil {
		t.Fatal(err)
	}
	taskBranch := "roost/task-" + task.ID
	branchWithCommit(t, repo, taskBranch, "task.txt", "task work\n")
	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, taskBranch, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "dirty.txt"), []byte("uncommitted\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// An orphaned roost branch with no task record.
	orphan := branchWithCommit(t, repo, "roost/task-tk_gone", "gone.txt", "gone\n")

	if _, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunDone, Workspace: Workspace{Path: wt, Branch: taskBranch, Kind: "worktree"}}); err != nil {
		t.Fatal(err)
	}

	report, err := mod.HygieneScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Spaces) != 1 || report.Spaces[0].Error != "" {
		t.Fatalf("spaces = %+v", report.Spaces)
	}
	hs := report.Spaces[0]
	byName := map[string]HygieneBranch{}
	for _, b := range hs.Branches {
		byName[b.Name] = b
	}
	if _, ok := byName["feature/merged"]; ok {
		t.Fatal("merged branch was listed")
	}
	if _, ok := byName["main"]; ok {
		t.Fatal("target branch was listed")
	}
	if b := byName["feature/wip"]; b.SHA != unmerged || b.Ahead != 1 || b.TaskID != "" || b.RoostOwned {
		t.Fatalf("feature/wip = %+v", b)
	}
	if b := byName[taskBranch]; b.TaskID != task.ID || b.TaskNumber != task.Number || b.TaskTitle != "task work" || b.Worktree != wt || b.Ahead != 1 {
		t.Fatalf("task branch = %+v", b)
	}
	if b := byName["roost/task-tk_gone"]; !b.Orphan || !b.RoostOwned || b.SHA != orphan {
		t.Fatalf("orphan branch = %+v", b)
	}
	var foundMain, foundTask, foundDirty bool
	for _, w := range hs.Worktrees {
		if w.Path == repo && w.Main && w.Branch == "main" {
			foundMain = true
		}
		if cleanDir(w.Path) == cleanDir(wt) && w.TaskID == task.ID && w.Branch == taskBranch {
			foundTask = true
			foundDirty = w.Dirty && w.Changes == 1
		}
	}
	if !foundMain || !foundTask || !foundDirty {
		t.Fatalf("worktrees = %+v (main=%v task=%v dirty=%v)", hs.Worktrees, foundMain, foundTask, foundDirty)
	}

	// The HTTP endpoint returns the same report shape.
	rec := doJSON(t, mod.Handler(), http.MethodGet, "/task-hygiene", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /task-hygiene = %d %s", rec.Code, rec.Body.String())
	}
	var got HygieneReport
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Spaces) != 1 || len(got.Spaces[0].Branches) != len(hs.Branches) {
		t.Fatalf("http report = %+v", got)
	}
}

func TestHygieneMergeLooseBranchAndConflict(t *testing.T) {
	_, mod, sp, repo := hygieneTestModule(t)
	ctx := context.Background()
	branchWithCommit(t, repo, "feature/ok", "ok.txt", "ok\n")
	res, err := mod.MergeHygieneBranch(ctx, sp.ID, "feature/ok")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !res.Merged || res.Conflict || res.MergeSHA == "" {
		t.Fatalf("result = %+v", res)
	}
	if got := gitIn(t, repo, "show", "main:ok.txt"); !strings.Contains(got, "ok") {
		t.Fatalf("main:ok.txt = %q", got)
	}
	if !IsAncestor(ctx, repo, "refs/heads/feature/ok", "refs/heads/main") {
		t.Fatal("branch is not merged into main")
	}

	// A branch that conflicts with a newer main commit.
	branchWithCommit(t, repo, "feature/conflict", "a.txt", "branch side\n")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("main side\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-m", "advance main")
	before := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main"))

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/task-hygiene/merge",
		`{"space_id":"`+sp.ID+`","branch":"feature/conflict"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge conflict status = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Result HygieneMergeResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Result.Conflict || body.Result.Merged || len(body.Result.Files) == 0 {
		t.Fatalf("conflict result = %+v", body.Result)
	}
	if body.Result.Files[0] != "a.txt" {
		t.Fatalf("conflict files = %v", body.Result.Files)
	}
	if after := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); after != before {
		t.Fatalf("target moved on conflict: %s -> %s", before, after)
	}
	if status := strings.TrimSpace(gitIn(t, repo, "status", "--porcelain")); status != "" {
		t.Fatalf("main worktree left dirty: %q", status)
	}
}

func TestHygieneMergeTaskBranchUsesDelivery(t *testing.T) {
	st, mod, sp, repo := hygieneTestModule(t)
	ctx := context.Background()
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "review me"})
	if err != nil {
		t.Fatal(err)
	}
	branch := "roost/task-" + task.ID
	sha := branchWithCommit(t, repo, branch, "task.txt", "task\n")
	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, branch, "main"); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunReview,
		Workspace: Workspace{Path: wt, Branch: branch, BaseSHA: sha, Kind: "worktree"},
		Delivery:  Delivery{SourceSHA: sha, CandidateSHA: sha, Integration: "unmerged", TargetBranch: "main"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = run
	if _, err := st.TransitionTask(ctx, task.ID, StateQueued); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, task.ID, StateRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, task.ID, StateReview); err != nil {
		t.Fatal(err)
	}

	res, err := mod.MergeHygieneBranch(ctx, sp.ID, branch)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !res.Merged || res.Conflict || res.TaskID != task.ID {
		t.Fatalf("result = %+v", res)
	}
	done, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != StateDone {
		t.Fatalf("task state = %s, want done", done.State)
	}
	if got := gitIn(t, repo, "show", "main:task.txt"); !strings.Contains(got, "task") {
		t.Fatalf("main:task.txt = %q", got)
	}
}

func TestHygieneResolveConflictAdoptsLooseBranch(t *testing.T) {
	st, mod, sp, repo := hygieneTestModule(t)
	ctx := context.Background()
	sha := branchWithCommit(t, repo, "someone/feature", "feature.txt", "feature\n")
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/task-hygiene/resolve_conflict",
		`{"space_id":"`+sp.ID+`","branch":"someone/feature","note":"merge conflict: a.txt"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Task Task `json:"task"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Task.ID == "" || body.Task.State != StateQueued || body.Task.SpaceID != sp.ID {
		t.Fatalf("task = %+v", body.Task)
	}
	adopted := "roost/task-" + body.Task.ID
	if got := LocalRefSHA(ctx, repo, adopted); got != sha {
		t.Fatalf("adopted branch %s = %s, want %s", adopted, got, sha)
	}
	comments := pendingCommentsForTest(t, st, body.Task.ID)
	if len(comments) == 0 || !strings.Contains(comments[0], "someone/feature") || !strings.Contains(comments[0], "main") {
		t.Fatalf("conflict prompt = %v", comments)
	}
	// The same branch can still be merged independently; resolving again is
	// idempotent while the conflict task is queued.
	again := doJSON(t, mod.Handler(), http.MethodPost, "/task-hygiene/resolve_conflict",
		`{"space_id":"`+sp.ID+`","branch":"someone/feature"}`, nil)
	if again.Code != http.StatusOK {
		t.Fatalf("second resolve status = %d %s", again.Code, again.Body.String())
	}
}

func pendingCommentsForTest(t *testing.T, st *Store, taskID string) []string {
	t.Helper()
	rows, err := st.db.QueryContext(context.Background(), `SELECT payload FROM events WHERE task_id = ? AND kind = 'task.comment' ORDER BY seq`, taskID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(raw), &p)
		out = append(out, p.Text)
	}
	return out
}

func TestHygieneResolveConflictKeepsTaskIDWhenSessionGone(t *testing.T) {
	st, mod, sp, repo := hygieneTestModule(t)
	ctx := context.Background()
	// No herdr socket, so the old pane is unavailable and the fallback must
	// requeue the same task instead of requiring a live session.
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "old task"})
	if err != nil {
		t.Fatal(err)
	}
	branch := "roost/task-" + task.ID
	sha := branchWithCommit(t, repo, branch, "task.txt", "task\n")
	if _, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunFailed,
		Session:   SessionRef{PaneID: "pane_gone", Agent: "codex"},
		Workspace: Workspace{Path: filepath.Join(t.TempDir(), "wt"), Branch: branch, Kind: "worktree"},
		Delivery:  Delivery{SourceSHA: sha, CandidateSHA: sha, Integration: "conflict", TargetBranch: "main", Note: "merge conflict: a.txt"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []State{StateQueued, StateRunning, StateBlocked} {
		if _, err := st.TransitionTask(ctx, task.ID, step); err != nil {
			t.Fatal(err)
		}
	}
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/task-hygiene/resolve_conflict",
		`{"space_id":"`+sp.ID+`","branch":"`+branch+`","task_id":"`+task.ID+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Task Task `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Task.ID != task.ID || body.Task.State != StateQueued {
		t.Fatalf("task = %+v, want same id %s queued", body.Task, task.ID)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].Delivery.Integration != "conflict" {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
}
