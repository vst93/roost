package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

func inboxAdvance(t *testing.T, st *Store, id string, states ...State) {
	t.Helper()
	for _, to := range states {
		if _, err := st.TransitionTask(context.Background(), id, to); err != nil {
			t.Fatalf("transition %s -> %s: %v", id, to, err)
		}
	}
}

func inboxSetUpdated(t *testing.T, st *Store, table, id, ts string) {
	t.Helper()
	q := "UPDATE " + table + " SET updated_at = ? WHERE id = ?"
	if _, err := st.db.ExecContext(context.Background(), q, ts, id); err != nil {
		t.Fatalf("set %s.updated_at: %v", table, err)
	}
}

func TestInboxDerivesNeedsAttention(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)

	mk := func(title string) Task {
		t.Helper()
		tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}

	review := mk("review me")
	inboxAdvance(t, st, review.ID, StateQueued, StateRunning, StateReview)
	reviewRun, err := st.CreateRun(ctx, Run{TaskID: review.ID, State: RunReview})
	if err != nil {
		t.Fatal(err)
	}
	inboxSetUpdated(t, st, "tasks", review.ID, "2025-01-04T00:00:00Z")
	inboxSetUpdated(t, st, "runs", reviewRun.ID, "2025-01-04T01:00:00Z")

	blocked := mk("failed me")
	inboxAdvance(t, st, blocked.ID, StateQueued, StateRunning, StateBlocked)
	failedRun, err := st.CreateRun(ctx, Run{TaskID: blocked.ID, State: RunFailed, Error: "boom"})
	if err != nil {
		t.Fatal(err)
	}
	inboxSetUpdated(t, st, "tasks", blocked.ID, "2025-01-04T00:00:00Z")
	inboxSetUpdated(t, st, "runs", failedRun.ID, "2025-01-04T02:00:00Z")

	conflict := mk("conflicts")
	conflictRun, err := st.CreateRun(ctx, Run{
		TaskID: conflict.ID, State: RunReview,
		Delivery: Delivery{Integration: "conflict", Note: "merge conflict: files"},
	})
	if err != nil {
		t.Fatal(err)
	}
	inboxSetUpdated(t, st, "tasks", conflict.ID, "2025-01-04T03:00:00Z")
	inboxSetUpdated(t, st, "runs", conflictRun.ID, "2025-01-04T02:30:00Z")

	done := mk("all done")
	if _, err := st.MoveTask(ctx, done.ID, StateDone, ""); err != nil {
		t.Fatal(err)
	}
	inboxSetUpdated(t, st, "tasks", done.ID, "2025-01-04T05:00:00Z")

	queued := mk("still queued")
	inboxAdvance(t, st, queued.ID, StateQueued)

	items, counts, err := st.ListInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	wantKinds := []string{"review", "failed", "conflict", "done"}
	if len(items) != len(wantKinds) {
		t.Fatalf("items = %+v, want %d items", items, len(wantKinds))
	}
	for i, want := range wantKinds {
		if items[i].Kind != want {
			t.Fatalf("items[%d].Kind = %q, want %q (order: %+v)", i, items[i].Kind, want, items)
		}
		if items[i].Read {
			t.Fatalf("items[%d] should start unread", i)
		}
	}
	if items[0].ID != "review:"+review.ID || items[0].RunID != reviewRun.ID {
		t.Fatalf("review item = %+v", items[0])
	}
	if items[0].UpdatedAt.Format("2006-01-02T15:04:05Z07:00") != "2025-01-04T01:00:00Z" {
		t.Fatalf("review updated_at = %v, want newer run time", items[0].UpdatedAt)
	}
	if items[1].ID != "failed:"+blocked.ID || items[1].Reason != "boom" || items[1].RunID != failedRun.ID {
		t.Fatalf("failed item = %+v", items[1])
	}
	if items[2].ID != "conflict:"+conflict.ID || items[2].Reason != "merge conflict: files" || items[2].RunID != conflictRun.ID {
		t.Fatalf("conflict item = %+v", items[2])
	}
	if items[3].ID != "done:"+done.ID {
		t.Fatalf("done item = %+v", items[3])
	}
	for _, item := range items {
		if item.TaskID == queued.ID {
			t.Fatalf("queued task unexpectedly produced item: %+v", item)
		}
	}
	if counts.Open != 3 || counts.ByKind["review"] != 1 || counts.ByKind["failed"] != 1 || counts.ByKind["conflict"] != 1 {
		t.Fatalf("counts = %+v, want open=3 by_kind review/failed/conflict=1", counts)
	}
	if counts.ByKind["done"] != 0 {
		t.Fatalf("done should not be counted open: %+v", counts)
	}
}

func TestInboxAckMarksReadAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "review me"})
	if err != nil {
		t.Fatal(err)
	}
	inboxAdvance(t, st, tk.ID, StateQueued, StateRunning, StateReview)
	h := NewHandler(st)
	id := "review:" + tk.ID

	rec := doJSON(t, h, http.MethodGet, "/inbox", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /inbox status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Items  []InboxItem `json:"items"`
		Counts InboxCounts `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Counts.Open != 1 || len(listed.Items) != 1 || listed.Items[0].Read {
		t.Fatalf("initial inbox = %+v", listed)
	}

	ackBody, _ := json.Marshal(map[string]string{"id": id})
	rec = doJSON(t, h, http.MethodPost, "/inbox/ack", string(ackBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("ack status=%d body=%s", rec.Code, rec.Body.String())
	}
	var acked struct {
		Item InboxItem `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &acked); err != nil {
		t.Fatal(err)
	}
	if !acked.Item.Read || acked.Item.ID != id {
		t.Fatalf("acked item = %+v", acked.Item)
	}

	rec = doJSON(t, h, http.MethodGet, "/inbox", "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Counts.Open != 0 || len(listed.Items) != 1 || !listed.Items[0].Read {
		t.Fatalf("after ack inbox = %+v", listed)
	}

	rec = doJSON(t, h, http.MethodPost, "/inbox/ack", string(ackBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat ack status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/inbox?only_open=1", "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 0 {
		t.Fatalf("only_open after ack = %+v, want empty", listed.Items)
	}
}

func TestInboxAckUnknownIs404(t *testing.T) {
	_, h := newTestAPI(t)
	rec := doJSON(t, h, http.MethodPost, "/inbox/ack", `{"id":"review:tk_missing"}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown ack status=%d body=%s, want 404", rec.Code, rec.Body.String())
	}
}

func TestInboxMigrationFromV6(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tasks.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "keep me"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE inbox_read`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 6`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = Open(path)
	if err != nil {
		t.Fatalf("reopen v6 store: %v", err)
	}
	defer st.Close()
	got, err := st.GetTask(ctx, tk.ID)
	if err != nil || got.Title != "keep me" {
		t.Fatalf("old task after migration = %+v, err=%v", got, err)
	}
	var name string
	if err := st.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='inbox_read'`).Scan(&name); err != nil {
		t.Fatalf("inbox_read table missing after migration: %v", err)
	}
	var version int
	if err := st.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 11 {
		t.Fatalf("user_version = %d, err=%v, want 11", version, err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO inbox_read(id, read_at) VALUES('review:x', '2025-01-04T00:00:00Z')`); err != nil {
		t.Fatalf("inbox_read insert after migration: %v", err)
	}
}
