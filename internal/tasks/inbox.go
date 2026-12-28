package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// InboxItem is one derived entry in the server inbox. It is not stored as a
// row: it is recomputed from the task state and its runs, with the read flag
// coming from the inbox_read table.
type InboxItem struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	TaskID    string    `json:"task_id"`
	SpaceID   string    `json:"space_id"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	RunID     string    `json:"run_id,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Read      bool      `json:"read"`
	UpdatedAt time.Time `json:"updated_at"`
}

// InboxCounts summarises open (unread, non-done) inbox items.
type InboxCounts struct {
	Open   int            `json:"open"`
	ByKind map[string]int `json:"by_kind"`
}

type inboxRun struct {
	id        string
	state     RunState
	err       string
	delivery  Delivery
	updatedAt time.Time
}

type inboxTaskRuns struct {
	latest   *inboxRun
	failed   *inboxRun
	conflict *inboxRun
}

func inboxKindRank(kind string) int {
	switch kind {
	case "review":
		return 0
	case "failed":
		return 1
	case "conflict":
		return 2
	case "done":
		return 3
	default:
		return 4
	}
}

func laterTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// deriveInbox recomputes every inbox item from the tasks/runs tables and
// applies the read marks. The returned slice is sorted with attention kinds
// (review, failed, conflict) before done, then newest-updated first.
func (s *Store) deriveInbox(ctx context.Context) ([]InboxItem, error) {
	runsByTask := map[string]*inboxTaskRuns{}
	runRows, err := s.db.QueryContext(ctx, `SELECT id, task_id, seq, state, error, delivery, updated_at
		FROM runs ORDER BY task_id, seq, id`)
	if err != nil {
		return nil, fmt.Errorf("tasks: list inbox runs: %w", err)
	}
	for runRows.Next() {
		var (
			r             inboxRun
			taskID        string
			seq           int
			state         string
			delivery, upd string
		)
		if err := runRows.Scan(&r.id, &taskID, &seq, &state, &r.err, &delivery, &upd); err != nil {
			runRows.Close()
			return nil, err
		}
		r.state = RunState(state)
		if delivery != "" && delivery != "{}" {
			if err := json.Unmarshal([]byte(delivery), &r.delivery); err != nil {
				runRows.Close()
				return nil, fmt.Errorf("tasks: decode inbox run delivery: %w", err)
			}
		}
		if r.updatedAt, err = parseTime(upd); err != nil {
			runRows.Close()
			return nil, fmt.Errorf("tasks: decode inbox run updated_at: %w", err)
		}
		entry := runsByTask[taskID]
		if entry == nil {
			entry = &inboxTaskRuns{}
			runsByTask[taskID] = entry
		}
		rr := r
		entry.latest = &rr
		if rr.state == RunFailed {
			entry.failed = &rr
		}
		if rr.delivery.Integration == "conflict" {
			entry.conflict = &rr
		}
	}
	if err := runRows.Err(); err != nil {
		runRows.Close()
		return nil, fmt.Errorf("tasks: list inbox runs: %w", err)
	}
	runRows.Close()

	readSet := map[string]bool{}
	readRows, err := s.db.QueryContext(ctx, `SELECT id FROM inbox_read`)
	if err != nil {
		return nil, fmt.Errorf("tasks: read inbox_read: %w", err)
	}
	for readRows.Next() {
		var id string
		if err := readRows.Scan(&id); err != nil {
			readRows.Close()
			return nil, err
		}
		readSet[id] = true
	}
	if err := readRows.Err(); err != nil {
		readRows.Close()
		return nil, fmt.Errorf("tasks: read inbox_read: %w", err)
	}
	readRows.Close()

	taskRows, err := s.db.QueryContext(ctx, `SELECT id, space_id, number, title, state, updated_at FROM tasks`)
	if err != nil {
		return nil, fmt.Errorf("tasks: list inbox tasks: %w", err)
	}
	defer taskRows.Close()

	items := []InboxItem{}
	for taskRows.Next() {
		var (
			id, spaceID, title, state, upd string
			number                         int
		)
		if err := taskRows.Scan(&id, &spaceID, &number, &title, &state, &upd); err != nil {
			return nil, err
		}
		updatedAt, err := parseTime(upd)
		if err != nil {
			return nil, fmt.Errorf("tasks: decode inbox task updated_at: %w", err)
		}
		st := State(state)
		runs := runsByTask[id]
		add := func(kind, runID, reason string, ts time.Time) {
			itemID := kind + ":" + id
			items = append(items, InboxItem{
				ID:        itemID,
				Kind:      kind,
				TaskID:    id,
				SpaceID:   spaceID,
				Number:    number,
				Title:     title,
				RunID:     runID,
				Reason:    reason,
				Read:      readSet[itemID],
				UpdatedAt: ts,
			})
		}
		switch st {
		case StateReview:
			runID := ""
			ts := updatedAt
			if runs != nil && runs.latest != nil {
				runID = runs.latest.id
				ts = laterTime(ts, runs.latest.updatedAt)
			}
			add("review", runID, "", ts)
		case StateBlocked:
			runID, reason := "", ""
			ts := updatedAt
			if runs != nil && runs.failed != nil {
				runID = runs.failed.id
				reason = runs.failed.err
				ts = laterTime(ts, runs.failed.updatedAt)
			}
			add("failed", runID, reason, ts)
		case StateDone:
			add("done", "", "", updatedAt)
		}
		if st != StateDone && st != StateCanceled && runs != nil && runs.conflict != nil {
			ts := laterTime(updatedAt, runs.conflict.updatedAt)
			add("conflict", runs.conflict.id, runs.conflict.delivery.Note, ts)
		}
	}
	if err := taskRows.Err(); err != nil {
		return nil, fmt.Errorf("tasks: list inbox tasks: %w", err)
	}

	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := inboxKindRank(items[i].Kind), inboxKindRank(items[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID < items[j].ID
	})
	return items, nil
}

