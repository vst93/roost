package tasks

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// agentHerdr returns a fake herdr whose agent runs onPrompt in the worktree the
// prompt names and then goes idle, so the scheduler finishes the run.
func agentHerdr(t *testing.T, onPrompt func(workDir string)) string {
	t.Helper()
	var (
		mu    sync.Mutex
		panes []herdrPane
		next  int
	)
	workDirOf := func(text string) string {
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "Work directory: ") {
				return strings.TrimSpace(strings.TrimPrefix(line, "Work directory: "))
			}
		}
		return ""
	}
	sock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "pane.list":
			return map[string]any{"panes": append([]herdrPane(nil), panes...)}, nil
		case "workspace.create":
			next++
			ws, pn := "ws_"+itoa(next), "pn_"+itoa(next)
			panes = append(panes, herdrPane{PaneID: pn, WorkspaceID: ws, Agent: "codex", AgentStatus: "running"})
			return map[string]any{
				"workspace": map[string]any{"workspace_id": ws},
				"root_pane": map[string]any{"pane_id": pn},
			}, nil
		case "agent.start", "workspace.close":
			return map[string]any{"ok": true}, nil
		case "agent.prompt":
			text, _ := params["text"].(string)
			if onPrompt != nil {
				onPrompt(workDirOf(text))
			}
			for i := range panes {
				if panes[i].PaneID == params["target"] {
					panes[i].AgentStatus = "idle"
				}
			}
			return map[string]any{"ok": true}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	return sock
}

func TestAutoDeliveryFastForwards(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "done.txt"), []byte("done\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "auto", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", AutoPushTarget: true, ManualAccept: false,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, AutoMerge: true, HumanReview: false,
		Hooks: Hooks{Verify: "test -f done.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Write done.txt")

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
	if run.State != RunDone || run.Delivery.FinalSHA == "" {
		t.Fatalf("run = %+v", run)
	}
	if !run.Delivery.Verified || !run.Delivery.Pushed {
		t.Fatalf("delivery = %+v, want verified and pushed", run.Delivery)
	}
	if run.Delivery.CandidateSHA != run.Delivery.SourceSHA {
		t.Fatalf("candidate %s != source %s", run.Delivery.CandidateSHA, run.Delivery.SourceSHA)
	}
	if run.Delivery.Integration != "merged" {
		t.Fatalf("integration = %q, want merged", run.Delivery.Integration)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != run.Delivery.FinalSHA {
		t.Fatalf("main = %s, want %s", got, run.Delivery.FinalSHA)
	}
	if status := strings.TrimSpace(gitIn(t, repo, "status", "--porcelain")); status != "" {
		t.Fatalf("target worktree not clean after fast-forward:\n%s", status)
	}
	if _, err := os.Stat(filepath.Join(repo, "done.txt")); err != nil {
		t.Fatalf("done.txt missing from main worktree: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s, want %s", got, run.Delivery.FinalSHA)
	}
}

func TestVerifyFailureBlocks(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "done.txt"), []byte("done\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "verify", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, AutoCommit: true, HumanReview: true, AutoRetry: true,
		Hooks: Hooks{Verify: "exit 1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Fails verify")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)

	waitTaskState(t, st, task.ID, StateBlocked)
	mod.Close()

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 3 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[len(runs)-1]
	if run.Delivery.Verified {
		t.Fatalf("delivery = %+v, want verified=false", run.Delivery)
	}
	if !strings.Contains(run.Delivery.Note, "verify failed") {
		t.Fatalf("delivery note = %q", run.Delivery.Note)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s after failed verify (was %s)", got, mainBefore)
	}
	integDir, err := mod.integDirFor(ctx, sp)
	if err != nil {
		t.Fatal(err)
	}
	if status := strings.TrimSpace(gitIn(t, integDir, "status", "--porcelain")); status != "" {
		t.Fatalf("integration worktree left dirty:\n%s", status)
	}
}

