package tasks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A brand new task branch must be based on the latest remote target branch,
// even when this clone's origin/<target> ref was stale before dispatch.
func TestNewWorktreeStartsFromLatestRemoteTarget(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("PushBranch: %v", err)
	}
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	gitIn(t, repo, "fetch", "origin")

	// Another clone advances the remote target behind this checkout's back.
	otherParent := t.TempDir()
	other := filepath.Join(otherParent, "other")
	gitIn(t, otherParent, "clone", bare, other)
	gitIn(t, other, "config", "--local", "user.name", "Other")
	gitIn(t, other, "config", "--local", "user.email", "other@example.com")
	if err := os.WriteFile(filepath.Join(other, "remote-latest.txt"), []byte("latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-m", "remote advance")
	gitIn(t, other, "push", "origin", "main")
	remoteSHA := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main"))

	sawLatest := false
	sock := agentHerdr(t, func(workDir string) {
		if _, err := os.Stat(filepath.Join(workDir, "remote-latest.txt")); err == nil {
			sawLatest = true
		}
		if err := os.WriteFile(filepath.Join(workDir, "task.txt"), []byte("task\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "latest-base", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", Isolation: "worktree", AutoSchedule: true, AutoCommit: true,
		Delivery: "manual", HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Start from latest remote")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Workspace.BaseSHA != remoteSHA {
		t.Fatalf("base sha = %q, want remote latest %q", run.Workspace.BaseSHA, remoteSHA)
	}
	if !sawLatest {
		t.Fatal("worktree did not contain the latest remote target commit")
	}
	if _, err := os.Stat(filepath.Join(run.Workspace.Path, "remote-latest.txt")); err != nil {
		t.Fatalf("worktree missing remote file: %v", err)
	}
}

// Local target commits that have not been pushed are kept as the base when the
// local target already contains the fetched remote target.
func TestTaskBaseRefKeepsLocalTargetAheadOfRemote(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("PushBranch: %v", err)
	}
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	gitIn(t, repo, "fetch", "origin")

	if err := os.WriteFile(filepath.Join(repo, "local-only.txt"), []byte("local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := CommitAll(ctx, repo, "local only"); err != nil || !committed {
		t.Fatalf("CommitAll = (%v, %v)", committed, err)
	}
	localSHA := LocalRefSHA(ctx, repo, "main")

	sp := Space{BaseDir: repo, TargetBranch: "main", Remote: "origin"}
	if ref := taskBaseRef(ctx, sp, "main", nil); ref != "main" {
		t.Fatalf("baseRef = %q, want local main ahead of remote", ref)
	}
	if got := LocalRefSHA(ctx, repo, "main"); got != localSHA {
		t.Fatalf("local main changed: %s != %s", got, localSHA)
	}
}
