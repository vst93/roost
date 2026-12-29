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
		Isolation: "worktree", AutoSchedule: true, HumanReview: true, AutoMerge: false,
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
		Isolation: "worktree", AutoSchedule: true, HumanReview: true, AutoMerge: true,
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
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, Space{
		Name: "conflict", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoSchedule: true, HumanReview: true, AutoMerge: false,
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
		Isolation: "worktree", AutoSchedule: true, HumanReview: false, AutoMerge: true,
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