func TestLegacyApproveBodyAcceptedWithoutMerge(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "manual.txt"), []byte("manual\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "manual", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
		ManualAccept: true, Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Manual accept")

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
	if run.Delivery.CandidateSHA == "" {
		t.Fatalf("delivery = %+v, want candidate_sha", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s before approval (was %s)", got, mainBefore)
	}

	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
		mod.Handler().ServeHTTP(w, r2)
	})
	ts := httptest.NewServer(api)
	defer ts.Close()
	post := func(body string) (int, string) {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/tasks/"+task.ID+"/approve", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	code, body := post(`{"candidate_sha":"deadbeef"}`)
	if code != http.StatusOK || !strings.Contains(body, `"state":"done"`) {
		t.Fatalf("approve status=%d body=%s", code, body)
	}
	done, err := st.GetTask(ctx, task.ID)
	if err != nil || done.State != StateDone {
		t.Fatalf("task after approve = %+v err=%v", done, err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main = %s, want unchanged %s", got, mainBefore)
	}
}

func TestAdvanceTargetPreservesIgnoredFiles(t *testing.T) {
	ctx := t.Context()
	repo, base := initRepoWithCommit(t)
	wt := filepath.Join(t.TempDir(), "candidate")
	if _, err := CreateWorktree(ctx, repo, wt, "roost/task-preserve", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "local.txt"), []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	commit, _, err := CommitAll(ctx, wt, "add tracked file")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("local.txt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(repo, "local.txt")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := advanceTaskTarget(ctx, repo, "main", base, commit); err == nil {
		t.Fatal("replaced ignored file")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "local" {
		t.Fatalf("local file=%q err=%v", got, err)
	}
	if strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD")) != base {
		t.Fatal("branch advanced after refusal")
	}
}

func TestDirtyTargetCheckoutDoesNotBlock(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "auto.txt"), []byte("auto\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("x\n"), 0o600); err != nil {
			t.Errorf("dirty write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "dirty", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		ManualAccept: false, Isolation: "worktree", AutoCommit: true, AutoSchedule: true, AutoMerge: true, HumanReview: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Dirty target")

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
	if run.Delivery.Integration != "merged" {
		t.Fatalf("delivery = %+v, want merged", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got == mainBefore {
		t.Fatal("main did not advance when only unrelated untracked files were present")
	}
	if got, err := os.ReadFile(filepath.Join(repo, "untracked.txt")); err != nil || string(got) != "x\n" {
		t.Fatalf("untracked file = %q (%v), want preserved", got, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "auto.txt")); err != nil {
		t.Fatalf("merged file missing from target checkout: %v", err)
	}
	// The throwaway merge worktree is gone.
	entries, err := os.ReadDir(filepath.Join(dir, "integration"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "-merge-") {
			t.Fatalf("temporary merge worktree left behind: %s", e.Name())
		}
	}
}

func TestSchedulerDeliveryNoneCompletesWithoutChanges(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, nil)
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "none", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Delivery: "none", Hooks: Hooks{Verify: "exit 1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Answer a question")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateDone)
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].State != RunDone || !strings.Contains(runs[0].Delivery.Note, "delivery: none") {
		t.Fatalf("run = %+v, want done with none note", runs[0])
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s (was %s)", got, mainBefore)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind == "task.retry" {
			t.Fatalf("delivery none produced task.retry: %+v", ev)
		}
	}
}

func TestSchedulerDeliveryNoneMakesChangesButDoesNotMerge(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "answer.txt"), []byte("42\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "none", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, Delivery: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Research and answer")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateDone)
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].State != RunDone {
		t.Fatalf("run state = %q, want done", runs[0].State)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s (was %s)", got, mainBefore)
	}
	if _, err := os.Stat(filepath.Join(repo, "answer.txt")); err == nil {
		t.Fatal("answer.txt merged into target worktree")
	}
}

func TestSchedulerManualDeliveryStopsInReview(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "manual.txt"), []byte("manual\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "manual", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, Delivery: "manual", Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Delivery manual")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateReview)
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.CandidateSHA == "" {
		t.Fatalf("run = %+v, want candidate_sha", runs[0])
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s (was %s)", got, mainBefore)
	}
}

func TestAutoPushDefaultsToOriginWhenRemoteEmpty(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "done.txt"), []byte("done\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "auto-push", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		AutoPushTarget: true, Isolation: "worktree", AutoCommit: true, AutoSchedule: true, Delivery: "auto",
		Hooks: Hooks{Verify: "test -f done.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Write done.txt")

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
	if !run.Delivery.Pushed || run.Delivery.Integration != "merged" {
		t.Fatalf("delivery = %+v, want merged and pushed", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s, want %s", got, run.Delivery.FinalSHA)
	}
	if !taskHasEvent(t, st, task.ID, "task.pushed", func(p map[string]any) bool {
		return p["remote"] == "origin" && p["sha"] == run.Delivery.FinalSHA
	}) {
		t.Fatal("auto push wrote no task.pushed event with remote and sha")
	}
}

func TestMergeFetchesLatestRemoteAndPreservesLocalEdits(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("PushBranch: %v", err)
	}
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")

	// Another clone advances the remote target behind this checkout's back.
	otherParent := t.TempDir()
	other := filepath.Join(otherParent, "other")
	gitIn(t, otherParent, "clone", bare, other)
	gitIn(t, other, "config", "--local", "user.name", "Other")
	gitIn(t, other, "config", "--local", "user.email", "other@example.com")
	if err := os.WriteFile(filepath.Join(other, "remote.txt"), []byte("from remote\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-m", "remote advance")
	gitIn(t, other, "push", "origin", "main")

	// Local checkout is dirty with an unrelated tracked edit and an untracked file.
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("local edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "task.txt"), []byte("task\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "remote-latest", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", AutoPushTarget: true, Isolation: "worktree", AutoCommit: true, AutoSchedule: true,
		AutoMerge: true, HumanReview: false, Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Merge on latest remote")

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
	if run.Delivery.Integration != "merged" || !run.Delivery.Pushed {
		t.Fatalf("delivery = %+v, want merged and pushed", run.Delivery)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s, want %s", got, run.Delivery.FinalSHA)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:remote.txt")); got != "from remote" {
		t.Fatalf("merge did not include latest remote commit: %q", got)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:task.txt")); got != "task" {
		t.Fatalf("merged task file = %q", got)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "a.txt")); err != nil || string(got) != "local edit\n" {
		t.Fatalf("local edit = %q (%v), want preserved", got, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "untracked.txt")); err != nil {
		t.Fatalf("untracked file removed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "integration"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "-merge-") {
			t.Fatalf("temporary merge worktree left behind: %s", e.Name())
		}
	}
}

