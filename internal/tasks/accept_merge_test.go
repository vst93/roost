package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func taskHasEvent(t *testing.T, st *Store, taskID, kind string, match func(map[string]any) bool) bool {
	t.Helper()
	events, _, err := st.ListEvents(context.Background(), EventFilter{TaskID: taskID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind != kind {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if match == nil || match(p) {
			return true
		}
	}
	return false
}

func TestAcceptMovesTaskToDoneWithoutMerging(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "accepted.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "accept", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Accept without merge")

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
	if run.Delivery.Integration != "unmerged" {
		t.Fatalf("integration = %q, want unmerged", run.Delivery.Integration)
	}
	if run.Delivery.SourceSHA == "" || run.Delivery.CandidateSHA != run.Delivery.SourceSHA {
		t.Fatalf("delivery = %+v, want candidate = source = HEAD", run.Delivery)
	}

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("accept status=%d body=%s", rec.Code, rec.Body.String())
	}
	done, err := st.GetTask(ctx, task.ID)
	if err != nil || done.State != StateDone {
		t.Fatalf("task after accept = %+v err=%v", done, err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s after accept (was %s)", got, mainBefore)
	}
	if count := strings.TrimSpace(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); count != "0" {
		t.Fatalf("main has %s merge commits, want 0", count)
	}
	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "unmerged" {
		t.Fatalf("integration after accept = %q, want unmerged", runs[0].Delivery.Integration)
	}
	if !taskHasEvent(t, st, task.ID, "task.accepted", nil) {
		t.Fatal("accept wrote no task.accepted event")
	}
}

func TestAcceptMergesWhenAutoMergeOn(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "merged.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "accept-merge", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: true,
		Hooks: Hooks{Verify: "test ! -e incompatible"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Accept merges")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateReview)
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s before accept (was %s)", got, mainBefore)
	}
	stale := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/approve", `{"candidate_sha":"deadbeef"}`, nil)
	if stale.Code != http.StatusConflict || strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")) != mainBefore {
		t.Fatalf("stale candidate should not merge: %d %s", stale.Code, stale.Body.String())
	}
	for _, action := range []string{"approve", "accept", "merge"} {
		missing := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/"+action, "", nil)
		if missing.Code != http.StatusConflict || strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")) != mainBefore {
			t.Fatalf("%s without candidate: %d %s", action, missing.Code, missing.Body.String())
		}
	}
	before, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(before) != 1 {
		t.Fatalf("runs=%+v err=%v", before, err)
	}
	body := `{"candidate_sha":"` + before[0].Delivery.CandidateSHA + `"}`
	// A verified candidate cannot carry its old verification to a new base.
	if err := os.WriteFile(filepath.Join(repo, "incompatible"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "incompatible")
	gitIn(t, repo, "commit", "-m", "incompatible target")
	changed := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main"))
	for range 2 {
		refused := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", body, nil)
		if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), "verify failed") || strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")) != changed {
			t.Fatalf("changed target: %d %s", refused.Code, refused.Body.String())
		}
	}
	gitIn(t, repo, "rm", "incompatible")
	gitIn(t, repo, "commit", "-m", "compatible target")
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("accept status=%d body=%s", rec.Code, rec.Body.String())
	}
	mainAfter := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main"))
	if mainAfter == mainBefore {
		t.Fatal("main did not move after accept with auto_merge")
	}
	if _, err := os.Stat(filepath.Join(repo, "merged.txt")); err != nil {
		t.Fatalf("merged.txt missing from target checkout: %v", err)
	}
	if count := strings.TrimSpace(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); count == "0" {
		t.Fatal("target branch has no merge commit")
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "merged" {
		t.Fatalf("integration = %q, want merged", runs[0].Delivery.Integration)
	}
	if !taskHasEvent(t, st, task.ID, "task.merge", func(p map[string]any) bool {
		ok, _ := p["ok"].(bool)
		return ok
	}) {
		t.Fatal("accept auto-merge wrote no task.merge{ok:true} event")
	}
}