func inboxCounts(items []InboxItem) InboxCounts {
	counts := InboxCounts{ByKind: map[string]int{}}
	for _, item := range items {
		if item.Read || item.Kind == "done" {
			continue
		}
		counts.Open++
		counts.ByKind[item.Kind]++
	}
	return counts
}

// ListInbox returns all derived inbox items (or only unread ones when
// onlyOpen is set) together with the open counts.
func (s *Store) ListInbox(ctx context.Context, onlyOpen bool) ([]InboxItem, InboxCounts, error) {
	items, err := s.deriveInbox(ctx)
	if err != nil {
		return nil, InboxCounts{}, err
	}
	counts := inboxCounts(items)
	if onlyOpen {
		filtered := items[:0]
		for _, item := range items {
			if !item.Read {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	if items == nil {
		items = []InboxItem{}
	}
	return items, counts, nil
}

// AckInbox marks one inbox item read and returns it. Unknown ids return
// ErrNotFound. Re-acking is idempotent.
func (s *Store) AckInbox(ctx context.Context, id string) (InboxItem, error) {
	items, err := s.deriveInbox(ctx)
	if err != nil {
		return InboxItem{}, err
	}
	idx := -1
	for i := range items {
		if items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return InboxItem{}, ErrNotFound
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO inbox_read(id, read_at) VALUES(?, ?)
		ON CONFLICT(id) DO UPDATE SET read_at=excluded.read_at`, id, formatTime(nowUTC())); err != nil {
		return InboxItem{}, fmt.Errorf("tasks: ack inbox item: %w", err)
	}
	items[idx].Read = true
	return items[idx], nil
}

// AckAllInbox marks every currently unread item read and returns how many
// items were newly marked.
func (s *Store) AckAllInbox(ctx context.Context) (int, error) {
	items, err := s.deriveInbox(ctx)
	if err != nil {
		return 0, err
	}
	ids := []string{}
	for _, item := range items {
		if !item.Read {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("tasks: begin ack all inbox: %w", err)
	}
	defer tx.Rollback()
	now := formatTime(nowUTC())
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO inbox_read(id, read_at) VALUES(?, ?)
			ON CONFLICT(id) DO UPDATE SET read_at=excluded.read_at`, id, now); err != nil {
			return 0, fmt.Errorf("tasks: ack all inbox: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("tasks: commit ack all inbox: %w", err)
	}
	return len(ids), nil
}