func TestMergeSucceedsWhenLocalCheckoutConflictsWithRemote(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	if _, err := PushBranch(ctx, repo, "origin", "main"); err != nil {
		t.Fatalf("PushBranch: %v", err)
	}
	gitIn(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")

	otherParent := t.TempDir()
	other := filepath.Join(otherParent, "other")
	gitIn(t, otherParent, "clone", bare, other)
	gitIn(t, other, "config", "--local", "user.name", "Other")
	gitIn(t, other, "config", "--local", "user.email", "other@example.com")
	if err := os.WriteFile(filepath.Join(other, "a.txt"), []byte("remote\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-m", "remote changes a.txt")
	gitIn(t, other, "push", "origin", "main")
	remoteSHA := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main"))
	localBefore := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main"))

	// Uncommitted local edit conflicts with the incoming remote change.
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("local dirty\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "task.txt"), []byte("task\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "conflict-dirty", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Remote: "origin", AutoPushTarget: true, Isolation: "worktree", AutoCommit: true, AutoSchedule: true,
		AutoMerge: true, HumanReview: false, Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Merge despite dirty conflict")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateDone)
	waitEventKind(t, st, task.ID, "cleanup.done")

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	run := runs[0]
	if run.Delivery.Integration != "merged" || !run.Delivery.Pushed {
		t.Fatalf("delivery = %+v, want merged and pushed", run.Delivery)
	}
	if run.Delivery.FinalSHA == "" || run.Delivery.FinalSHA == remoteSHA {
		t.Fatalf("final sha = %q, remote was %q", run.Delivery.FinalSHA, remoteSHA)
	}
	if !strings.Contains(run.Delivery.Note, "local checkout not updated") {
		t.Fatalf("delivery note = %q, want local checkout note", run.Delivery.Note)
	}
	// Remote got the merge; local checkout and its dirty edit were untouched.
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != run.Delivery.FinalSHA {
		t.Fatalf("remote main = %s, want %s", got, run.Delivery.FinalSHA)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != localBefore {
		t.Fatalf("local main = %s, want untouched %s", got, localBefore)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "a.txt")); err != nil || string(got) != "local dirty\n" {
		t.Fatalf("local dirty file = %q (%v), want preserved", got, err)
	}
	// Cleanup still removes the task branch even though local main is behind.
	if HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("task branch left behind after remote merge")
	}
	if hasEventKind(t, st, task.ID, "cleanup.failed") {
		t.Fatal("cleanup failed when local target checkout was not updated")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "integration"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "_merge-") || strings.Contains(e.Name(), "-merge-") {
			t.Fatalf("temporary merge worktree left behind: %s", e.Name())
		}
	}
}

func TestTargetChangedWithoutVerifyHookStillMerges(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "feature.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "no-hook", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Move target without verify hook")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	candidate := runs[0].Delivery.CandidateSHA
	// Advance the target after the candidate was verified.
	if err := os.WriteFile(filepath.Join(repo, "other.txt"), []byte("target moved\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-m", "target moved")

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", `{"candidate_sha":"`+candidate+`"}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("merge status=%d body=%s, want 200 done", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:feature.txt")); got != "ok" {
		t.Fatalf("main:feature.txt = %q", got)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:other.txt")); got != "target moved" {
		t.Fatalf("main:other.txt = %q", got)
	}
	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "merged" {
		t.Fatalf("integration = %q, want merged", runs[0].Delivery.Integration)
	}
}
