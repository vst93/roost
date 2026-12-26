package tasks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMergeAndFastForward(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)

	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, "roost/task-a", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskSHA, committed, err := CommitAll(ctx, wt, "task work")
	if err != nil || !committed {
		t.Fatalf("CommitAll = (%q, %v, %v)", taskSHA, committed, err)
	}

	// The main worktree already holds main, so integration uses its own branch.
	gitIn(t, repo, "branch", "integration", "main")
	integ := filepath.Join(t.TempDir(), "integ")
	if err := EnsureIntegrationWorktree(ctx, repo, integ, "integration"); err != nil {
		t.Fatal(err)
	}
	// Idempotent when it already is that worktree on that branch.
	if err := EnsureIntegrationWorktree(ctx, repo, integ, "integration"); err != nil {
		t.Fatalf("second EnsureIntegrationWorktree: %v", err)
	}
	// An existing non-worktree directory is refused, never removed.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "keep.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureIntegrationWorktree(ctx, repo, other, "integration"); err == nil {
		t.Fatal("EnsureIntegrationWorktree accepted a non-worktree directory")
	}
	if _, err := os.Stat(filepath.Join(other, "keep.txt")); err != nil {
		t.Fatal("refused directory was touched")
	}

	mergeSHA, err := MergeInto(ctx, integ, "roost/task-a", "merge task a")
	if err != nil || mergeSHA == "" {
		t.Fatalf("MergeInto = (%q, %v)", mergeSHA, err)
	}
	if !IsAncestor(ctx, integ, taskSHA, mergeSHA) {
		t.Fatal("merge commit does not descend from the task commit")
	}
	if IsAncestor(ctx, integ, mergeSHA, taskSHA) {
		t.Fatal("IsAncestor claims the reverse")
	}

	if err := FastForwardRef(ctx, repo, "main", mergeSHA); err != nil {
		t.Fatalf("FastForwardRef: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mergeSHA {
		t.Fatalf("main = %s, want %s", got, mergeSHA)
	}
	// Going backwards is not a fast-forward and leaves main alone.
	if err := FastForwardRef(ctx, repo, "main", taskSHA); err == nil || !strings.Contains(err.Error(), "not a fast-forward") {
		t.Fatalf("FastForwardRef backwards = %v, want not a fast-forward", err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mergeSHA {
		t.Fatalf("main moved to %s after refused fast-forward", got)
	}

	// TargetRef prefers origin/<target> only when it exists.
	if ref := TargetRef(ctx, repo, "main"); ref != "main" {
		t.Fatalf("TargetRef without remote = %q, want main", ref)
	}
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("PushBranch: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != mergeSHA {
		t.Fatalf("remote main = %s, want %s", got, mergeSHA)
	}
	gitIn(t, repo, "fetch", "origin")
	if ref := TargetRef(ctx, repo, "main"); ref != "origin/main" {
		t.Fatalf("TargetRef with remote = %q, want origin/main", ref)
	}
}

func TestMergeConflictAborts(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)

	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, "roost/task-c", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("from task\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := CommitAll(ctx, wt, "task edit"); err != nil || !committed {
		t.Fatalf("CommitAll = (%v, %v)", committed, err)
	}

	// A conflicting edit on the integration branch.
	gitIn(t, repo, "branch", "integration", "main")
	integ := filepath.Join(t.TempDir(), "integ")
	if err := EnsureIntegrationWorktree(ctx, repo, integ, "integration"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(integ, "a.txt"), []byte("from integration\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := CommitAll(ctx, integ, "integration edit"); err != nil || !committed {
		t.Fatalf("CommitAll integration = (%v, %v)", committed, err)
	}
	before, err := HeadSHA(ctx, integ)
	if err != nil {
		t.Fatal(err)
	}

	_, err = MergeInto(ctx, integ, "roost/task-c", "merge task c")
	if err == nil {
		t.Fatal("MergeInto succeeded on conflicting edits")
	}
	if !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("conflict error does not name a.txt: %v", err)
	}
	status := gitIn(t, integ, "status", "--porcelain")
	if strings.Contains(status, "UU") || strings.TrimSpace(status) != "" {
		t.Fatalf("worktree left dirty after conflict:\n%s", status)
	}
	if _, err := runGit(ctx, integ, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil {
		t.Fatal("merge still in progress after conflict")
	}
	after, err := HeadSHA(ctx, integ)
	if err != nil || after != before {
		t.Fatalf("HEAD after conflict = %q (%v), want %q", after, err, before)
	}
}

func TestBranchCheckout(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}

	path, dirty, found := BranchCheckout(ctx, repo, "main")
	if !found || dirty {
		t.Fatalf("BranchCheckout(main) = (%q, dirty=%v, found=%v)", path, dirty, found)
	}
	if p, err := filepath.EvalSymlinks(path); err != nil || p != realRepo {
		t.Fatalf("BranchCheckout path = %q (%v), want %q", path, err, realRepo)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, dirty, found := BranchCheckout(ctx, repo, "main"); !found || !dirty {
		t.Fatalf("BranchCheckout with untracked file: dirty=%v found=%v", dirty, found)
	}
	if _, _, found := BranchCheckout(ctx, repo, "no-such-branch"); found {
		t.Fatal("BranchCheckout found a branch that does not exist")
	}
}

func TestRunHook(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}

	out, ran, err := runHook(ctx, dir, "echo hi && pwd")
	if err != nil || !ran {
		t.Fatalf("runHook = (ran=%v, err=%v)", ran, err)
	}
	if !strings.Contains(out, "hi") {
		t.Fatalf("hook output missing hi: %q", out)
	}
	if !strings.Contains(out, dir) && !strings.Contains(out, realDir) {
		t.Fatalf("hook output missing dir %q: %q", dir, out)
	}

	if out, ran, err := runHook(ctx, dir, ""); ran || err != nil || out != "" {
		t.Fatalf("empty hook = (%q, ran=%v, err=%v), want no-op", out, ran, err)
	}
	if _, ran, err := runHook(ctx, dir, "exit 3"); !ran || err == nil {
		t.Fatalf("failing hook = (ran=%v, err=%v), want error", ran, err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	start := time.Now()
	if _, ran, err := runHook(cancelled, dir, "sleep 5"); !ran || err == nil {
		t.Fatalf("cancelled hook = (ran=%v, err=%v), want error", ran, err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("cancelled hook took %v, expected a quick return", elapsed)
	}
}
