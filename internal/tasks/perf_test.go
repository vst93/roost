package tasks

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkSchedulerDispatchIdle measures one dispatch pass on an idle store
// (one space, no queued tasks). No herdr calls happen on this path.
func BenchmarkSchedulerDispatchIdle(b *testing.B) {
	ctx := context.Background()
	dir := b.TempDir()
	st, err := Open(filepath.Join(dir, "tasks.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateSpace(ctx, Space{
		Name: "bench", BaseDir: dir, Agent: "codex", TargetBranch: "main", Concurrency: 2,
	}); err != nil {
		b.Fatal(err)
	}
	mod := NewModule(st, dir, filepath.Join(dir, "h.sock"))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mod.dispatch(ctx)
	}
}

// BenchmarkListTasks1000 measures one page of ListTasks (the API's max page
// size, 200) over 1000 tasks in one space with mixed states.
func BenchmarkListTasks1000(b *testing.B) {
	ctx := context.Background()
	st, err := Open(filepath.Join(b.TempDir(), "tasks.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	sp, err := st.CreateSpace(ctx, Space{
		Name: "bench", BaseDir: b.TempDir(), Agent: "codex", TargetBranch: "main", Concurrency: 2,
	})
	if err != nil {
		b.Fatal(err)
	}
	states := []State{StateBacklog, StateQueued, StateRunning, StateReview, StateDone, StateBlocked, StateCanceled}
	for i := 0; i < 1000; i++ {
		if _, err := st.CreateTask(ctx, Task{
			SpaceID: sp.ID,
			Title:   fmt.Sprintf("task %d", i),
			State:   states[i%len(states)],
		}); err != nil {
			b.Fatal(err)
		}
	}
	filter := TaskFilter{SpaceID: sp.ID, Limit: 200}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tasks, next, err := st.ListTasks(ctx, filter)
		if err != nil {
			b.Fatal(err)
		}
		if len(tasks) != 200 || next == "" {
			b.Fatalf("ListTasks returned %d tasks, next=%q", len(tasks), next)
		}
	}
}

// TestSchedulerIdleDoesNotSpin checks that an idle dispatch returns promptly
// instead of looping or sleeping, and that the tick loop with no work touches
// neither herdr nor the runs table.
func TestSchedulerIdleDoesNotSpin(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	st, mod, _ := startScheduler(t, sock)

	done := make(chan struct{})
	go func() {
		mod.dispatch(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("dispatch on an idle store did not return")
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	time.Sleep(150 * time.Millisecond)

	var runs, events int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs`).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if runs != 0 || events != 0 {
		t.Fatalf("idle ticks wrote runs=%d events=%d, want 0/0", runs, events)
	}
	if calls := len(herdr.callsOf("workspace.create")) + len(herdr.callsOf("agent.start")) +
		len(herdr.callsOf("agent.prompt")) + len(herdr.callsOf("pane.list")); calls != 0 {
		t.Fatalf("idle ticks made %d herdr calls, want 0", calls)
	}

	closed := make(chan struct{})
	go func() {
		_ = mod.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not stop the idle loop promptly")
	}
}
