package herdrtui

import (
	"os"
	"path/filepath"
	"testing"
)

// A pane's branch is read from the repository, because it is the fact that
// decides where a commit lands and two checkouts of one project on two branches
// are the same name and different work.
func TestTheBranchIsReadFromTheRepository(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/feature/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitBranch(dir); got != "feature/x" {
		t.Errorf("branch = %q, want feature/x", got)
	}
	// A pane running in a subdirectory is in the same repository.
	sub := filepath.Join(dir, "internal", "app")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := gitBranch(sub); got != "feature/x" {
		t.Errorf("branch from a subdirectory = %q, want feature/x", got)
	}
}

// A detached HEAD says the commit rather than nothing: it is where the work is,
// and "no branch" is less useful than a short hash.
func TestADetachedHeadShowsItsCommit(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	const commit = "0123456789abcdef0123456789abcdef01234567"
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte(commit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitBranch(dir); got != commit[:7] {
		t.Errorf("branch = %q, want the short hash", got)
	}
}

// A worktree's .git is a file pointing at the real directory. Without following
// it, every worktree would report no branch — exactly the case where knowing it
// matters most.
func TestAWorktreeFollowsItsGitdir(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "HEAD"), []byte("ref: refs/heads/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(root, "wt")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+real+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitBranch(worktree); got != "wt" {
		t.Errorf("worktree branch = %q, want wt", got)
	}
}

// A directory outside a repository has no branch, rather than a wrong one.
func TestNoRepositoryMeansNoBranch(t *testing.T) {
	if got := gitBranch(t.TempDir()); got != "" {
		t.Errorf("branch outside a repository = %q, want empty", got)
	}
	if got := gitBranch(""); got != "" {
		t.Errorf("branch of an empty path = %q", got)
	}
}

// A branch switched while the window is open is seen on the next read, not
// pinned to whatever was first cached.
func TestABranchSwitchIsSeenOnTheNextRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	head := filepath.Join(dir, ".git", "HEAD")
	if err := os.WriteFile(head, []byte("ref: refs/heads/feature/old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := cachedGitBranch(dir); got != "feature/old" {
		t.Fatalf("first branch = %q", got)
	}
	if err := os.WriteFile(head, []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := cachedGitBranch(dir); got != "main" {
		t.Errorf("branch after switch = %q, want main", got)
	}
}
