package tasks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initRepoWithCommit(t *testing.T) (string, string) {
	t.Helper()
	hermeticGit(t)
	dir := t.TempDir()
	gitIn(t, dir, "init", "-b", "main")
	gitIn(t, dir, "config", "--local", "user.name", "Test User")
	gitIn(t, dir, "config", "--local", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", "first")
	sha := strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD"))
	return dir, sha
}

func TestWorktreeAndCommit(t *testing.T) {
	ctx := context.Background()
	repo, repoHead := initRepoWithCommit(t)

	wt := filepath.Join(t.TempDir(), "wt")
	base, err := CreateWorktree(ctx, repo, wt, "roost/task-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if base != repoHead {
		t.Fatalf("base sha = %q, want %q", base, repoHead)
	}
	if !HasBranch(ctx, repo, "roost/task-1") {
		t.Fatal("branch roost/task-1 missing")
	}
	// An existing worktree on the branch is reused without touching it.
	if err := os.WriteFile(filepath.Join(wt, "keep.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := CreateWorktree(ctx, repo, wt, "roost/task-1", "")
	if err != nil {
		t.Fatalf("CreateWorktree reuse same path: %v", err)
	}
	if again != base {
		t.Fatalf("reused worktree head = %q, want %q", again, base)
	}
	if _, err := os.Stat(filepath.Join(wt, "keep.txt")); err != nil {
		t.Fatalf("existing worktree contents lost on reuse: %v", err)
	}

	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha, committed, err := CommitAll(ctx, wt, "work")
	if err != nil {
		t.Fatal(err)
	}
	if !committed || sha == "" || sha == base {
		t.Fatalf("CommitAll = (%q, %v), base %q", sha, committed, base)
	}
	head, err := HeadSHA(ctx, wt)
	if err != nil || head != sha {
		t.Fatalf("HeadSHA = %q (%v), want %q", head, err, sha)
	}
	if _, committed, err = CommitAll(ctx, wt, "nothing"); err != nil || committed {
		t.Fatalf("second CommitAll = (committed=%v, err=%v)", committed, err)
	}

	if err := RemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
	if list := gitIn(t, repo, "worktree", "list"); strings.Contains(list, wt) {
		t.Fatalf("worktree still listed:\n%s", list)
	}
}

func TestCreateWorktreeReusesExistingBranch(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, "roost/task-reuse", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha, committed, err := CommitAll(ctx, wt, "work")
	if err != nil || !committed {
		t.Fatalf("CommitAll = (%q, %v, %v)", sha, committed, err)
	}
	if err := RemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
	if !HasBranch(ctx, repo, "roost/task-reuse") {
		t.Fatal("branch removed unexpectedly")
	}

	// Recreating the worktree for the existing branch keeps its commits
	// instead of failing with "branch already exists".
	wt2 := filepath.Join(t.TempDir(), "wt2")
	got, err := CreateWorktree(ctx, repo, wt2, "roost/task-reuse", "HEAD")
	if err != nil {
		t.Fatalf("CreateWorktree existing branch: %v", err)
	}
	if got != sha {
		t.Fatalf("reused branch head = %q, want %q", got, sha)
	}
	if _, err := os.Stat(filepath.Join(wt2, "b.txt")); err != nil {
		t.Fatalf("reused branch content missing: %v", err)
	}
}

func TestRemoveWorktreeRefusesDirty(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, "roost/task-2", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "untracked.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, repo, wt); err == nil {
		t.Fatal("RemoveWorktree removed a dirty worktree")
	}
	if list := gitIn(t, repo, "worktree", "list"); !strings.Contains(list, wt) {
		t.Fatalf("dirty worktree vanished:\n%s", list)
	}
}

func TestEnsureWorktreeClearsLockedMissingWorktree(t *testing.T) {
	ctx := context.Background()
	repo, repoHead := initRepoWithCommit(t)

	// Existing branch whose worktree directory vanished while locked.
	branch := "roost/task-locked"
	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := CreateWorktree(ctx, repo, wt, branch, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "keep.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha, committed, err := CommitAll(ctx, wt, "work")
	if err != nil || !committed {
		t.Fatalf("CommitAll = (%q, %v, %v)", sha, committed, err)
	}
	gitIn(t, repo, "worktree", "lock", wt)
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	got, reused, err := EnsureWorktree(ctx, repo, wt, branch, "")
	if err != nil {
		t.Fatalf("EnsureWorktree locked missing worktree: %v", err)
	}
	if !reused || got != sha {
		t.Fatalf("EnsureWorktree = (%q, %v), want (%q, true)", got, reused, sha)
	}
	if _, err := os.Stat(filepath.Join(wt, "keep.txt")); err != nil {
		t.Fatalf("reused branch content missing: %v", err)
	}

	// New branch with a stale locked registration at the same path.
	branch2 := "roost/task-locked-new"
	wt2 := filepath.Join(t.TempDir(), "wt2")
	if _, err := CreateWorktree(ctx, repo, wt2, branch2, ""); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "worktree", "lock", wt2)
	if err := os.RemoveAll(wt2); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "update-ref", "-d", "refs/heads/"+branch2)
	got, reused, err = EnsureWorktree(ctx, repo, wt2, branch2, "")
	if err != nil {
		t.Fatalf("EnsureWorktree new branch with locked registration: %v", err)
	}
	if reused || got != repoHead {
		t.Fatalf("EnsureWorktree = (%q, %v), want (%q, false)", got, reused, repoHead)
	}
}
