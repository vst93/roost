package tasks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestStartIsIdempotentUnderConcurrency calls Start from eight goroutines at
// once. Only one tick loop may exist, so a queued task still gets exactly one
// run and one agent.start, and Close stops the loop for good.
func TestStartIsIdempotentUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	herdr.writeOnPrompt()
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "race", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: false,
	})
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	const callers = 8
	ready := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			mod.Start(runCtx)
		}()
	}
	close(ready)
	wg.Wait()

	task := createQueuedTask(t, st, sp.ID, "started once")
	waitPrompted(t, herdr)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateDone)

	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v, want 1", runs, err)
	}
	if n := len(herdr.callsOf("agent.start")); n != 1 {
		t.Fatalf("agent.start calls = %d, want 1", n)
	}

	done := make(chan struct{})
	go func() {
		_ = mod.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung after concurrent Start")
	}

	// No further ticks: a task queued after Close stays queued.
	late := createQueuedTask(t, st, sp.ID, "queued after close")
	time.Sleep(200 * time.Millisecond)
	got, err := st.GetTask(ctx, late.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateQueued {
		t.Fatalf("task queued after Close = %s, want queued", got.State)
	}
	if n := len(herdr.callsOf("agent.start")); n != 1 {
		t.Fatalf("agent.start calls after Close = %d, want 1", n)
	}
}

// TestManyTasksCompleteWithoutLeak runs twenty direct-mode tasks through a
// fake herdr and checks that all finish without leaking goroutines.
func TestManyTasksCompleteWithoutLeak(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFakeHerdrState(t)
	var prompts int64
	herdr.onPrompt = func(string) {
		n := atomic.AddInt64(&prompts, 1)
		name := fmt.Sprintf("agent-change-%d.txt", n)
		if err := os.WriteFile(filepath.Join(herdr.lastCwd, name), []byte("x"), 0o644); err != nil {
			panic(err)
		}
	}
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "many", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 2,
		Isolation: "direct", AutoSchedule: true, AutoCommit: true, HumanReview: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	const total = 12
	ids := make([]string, 0, total)
	for i := 0; i < total; i++ {
		ids = append(ids, createQueuedTask(t, st, sp.ID, "batch task").ID)
	}

	baseline := runtime.NumGoroutine()

	// The fake panes start "running"; mark them idle so runs finish.
	idleDone := make(chan struct{})
	stopIdle := make(chan struct{})
	go func() {
		defer close(idleDone)
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stopIdle:
				return
			case <-tk.C:
				herdr.setStatus("idle")
			}
		}
	}()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)

	deadline := time.Now().Add(120 * time.Second)
	for {
		done := 0
		for _, id := range ids {
			task, err := st.GetTask(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if task.State == StateDone {
				done++
			}
			if task.State == StateBlocked {
				t.Fatalf("task %s blocked: %s", id, task.Title)
			}
		}
		if done == total {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d/%d tasks done before the 120s deadline", done, total)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = mod.Close()

	for _, id := range ids {
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 1 || runs[0].State != RunDone {
			t.Fatalf("task %s runs = %+v, want one done run", id, runs)
		}
	}

	close(stopIdle)
	<-idleDone

	// Give the scheduler's goroutines a moment to exit, then compare.
	var diff int
	for i := 0; i < 100; i++ {
		diff = runtime.NumGoroutine() - baseline
		if diff <= 4 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if diff > 4 {
		t.Fatalf("goroutines after %d tasks: baseline %d, now %d (diff %d > 4)",
			total, baseline, runtime.NumGoroutine(), diff)
	}
}

// TestClientReportsErrorThenRecovers points the client at a server that
// answers 503 first and 200 afterwards: the first HostStatus call returns an
// error without panicking, and the client does not cache the failure.
func TestClientReportsErrorThenRecovers(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/task-host" {
			writeError(w, http.StatusNotFound, "not_found", "no such route")
			return
		}
		if down.Load() {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "scheduler starting")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"host": HostStatus{
			ID: "host-1", Paused: false, Active: 1, Queued: 2,
		}})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, nil, "")
	ctx := context.Background()

	if _, err := c.HostStatus(ctx); err == nil {
		t.Fatal("HostStatus succeeded while the server answered 503")
	} else {
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable {
			t.Fatalf("HostStatus error = %v, want an APIError with status 503", err)
		}
	}

	down.Store(false)
	host, err := c.HostStatus(ctx)
	if err != nil {
		t.Fatalf("HostStatus after recovery: %v", err)
	}
	if host.ID != "host-1" || host.Queued != 2 {
		t.Fatalf("host after recovery = %+v", host)
	}

	// A second outage is reported again, so success is not cached either.
	down.Store(true)
	if _, err := c.HostStatus(ctx); err == nil {
		t.Fatal("HostStatus succeeded on the second outage")
	}
}

