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
	// An existing branch is never reused.
	if _, err := CreateWorktree(ctx, repo, filepath.Join(t.TempDir(), "wt2"), "roost/task-1", ""); err == nil {
		t.Fatal("CreateWorktree reused existing branch")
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
