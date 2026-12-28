package tasks

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneEventsRemovesOldOnly(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	now := nowUTC()
	old := now.AddDate(0, 0, -60)
	for i := 0; i < 2; i++ {
		if _, err := st.db.ExecContext(ctx,
			`INSERT INTO events(ts, kind, space_id, task_id, run_id, payload) VALUES(?,?,?,?,?,?)`,
			formatTime(old.Add(time.Duration(i)*time.Second)), "task.created", "", "", "", "{}"); err != nil {
			t.Fatalf("insert old event: %v", err)
		}
	}
	if _, err := st.AddEvent(ctx, Event{TS: now, Kind: "task.created"}); err != nil {
		t.Fatalf("insert recent event: %v", err)
	}
	if n, err := st.CountEvents(ctx); err != nil || n != 3 {
		t.Fatalf("CountEvents = %d, err = %v, want 3", n, err)
	}

	pruned, err := st.PruneEvents(ctx, now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if pruned != 2 {
		t.Fatalf("pruned = %d, want 2", pruned)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events after prune = %d, want 1", len(events))
	}
	if n, err := st.CountEvents(ctx); err != nil || n != 1 {
		t.Fatalf("CountEvents after prune = %d, err = %v, want 1", n, err)
	}
	again, err := st.PruneEvents(ctx, now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatalf("second prune: %v", err)
	}
	if again != 0 {
		t.Fatalf("second prune = %d, want 0", again)
	}
}
