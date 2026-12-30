package tasks

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteTaskCleansRelationsAndInbox(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	dep, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "dependency"})
	if err != nil {
		t.Fatal(err)
	}
	dep, err = st.MoveTask(ctx, dep.ID, StateReview, "")
	if err != nil {
		t.Fatal(err)
	}
	itemID := "review:" + dep.ID
	if _, err := st.AckInbox(ctx, itemID); err != nil {
		t.Fatalf("ack review item: %v", err)
	}
	parent, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "parent", Deps: []string{dep.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRun(ctx, Run{TaskID: dep.ID, State: RunReview}); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, http.MethodDelete, "/tasks/"+dep.ID, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := st.GetTask(ctx, dep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted task err=%v, want ErrNotFound", err)
	}
	runs, err := st.ListRuns(ctx, dep.ID)
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs after delete = %+v err=%v", runs, err)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: dep.ID})
	if err != nil || len(events) != 0 {
		t.Fatalf("events after delete = %+v err=%v", events, err)
	}
	got, err := st.GetTask(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Deps) != 0 {
		t.Fatalf("parent deps after delete = %v, want empty", got.Deps)
	}
	var reads int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_read WHERE id = ?`, itemID).Scan(&reads); err != nil {
		t.Fatal(err)
	}
	if reads != 0 {
		t.Fatalf("inbox_read rows for deleted task = %d, want 0", reads)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/tasks/"+dep.ID, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestDeleteTaskCleansWorktreeAndBranch(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	st, mod, dir := startScheduler(t, "")
	sp, err := st.CreateSpace(ctx, Space{
		Name: "wt", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "dirty unmerged"})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateReview} {
		if task, err = st.TransitionTask(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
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
	if err := os.WriteFile(filepath.Join(wt, "dirty.txt"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunReview,
		Workspace: Workspace{Path: wt, Branch: branch, Kind: "worktree"},
	}); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, mod.Handler(), http.MethodDelete, "/tasks/"+task.ID, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := st.GetTask(ctx, task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted task err=%v, want ErrNotFound", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still present after delete: %v", err)
	}
	if HasBranch(ctx, repo, branch) {
		t.Fatal("task branch still present after delete")
	}
	if out := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Contains(out, wt) {
		t.Fatalf("git worktree list still names deleted worktree:\n%s", out)
	}
}

func TestDeleteTaskDirectLeavesProjectDir(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	st, mod, _ := startScheduler(t, "")
	sp, err := st.CreateSpace(ctx, Space{
		Name: "direct", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "direct task"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunDone,
		Workspace: Workspace{Path: repo, Branch: "main", Kind: "direct"},
	}); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, mod.Handler(), http.MethodDelete, "/tasks/"+task.ID, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "a.txt")); err != nil {
		t.Fatalf("project file removed by direct delete: %v", err)
	}
	if !HasBranch(ctx, repo, "main") {
		t.Fatal("direct delete removed the project branch")
	}
}