func TestMergeActionConflictSetsConflict(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "a.txt"), []byte("from task\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "conflict", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Conflicting merge")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateReview)

	// Change the same line on the target branch so merging conflicts.
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("from target\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-m", "target conflicting edit")
	mainAfter := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main"))

	before, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(before) != 1 {
		t.Fatalf("runs=%+v err=%v", before, err)
	}
	body := `{"candidate_sha":"` + before[0].Delivery.CandidateSHA + `"}`
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "merge conflict") {
		t.Fatalf("merge status=%d body=%s, want 409 merge conflict", rec.Code, rec.Body.String())
	}
	taskAfter, err := st.GetTask(ctx, task.ID)
	if err != nil || taskAfter.State != StateReview {
		t.Fatalf("task after conflict = %+v err=%v, want review", taskAfter, err)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "conflict" {
		t.Fatalf("integration = %q, want conflict", runs[0].Delivery.Integration)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainAfter {
		t.Fatalf("main = %s, want untouched %s", got, mainAfter)
	}
	if status := strings.TrimSpace(gitIn(t, repo, "status", "--porcelain")); status != "" {
		t.Fatalf("target checkout dirty after conflict:\n%s", status)
	}
	if !taskHasEvent(t, st, task.ID, "task.merge", func(p map[string]any) bool {
		ok, _ := p["ok"].(bool)
		msg, _ := p["error"].(string)
		return !ok && strings.Contains(msg, "merge conflict")
	}) {
		t.Fatal("conflict wrote no task.merge{ok:false} event")
	}
	// A conflicted task keeps its worktree and branch: reconcile must not
	// discard the site before the branch is merged into the target.
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	mod.reconcileCleanup(ctx)
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("reconcile removed conflicted worktree: %v", err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("reconcile removed conflicted branch")
	}
	if taskHasEvent(t, st, task.ID, "cleanup.done", nil) || taskHasEvent(t, st, task.ID, "cleanup.failed", nil) {
		t.Fatal("reconcile recorded cleanup outcome for a conflicted run")
	}
}

func TestPushActionRequiresRemote(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "--bare")
	gitIn(t, repo, "remote", "add", "origin", bare)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "push.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "push", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: false, AutoMerge: true,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Push target")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateDone)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Pushed {
		t.Fatal("delivery.pushed true before any push")
	}
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/push", "", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("push without remote status=%d body=%s, want 400", rec.Code, rec.Body.String())
	}

	sp, err = st.GetSpace(ctx, sp.ID)
	if err != nil {
		t.Fatal(err)
	}
	sp.Remote = "origin"
	if _, err := st.UpdateSpace(ctx, sp); err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "No merge"})
	if err != nil {
		t.Fatal(err)
	}
	if rejected := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+other.ID+"/push", "", nil); rejected.Code != http.StatusConflict {
		t.Fatalf("push without delivery: %d", rejected.Code)
	}
	mainSHA := runs[0].Delivery.FinalSHA
	gitIn(t, repo, "commit", "--allow-empty", "-m", "private local work")
	rec = doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/push", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("push status=%d body=%s", rec.Code, rec.Body.String())
	}
	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if !runs[0].Delivery.Pushed {
		t.Fatal("delivery.pushed false after successful push")
	}
	gitIn(t, repo, "remote", "remove", "origin")
	if again := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/push", "", nil); again.Code != http.StatusOK {
		t.Fatalf("duplicate push attempted network: %d", again.Code)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range events {
		if ev.Kind == "task.pushed" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("push events=%d", count)
	}
	if got := strings.TrimSpace(gitIn(t, bare, "rev-parse", "refs/heads/main")); got != mainSHA {
		t.Fatalf("remote main = %s, want %s", got, mainSHA)
	}
	if !taskHasEvent(t, st, task.ID, "task.pushed", func(p map[string]any) bool {
		return p["remote"] == "origin" && p["sha"] == mainSHA
	}) {
		t.Fatal("push wrote no task.pushed event with remote and sha")
	}
}