// flakyHerdrState is a fake herdr whose pane.list (the agent status poll) fails
// for a set number of calls, so a running task has to survive an error flap.
type flakyHerdrState struct {
	mu            sync.Mutex
	panes         []herdrPane
	calls         []herdrSeen
	next          int
	lastCwd       string
	paneListFails int
}

func newFlakyHerdrState(t *testing.T) (*flakyHerdrState, string) {
	t.Helper()
	s := &flakyHerdrState{}
	sock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, herdrSeen{method, params})
		switch method {
		case "pane.list":
			if s.paneListFails > 0 {
				s.paneListFails--
				return nil, map[string]any{"code": "herdr_unavailable", "message": "herdr busy"}
			}
			return map[string]any{"panes": append([]herdrPane(nil), s.panes...)}, nil
		case "workspace.create":
			if cwd, _ := params["cwd"].(string); cwd != "" {
				s.lastCwd = cwd
			}
			s.next++
			ws := "ws_" + itoa(s.next)
			pn := "pn_" + itoa(s.next)
			s.panes = append(s.panes, herdrPane{
				PaneID: pn, WorkspaceID: ws, Agent: "codex", AgentStatus: "running",
			})
			return map[string]any{
				"workspace": map[string]any{"workspace_id": ws},
				"root_pane": map[string]any{"pane_id": pn},
			}, nil
		case "agent.prompt":
			if s.lastCwd != "" {
				if err := os.WriteFile(filepath.Join(s.lastCwd, "agent-change.txt"), []byte("x"), 0o644); err != nil {
					return nil, map[string]any{"code": "internal", "message": err.Error()}
				}
			}
			return map[string]any{"ok": true}, nil
		case "agent.start", "workspace.close":
			return map[string]any{"ok": true}, nil
		case "agent.read":
			return map[string]any{"text": "done\n"}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	return s, sock
}

func (s *flakyHerdrState) setStatus(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.panes {
		s.panes[i].AgentStatus = status
	}
}

func (s *flakyHerdrState) failPaneList(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paneListFails = n
}

func (s *flakyHerdrState) callsOf(method string) []herdrSeen {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []herdrSeen
	for _, c := range s.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// TestSchedulerSurvivesHerdrFlap runs a task while the fake herdr's status
// poll (pane.list) fails for several calls and then recovers. The run must
// survive the flap: same run, same agent, and the task still reaches review.
func TestSchedulerSurvivesHerdrFlap(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithCommit(t)
	herdr, sock := newFlakyHerdrState(t)
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "flap", BaseDir: repo, Agent: "codex", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "survive the flap")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	deadline := time.Now().Add(5 * time.Second)
	for len(herdr.callsOf("agent.prompt")) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no prompt sent")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Let the run settle into phase "running", then break the status poll for
	// a few ticks.
	time.Sleep(60 * time.Millisecond)
	herdr.failPaneList(5)
	time.Sleep(250 * time.Millisecond)
	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateRunning {
		t.Fatalf("task mid-flap = %s, want running", got.State)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].State != RunRunning {
		t.Fatalf("runs mid-flap = %+v err=%v, want one running", runs, err)
	}

	// herdr recovers and the agent reports idle: the same run finishes.
	herdr.failPaneList(0)
	herdr.setStatus("idle")
	waitTaskState(t, st, task.ID, StateReview)

	runs, err = st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs after flap = %+v err=%v, want 1", runs, err)
	}
	if runs[0].State != RunReview {
		t.Fatalf("run state after flap = %s, want review", runs[0].State)
	}
	if n := len(herdr.callsOf("agent.start")); n != 1 {
		t.Fatalf("agent.start calls = %d, want 1", n)
	}
	if n := len(herdr.callsOf("agent.prompt")); n != 1 {
		t.Fatalf("agent.prompt calls = %d, want 1", n)
	}
}
