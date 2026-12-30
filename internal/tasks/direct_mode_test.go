package tasks

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectModeRunsInProjectDir(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, dir := startScheduler(t, sock)
	repo, mainBefore := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "direct", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Work in the project directory")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	creates := herdr.callsOf("workspace.create")
	if len(creates) == 0 {
		t.Fatal("no workspace.create call")
	}
	if cwd, _ := creates[0].Params["cwd"].(string); cwd != repo {
		t.Fatalf("workspace.create cwd = %q, want %q", cwd, repo)
	}

	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateReview)

	if _, err := os.Stat(filepath.Join(repo, "agent-change.txt")); err != nil {
		t.Fatalf("agent file missing from project dir: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-list", "--count", "HEAD")); got != "2" {
		t.Fatalf("commit count = %s, want 2", got)
	}
	head := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	if head == mainBefore {
		t.Fatal("project HEAD did not move after commit")
	}
	if out := strings.TrimSpace(gitIn(t, repo, "branch", "--list", "roost/task-"+task.ID)); out != "" {
		t.Fatalf("direct mode created task branch: %q", out)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.Integration != "merged" || run.Delivery.SourceSHA != head || run.Delivery.Pushed {
		t.Fatalf("delivery = %+v, want merged at %s and not pushed", run.Delivery, head)
	}
	if run.Workspace.Path != repo || run.Workspace.Kind != "direct" {
		t.Fatalf("workspace = %+v, want %q direct", run.Workspace, repo)
	}
	if _, err := os.Stat(filepath.Join(dir, "worktrees", sp.ID, task.ID)); !os.IsNotExist(err) {
		t.Fatalf("direct mode created a worktree dir: %v", err)
	}
}

func TestDirectModeSerializesSharedBaseDir(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp1, err := st.CreateSpace(ctx, Space{
		Name: "one", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sp2, err := st.CreateSpace(ctx, Space{
		Name: "two", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	a := createQueuedTask(t, st, sp1.ID, "Shared dir A")
	b := createQueuedTask(t, st, sp2.ID, "Shared dir B")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	time.Sleep(200 * time.Millisecond)

	if n := len(herdr.callsOf("agent.prompt")); n != 1 {
		t.Fatalf("agent.prompt calls = %d while first run active, want 1", n)
	}
	active := 0
	for _, id := range []string{a.ID, b.ID} {
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			if r.State == RunStarting || r.State == RunRunning {
				active++
			}
		}
	}
	if active > 1 {
		t.Fatalf("active runs sharing base dir = %d, want <= 1", active)
	}
	taskA, err := st.GetTask(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := st.GetTask(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	first, second := taskA, taskB
	if taskB.State != StateQueued {
		first, second = taskB, taskA
	}
	if first.State != StateRunning || second.State != StateQueued {
		t.Fatalf("states = A:%s B:%s, want one running and one queued", taskA.State, taskB.State)
	}

	// Finish the first run; the second may now dispatch.
	herdr.setStatus("idle")
	waitTaskState(t, st, first.ID, StateReview)
	waitCallCount(t, herdr, "agent.prompt", 2)
	secondTask, err := st.GetTask(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if secondTask.State != StateRunning && secondTask.State != StateReview {
		t.Fatalf("second task state = %q after first finished, want running or review", secondTask.State)
	}
}

func TestDirectModeAutoCommitOffLeavesChanges(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)
	repo, mainBefore := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "direct-uncommitted", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "direct", AutoSchedule: true, AutoCommit: false, HumanReview: false,
		Delivery: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Leave changes uncommitted")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateDone)

	if _, err := os.Stat(filepath.Join(repo, "agent-change.txt")); err != nil {
		t.Fatalf("agent file missing: %v", err)
	}
	if status := strings.TrimSpace(gitIn(t, repo, "status", "--porcelain")); !strings.Contains(status, "agent-change.txt") {
		t.Fatalf("status = %q, want uncommitted agent-change.txt", status)
	}
	if head := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD")); head != mainBefore {
		t.Fatalf("HEAD moved to %s, want %s", head, mainBefore)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "uncommitted" || runs[0].Delivery.SourceSHA != mainBefore {
		t.Fatalf("delivery = %+v, want uncommitted at %s", runs[0].Delivery, mainBefore)
	}
}

func TestWorktreeModeStillUsesWorktree(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, dir := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "worktree", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, AutoCommit: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Work in a worktree")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	creates := herdr.callsOf("workspace.create")
	if len(creates) == 0 {
		t.Fatal("no workspace.create call")
	}
	if cwd, _ := creates[0].Params["cwd"].(string); cwd != wt {
		t.Fatalf("workspace.create cwd = %q, want %q", cwd, wt)
	}

	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateReview)

	if !HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("worktree branch missing")
	}
	if _, err := os.Stat(filepath.Join(wt, "agent-change.txt")); err != nil {
		t.Fatalf("agent file missing from worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "agent-change.txt")); err == nil {
		t.Fatal("agent file leaked into project dir")
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Workspace.Path != wt || runs[0].Workspace.Kind != "worktree" {
		t.Fatalf("workspace = %+v, want worktree at %q", runs[0].Workspace, wt)
	}
}

func TestDirectModePushTargetAfterCommit(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "direct-push", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		AutoPushTarget: true, Isolation: "direct", AutoSchedule: true, AutoCommit: true, Delivery: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Push in direct mode")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateDone)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.Integration != "merged" || !run.Delivery.Pushed || run.Delivery.FinalSHA == "" {
		t.Fatalf("delivery = %+v, want merged and pushed", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s, want %s", got, run.Delivery.FinalSHA)
	}
}

// In direct mode a review waits for acceptance before pushing the target
// branch; accepting the reviewed commit pushes it then.
func TestDirectModeDefersTargetPushUntilAccept(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")

	sp, err := st.CreateSpace(ctx, Space{
		Name: "direct-review-push", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", Isolation: "direct", AutoSchedule: true, AutoCommit: true,
		HumanReview: true, AutoPushTarget: true, Delivery: "manual", Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Push after acceptance")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateReview)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.Pushed || run.Delivery.FinalSHA == "" {
		t.Fatalf("delivery = %+v, want committed but not pushed yet", run.Delivery)
	}
	if got := LocalRefSHA(ctx, bare, "main"); got != "" {
		t.Fatalf("remote main = %q before acceptance, want absent", got)
	}

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("accept status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s after accept, want %s", got, run.Delivery.FinalSHA)
	}
	if !taskHasEvent(t, st, task.ID, "task.pushed", func(p map[string]any) bool {
		return p["remote"] == "origin" && p["sha"] == run.Delivery.FinalSHA
	}) {
		t.Fatal("accept wrote no task.pushed event for direct push")
	}
}