func TestManualMergeAfterAcceptCleansUp(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "manual-merge.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "manual-merge", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Accept then merge")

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
	body := `{"candidate_sha":"` + candidate + `"}`

	// Accept without auto-merge marks done but keeps the unmerged site.
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("accept status=%d body=%s", rec.Code, rec.Body.String())
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != mainBefore {
		t.Fatalf("main moved to %s after accept without merge (was %s)", got, mainBefore)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree removed before merge: %v", err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("branch removed before merge")
	}
	if taskHasEvent(t, st, task.ID, "cleanup.done", nil) {
		t.Fatal("cleanup.done recorded before merge")
	}

	// A startup reconcile while still unmerged must not discard the site or
	// mark cleanup done, otherwise the later manual merge leaks it forever.
	mod.reconcileCleanup(ctx)
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("reconcile removed unmerged worktree: %v", err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("reconcile removed unmerged branch")
	}
	if taskHasEvent(t, st, task.ID, "cleanup.done", nil) {
		t.Fatal("reconcile recorded cleanup.done for unmerged run")
	}

	rec = doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "merged" || runs[0].Delivery.FinalSHA == "" {
		t.Fatalf("delivery = %+v, want merged final sha", runs[0].Delivery)
	}
	if _, err := os.Stat(filepath.Join(repo, "manual-merge.txt")); err != nil {
		t.Fatalf("merged file missing from target checkout: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got == mainBefore {
		t.Fatal("main did not move after manual merge")
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still present after manual merge (err=%v)", err)
	}
	if HasBranch(ctx, repo, branch) {
		t.Fatal("branch still present after manual merge")
	}
	if taskHasEvent(t, st, task.ID, "cleanup.failed", nil) {
		t.Fatal("manual merge produced a cleanup.failed event")
	}
	if !taskHasEvent(t, st, task.ID, "cleanup.done", nil) {
		t.Fatal("manual merge wrote no cleanup.done event")
	}
}

func TestManualMergeDeletesBranchWhenTargetNotCheckedOut(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	// Make the base checkout hold another branch while the target is main.
	gitIn(t, repo, "checkout", "-b", "work")
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "other-head.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "other-head", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Merge into unchecked target")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitTaskState(t, st, task.ID, StateReview)
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	body := `{"candidate_sha":"` + runs[0].Delivery.CandidateSHA + `"}`

	// Merging directly from review completes the task and cleans the site even
	// though HEAD in the base checkout is not the target branch: git branch -d
	// would otherwise compare against HEAD and report "not fully merged".
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got == mainBefore {
		t.Fatal("main did not move after manual merge")
	}
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:other-head.txt")); got != "ok" {
		t.Fatalf("main does not contain merged file: %q", got)
	}
	if head := strings.TrimSpace(gitIn(t, repo, "rev-parse", "--abbrev-ref", "HEAD")); head != "work" {
		t.Fatalf("HEAD = %q, want work", head)
	}
	if HasBranch(ctx, repo, "roost/task-"+task.ID) {
		t.Fatal("task branch left behind after merge into unchecked target")
	}
	if _, err := os.Stat(filepath.Join(dir, "worktrees", sp.ID, task.ID)); !os.IsNotExist(err) {
		t.Fatalf("worktree left behind after merge into unchecked target (err=%v)", err)
	}
	if taskHasEvent(t, st, task.ID, "cleanup.failed", nil) {
		t.Fatal("cleanup failed deleting a branch merged into the target")
	}
	if !taskHasEvent(t, st, task.ID, "cleanup.done", nil) {
		t.Fatal("manual merge wrote no cleanup.done event")
	}
}

// A done task whose worktree was cleaned before merge still merges its saved
// branch commit; the site is recreated for the merge and cleaned after.
func TestMergeAfterWorktreeCleanedRestoresSiteAndCompletes(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "restored.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "cleaned-merge", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Merge after worktree cleanup")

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
	body := `{"candidate_sha":"` + candidate + `"}`
	if rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", body, nil); rec.Code != http.StatusOK {
		t.Fatalf("accept status=%d body=%s", rec.Code, rec.Body.String())
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if err := ForceRemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
	if !HasBranch(ctx, repo, branch) {
		t.Fatal("branch missing before merge")
	}

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got == mainBefore {
		t.Fatal("main did not move after merging a cleaned worktree's branch")
	}
	if _, err := os.Stat(filepath.Join(repo, "restored.txt")); err != nil {
		t.Fatalf("merged file missing from target checkout: %v", err)
	}
	if HasBranch(ctx, repo, branch) {
		t.Fatal("branch left behind after merge")
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree left behind after merge (err=%v)", err)
	}
	if taskHasEvent(t, st, task.ID, "cleanup.failed", nil) {
		t.Fatal("merge after cleanup wrote cleanup.failed")
	}
	if !taskHasEvent(t, st, task.ID, "cleanup.done", nil) {
		t.Fatal("merge after cleanup wrote no cleanup.done")
	}
}

// Even when both the worktree and its branch ref were cleaned, the recorded
// candidate commit is enough to recreate the branch and finish the merge.
func TestMergeAfterWorktreeAndBranchCleanedUsesSavedCommit(t *testing.T) {
	ctx := context.Background()
	repo, mainBefore := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "saved.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, dir := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "cleaned-branch", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Merge after branch cleanup")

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
	body := `{"candidate_sha":"` + candidate + `"}`
	if rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/accept", body, nil); rec.Code != http.StatusOK {
		t.Fatalf("accept status=%d body=%s", rec.Code, rec.Body.String())
	}
	wt := filepath.Join(dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	if err := ForceRemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
	if err := DeleteBranchForce(ctx, repo, branch); err != nil {
		t.Fatal(err)
	}

	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got == mainBefore {
		t.Fatal("main did not move after merging the saved commit")
	}
	if _, err := os.Stat(filepath.Join(repo, "saved.txt")); err != nil {
		t.Fatalf("merged file missing from target checkout: %v", err)
	}
	if HasBranch(ctx, repo, branch) {
		t.Fatal("restored branch left behind after merge")
	}
	if !taskHasEvent(t, st, task.ID, "cleanup.done", nil) {
		t.Fatal("merge after branch cleanup wrote no cleanup.done")
	}
}

// A client timeout or disconnect must not abort a merge after the server has
// started touching git: the merge keeps running and a repeated request later
// finishes idempotently instead of leaving the task half-delivered.
func TestMergeCompletesAfterClientTimeout(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	sock := agentHerdr(t, func(workDir string) {
		if err := os.WriteFile(filepath.Join(workDir, "slow.txt"), []byte("ok\n"), 0o600); err != nil {
			t.Errorf("agent write: %v", err)
		}
	})
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "slow-merge", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, AutoCommit: true, HumanReview: true, AutoMerge: false,
		Hooks: Hooks{Verify: "sleep 0.3; test ! -e broken"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Merge survives client timeout")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	candidate := runs[0].Delivery.CandidateSHA
	// Move the target so the merge re-runs the slow verify hook.
	if err := os.WriteFile(filepath.Join(repo, "target.txt"), []byte("moved\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-m", "move target")

	srv := httptest.NewServer(mod.Handler())
	body := `{"candidate_sha":"` + candidate + `"}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/tasks/"+task.ID+"/merge", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 100 * time.Millisecond}
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("merge request unexpectedly finished before its verify hook: status %d", resp.StatusCode)
	}
	// The server keeps going after the client dropped the connection.
	waitTaskState(t, st, task.ID, StateDone)
	srv.Close()

	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Delivery.Integration != "merged" {
		t.Fatalf("integration = %q, want merged", runs[0].Delivery.Integration)
	}
	finalSHA := runs[0].Delivery.FinalSHA
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:slow.txt")); got != "ok" {
		t.Fatalf("main:slow.txt = %q, want ok", got)
	}
	if got := strings.TrimSpace(gitIn(t, repo, "show", "main:target.txt")); got != "moved" {
		t.Fatalf("main:target.txt = %q, want moved", got)
	}

	// Retrying after the merge is already recorded reports success without
	// creating another merge commit.
	rec := doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/merge", body, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("repeated merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitIn(t, repo, "rev-parse", "main")); got != finalSHA {
		t.Fatalf("main moved on repeated merge: %s != %s", got, finalSHA)
	}
}
