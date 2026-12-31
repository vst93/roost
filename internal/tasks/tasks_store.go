package tasks

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func newID(prefix string) (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("tasks: generate %s id: %w", prefix, err)
	}
	return prefix + hex.EncodeToString(buf), nil
}

func normalizeTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if n := len([]rune(title)); n < 1 || n > 200 {
		return "", ValidationError{Field: "title", Problem: "must be 1..200 characters"}
	}
	return title, nil
}

// titleFromBody is the title a task without one of its own gets: the first
// non-empty line of its body, capped so a paragraph does not become a title.
func titleFromBody(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			runes := []rune(line)
			if len(runes) > 80 {
				runes = runes[:80]
			}
			return string(runes)
		}
	}
	return ""
}

func taskTitleFrom(title, body string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = titleFromBody(body)
	}
	if title == "" {
		return "", ValidationError{Field: "title", Problem: "title or body must not be empty"}
	}
	return normalizeTitle(title)
}

func isTerminal(st State) bool {
	return st == StateDone || st == StateCanceled
}

// validateDeps checks the deps of task self against existing rows: each dep
// must exist in the same space, not be self, and the graph must stay acyclic.
// It returns the deduplicated dep list.
func validateDeps(ctx context.Context, q interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, selfID, spaceID string, deps []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, dep := range deps {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		if dep == selfID {
			return nil, ValidationError{Field: "deps", Problem: "must not reference the task itself"}
		}
		if seen[dep] {
			continue
		}
		seen[dep] = true
		var depSpace string
		err := q.QueryRowContext(ctx, `SELECT space_id FROM tasks WHERE id = ?`, dep).Scan(&depSpace)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ValidationError{Field: "deps", Problem: fmt.Sprintf("unknown task %q", dep)}
		}
		if err != nil {
			return nil, fmt.Errorf("tasks: read dep %q: %w", dep, err)
		}
		if depSpace != spaceID {
			return nil, ValidationError{Field: "deps", Problem: fmt.Sprintf("task %q is in another space", dep)}
		}
		out = append(out, dep)
	}
	// Cycle check: walk task → deps from each dep; reaching selfID is a cycle.
	visited := map[string]bool{}
	var walk func(id string) (bool, error)
	walk = func(id string) (bool, error) {
		if id == selfID {
			return true, nil
		}
		if visited[id] {
			return false, nil
		}
		visited[id] = true
		var raw string
		err := q.QueryRowContext(ctx, `SELECT deps FROM tasks WHERE id = ?`, id).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("tasks: read deps of %q: %w", id, err)
		}
		var next []string
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &next); err != nil {
				return false, fmt.Errorf("tasks: decode deps of %q: %w", id, err)
			}
		}
		for _, n := range next {
			hit, err := walk(n)
			if err != nil {
				return false, err
			}
			if hit {
				return true, nil
			}
		}
		return false, nil
	}
	for _, dep := range out {
		hit, err := walk(dep)
		if err != nil {
			return nil, err
		}
		if hit {
			return nil, ValidationError{Field: "deps", Problem: "dependency cycle"}
		}
	}
	return out, nil
}

// CreateTask normalizes, validates and inserts a task plus its task.created event.
func (s *Store) CreateTask(ctx context.Context, t Task) (Task, error) {
	title, err := taskTitleFrom(t.Title, t.Body)
	if err != nil {
		return Task{}, err
	}
	t.Title = title
	if t.Delivery != "" && !validDelivery(t.Delivery) {
		return Task{}, ValidationError{Field: "delivery", Problem: "must be auto, manual or none"}
	}
	if t.SpaceID == "" {
		return Task{}, ValidationError{Field: "space_id", Problem: "must not be empty"}
	}
	if _, err := s.GetSpace(ctx, t.SpaceID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Task{}, ValidationError{Field: "space_id", Problem: fmt.Sprintf("unknown space %q", t.SpaceID)}
		}
		return Task{}, err
	}
	if err := s.validateAgentRef(ctx, t.AgentID); err != nil {
		return Task{}, err
	}
	if t.ID == "" {
		id, err := newID("tk_")
		if err != nil {
			return Task{}, err
		}
		t.ID = id
	}
	if t.State == "" {
		t.State = StateBacklog
	}
	deps, err := validateDeps(ctx, s.db, t.ID, t.SpaceID, t.Deps)
	if err != nil {
		return Task{}, err
	}
	t.Deps = deps
	depsJSON, err := json.Marshal(t.Deps)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode deps: %w", err)
	}
	attachments, moves, err := s.prepareTaskAttachments(ctx, t.ID, t.Attachments)
	if err != nil {
		return Task{}, err
	}
	t.Attachments = attachments
	attsJSON, err := json.Marshal(t.Attachments)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode attachments: %w", err)
	}
	cleanupStaging, rollbackMoves, err := moveTaskUploads(moves)
	if err != nil {
		return Task{}, err
	}
	moved := true
	defer func() {
		if moved {
			rollbackMoves()
		}
	}()
	now := nowUTC()
	t.Revision = 1
	t.CreatedAt = now
	t.UpdatedAt = now

	t.StageRank = 0
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: begin create task: %w", err)
	}
	defer tx.Rollback()
	// Number and position are allocated in the same statement so the write lock
	// is taken once: number is per-space, position queues behind any queued task.
	if err := tx.QueryRowContext(ctx, `INSERT INTO tasks(
		id, space_id, agent_id, title, body, acceptance, priority, number, position, delivery, state, deps, attachments, revision, created_at, updated_at
	) SELECT ?, ?, ?, ?, ?, ?, ?,
		(SELECT COALESCE(MAX(number), 0) + 1 FROM tasks WHERE space_id = ?),
		(SELECT CASE
			WHEN COALESCE(MAX(position), 0) > 0 THEN MAX(position) + 1
			ELSE (SELECT COALESCE(MAX(number), 0) + 1 FROM tasks WHERE space_id = ?)
		END FROM tasks WHERE space_id = ? AND state = 'queued'),
		?, ?, ?, ?, ?, ?, ?
	RETURNING number, position`,
		t.ID, t.SpaceID, t.AgentID, t.Title, t.Body, t.Acceptance, t.Priority,
		t.SpaceID, t.SpaceID, t.SpaceID,
		t.Delivery, string(t.State), string(depsJSON), string(attsJSON), t.Revision, formatTime(t.CreatedAt), formatTime(t.UpdatedAt),
	).Scan(&t.Number, &t.Position); err != nil {
		return Task{}, fmt.Errorf("tasks: insert task: %w", err)
	}
	if err := updateTaskUploadRowsTx(ctx, tx, t.ID, moves); err != nil {
		return Task{}, err
	}
	// The timeline's "Created" entry reads this payload back, so it keeps
	// the description itself: the task's body is shown nowhere else.
	payload, err := json.Marshal(map[string]any{"title": t.Title, "body": t.Body, "state": string(t.State)})
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode event: %w", err)
	}
	if _, err := insertEvent(ctx, tx, Event{
		TS: now, Kind: "task.created", SpaceID: t.SpaceID, TaskID: t.ID, Payload: json.RawMessage(payload),
	}); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("tasks: commit task: %w", err)
	}
	moved = false
	cleanupStaging()
	return t, nil
}

func taskColumns() string {
	return `id, space_id, agent_id, title, body, acceptance, priority, number, position, stage_rank, delivery, state, deps, attachments, revision, created_at, updated_at`
}

func scanTask(sc scanner) (Task, error) {
	var (
		t                    Task
		state, deps, attsRaw string
		created, updat       string
	)
	if err := sc.Scan(&t.ID, &t.SpaceID, &t.AgentID, &t.Title, &t.Body, &t.Acceptance, &t.Priority, &t.Number, &t.Position, &t.StageRank, &t.Delivery,
		&state, &deps, &attsRaw, &t.Revision, &created, &updat); err != nil {
		return Task{}, err
	}
	t.State = State(state)
	t.Deps = []string{}
	if deps != "" {
		if err := json.Unmarshal([]byte(deps), &t.Deps); err != nil {
			return Task{}, fmt.Errorf("tasks: decode deps: %w", err)
		}
	}
	if t.Deps == nil {
		t.Deps = []string{}
	}
	t.Attachments = []TaskAttachment{}
	if strings.TrimSpace(attsRaw) != "" && attsRaw != "null" {
		if err := json.Unmarshal([]byte(attsRaw), &t.Attachments); err != nil {
			return Task{}, fmt.Errorf("tasks: decode attachments: %w", err)
		}
	}
	if t.Attachments == nil {
		t.Attachments = []TaskAttachment{}
	}
	var err error
	if t.CreatedAt, err = parseTime(created); err != nil {
		return Task{}, fmt.Errorf("tasks: decode created_at: %w", err)
	}
	if t.UpdatedAt, err = parseTime(updat); err != nil {
		return Task{}, fmt.Errorf("tasks: decode updated_at: %w", err)
	}
	return t, nil
}

// GetTask returns one task by id.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+taskColumns()+` FROM tasks WHERE id = ?`, id)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, err
}

// ListTasks returns tasks newest first, with a cursor for the next page.
func (s *Store) ListTasks(ctx context.Context, f TaskFilter) ([]Task, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	where := []string{}
	args := []any{}
	if f.SpaceID != "" {
		where = append(where, "space_id = ?")
		args = append(args, f.SpaceID)
	}
	if f.State != "" {
		where = append(where, "state = ?")
		args = append(args, f.State)
	}
	if f.Cursor != "" {
		var created string
		err := s.db.QueryRowContext(ctx, `SELECT created_at FROM tasks WHERE id = ?`, f.Cursor).Scan(&created)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, "", fmt.Errorf("tasks: read cursor: %w", err)
		}
		if err == nil {
			where = append(where, "(created_at < ? OR (created_at = ? AND id < ?))")
			args = append(args, created, created, f.Cursor)
		}
	}
	q := `SELECT ` + taskColumns() + ` FROM tasks`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", fmt.Errorf("tasks: list tasks: %w", err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("tasks: list tasks: %w", err)
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[len(out)-1].ID
	}
	return out, next, nil
}

// UpdateTask applies t to the stored task if its revision still matches.
// State is never changed here; use TransitionTask.
func (s *Store) UpdateTask(ctx context.Context, t Task) (Task, error) {
	if t.ID == "" {
		return Task{}, ErrNotFound
	}
	existing, err := s.GetTask(ctx, t.ID)
	if err != nil {
		return Task{}, err
	}
	title, err := taskTitleFrom(t.Title, t.Body)
	if err != nil {
		return Task{}, err
	}
	t.Title = title
	if t.Delivery != "" && !validDelivery(t.Delivery) {
		return Task{}, ValidationError{Field: "delivery", Problem: "must be auto, manual or none"}
	}
	if t.SpaceID == "" {
		t.SpaceID = existing.SpaceID
	}
	if err := s.validateAgentRef(ctx, t.AgentID); err != nil {
		return Task{}, err
	}
	deps, err := validateDeps(ctx, s.db, t.ID, existing.SpaceID, t.Deps)
	if err != nil {
		return Task{}, err
	}
	depsJSON, err := json.Marshal(deps)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode deps: %w", err)
	}
	// A PATCH from an older client omits attachments entirely: keep the
	// stored list. An explicit [] removes them.
	requestedAtts := t.Attachments
	if requestedAtts == nil {
		requestedAtts = existing.Attachments
	}
	attachments, moves, err := s.prepareTaskAttachments(ctx, t.ID, requestedAtts)
	if err != nil {
		return Task{}, err
	}
	t.Attachments = attachments
	attsJSON, err := json.Marshal(t.Attachments)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode attachments: %w", err)
	}
	keep := map[string]bool{}
	for _, att := range t.Attachments {
		keep[att.ID] = true
	}
	var removed []taskUploadRow
	for _, old := range existing.Attachments {
		if keep[old.ID] {
			continue
		}
		if row, rerr := s.taskUploadRowByID(ctx, old.ID); rerr == nil && row.TaskID == t.ID {
			removed = append(removed, row)
		}
	}
	cleanupStaging, rollbackMoves, err := moveTaskUploads(moves)
	if err != nil {
		return Task{}, err
	}
	moved := true
	defer func() {
		if moved {
			rollbackMoves()
		}
	}()
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: begin update task: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE tasks SET
		agent_id=?, title=?, body=?, acceptance=?, priority=?, delivery=?, deps=?, attachments=?, revision=revision+1, updated_at=?
		WHERE id=? AND revision=?`,
		t.AgentID, t.Title, t.Body, t.Acceptance, t.Priority, t.Delivery, string(depsJSON), string(attsJSON), formatTime(now),
		t.ID, t.Revision)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: update task: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, fmt.Errorf("tasks: update task: %w", err)
	}
	if n == 0 {
		return Task{}, ErrConflict
	}
	if err := updateTaskUploadRowsTx(ctx, tx, t.ID, moves); err != nil {
		return Task{}, err
	}
	if err := deleteRemovedUploadsTx(ctx, tx, t.ID, removed); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("tasks: commit update task: %w", err)
	}
	moved = false
	cleanupStaging()
	_ = removeUploadFiles(removed)
	return s.GetTask(ctx, t.ID)
}

// DeleteTask removes a task together with its runs, its events and inbox read
// marks, and drops the id from every other task's dependency list.
func (s *Store) DeleteTask(ctx context.Context, id string) error {
	if _, err := s.GetTask(ctx, id); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tasks: begin delete task: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, deps FROM tasks WHERE id <> ? AND deps LIKE ?`, id, "%"+id+"%")
	if err != nil {
		return fmt.Errorf("tasks: read dependent tasks: %w", err)
	}
	type depRow struct {
		id   string
		deps []string
	}
	var updates []depRow
	for rows.Next() {
		var tid, raw string
		if err := rows.Scan(&tid, &raw); err != nil {
			rows.Close()
			return fmt.Errorf("tasks: read dependent task: %w", err)
		}
		var deps []string
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &deps); err != nil {
				rows.Close()
				return fmt.Errorf("tasks: decode deps of %q: %w", tid, err)
			}
		}
		kept := make([]string, 0, len(deps))
		changed := false
		for _, dep := range deps {
			if dep == id {
				changed = true
				continue
			}
			kept = append(kept, dep)
		}
		if changed {
			updates = append(updates, depRow{tid, kept})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("tasks: read dependent tasks: %w", err)
	}
	rows.Close()
	now := formatTime(nowUTC())
	for _, u := range updates {
		raw, err := json.Marshal(u.deps)
		if err != nil {
			return fmt.Errorf("tasks: encode deps: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET deps=?, revision=revision+1, updated_at=? WHERE id=?`,
			string(raw), now, u.id); err != nil {
			return fmt.Errorf("tasks: clear dependency: %w", err)
		}
	}
	inboxIDs := []any{"review:" + id, "failed:" + id, "conflict:" + id, "done:" + id}
	if _, err := tx.ExecContext(ctx, `DELETE FROM inbox_read WHERE id IN (?,?,?,?)`, inboxIDs...); err != nil {
		return fmt.Errorf("tasks: delete task inbox marks: %w", err)
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`DELETE FROM runs WHERE task_id = ?`, []any{id}},
		{`DELETE FROM events WHERE task_id = ?`, []any{id}},
		{`DELETE FROM task_uploads WHERE task_id = ?`, []any{id}},
	} {
		if _, err := tx.ExecContext(ctx, stmt.q, stmt.args...); err != nil {
			return fmt.Errorf("tasks: delete task: %w", err)
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("tasks: delete task: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("tasks: delete task: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tasks: commit delete task: %w", err)
	}
	return nil
}

var taskTransitions = map[State]map[State]bool{
	StateBacklog:     {StateQueued: true},
	StateQueued:      {StateRunning: true},
	StateRunning:     {StateQueued: true, StateIntegrating: true, StateReview: true, StateDone: true, StateBlocked: true},
	StateReview:      {StateDone: true, StateQueued: true, StateIntegrating: true},
	StateIntegrating: {StateQueued: true, StateReview: true, StateDone: true, StateBlocked: true},
	StateBlocked:     {StateQueued: true},
}

func canTransition(from, to State) bool {
	if to == StateCanceled {
		return !isTerminal(from)
	}
	return taskTransitions[from][to]
}

// TransitionTask moves a task to state to and records a task.state event.
// Terminal states (done, canceled) cannot transition; use ReopenTask for that.
func (s *Store) TransitionTask(ctx context.Context, id string, to State) (Task, error) {
	return s.transitionTask(ctx, id, to, false)
}

// ReopenTask moves a review, done or canceled task back to queued.
func (s *Store) ReopenTask(ctx context.Context, id string) (Task, error) {
	return s.transitionTask(ctx, id, StateQueued, true)
}

func (s *Store) transitionTask(ctx context.Context, id string, to State, reopen bool) (Task, error) {
	existing, err := s.GetTask(ctx, id)
	if err != nil {
		return Task{}, err
	}
	allowed := canTransition(existing.State, to)
	if reopen {
		allowed = existing.State == StateReview || existing.State == StateDone || existing.State == StateCanceled
		if allowed {
			to = StateQueued
		}
	}
	if !allowed {
		return Task{}, fmt.Errorf("%w: %s → %s", ErrConflict, existing.State, to)
	}
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: begin transition: %w", err)
	}
	defer tx.Rollback()
	task, err := transitionTaskTx(ctx, tx, existing, to, now)
	if err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("tasks: commit transition: %w", err)
	}
	if to == StateDone || to == StateCanceled {
		_ = s.cleanupTaskUploads(ctx, id)
	}
	return task, nil
}

func transitionTaskTx(ctx context.Context, tx *sql.Tx, existing Task, to State, now time.Time) (Task, error) {
	res, err := tx.ExecContext(ctx, `UPDATE tasks SET state=?, stage_rank=0, revision=revision+1, updated_at=?
		WHERE id=? AND revision=?`,
		string(to), formatTime(now), existing.ID, existing.Revision)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: transition task: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, fmt.Errorf("tasks: transition task: %w", err)
	}
	if n == 0 {
		return Task{}, ErrConflict
	}
	payload, err := json.Marshal(map[string]string{"from": string(existing.State), "to": string(to)})
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode event: %w", err)
	}
	if _, err := insertEvent(ctx, tx, Event{
		TS: now, Kind: "task.state", SpaceID: existing.SpaceID, TaskID: existing.ID, Payload: json.RawMessage(payload),
	}); err != nil {
		return Task{}, err
	}
	existing.State = to
	existing.StageRank = 0
	existing.Revision++
	existing.UpdatedAt = now
	return existing, nil
}

// followUp queues a follow-up and records its comment atomically. A blocked
// task also gets the manual retry event in the same transaction.
func (s *Store) followUp(ctx context.Context, id, text string) (Task, Event, error) {
	return s.followUpWith(ctx, id, text, nil)
}

// followUpWith is followUp with extra payload fields on the comment event,
// such as the flag marking a system-generated conflict resolution prompt.
func (s *Store) followUpWith(ctx context.Context, id, text string, extra map[string]any) (Task, Event, error) {
	existing, err := s.GetTask(ctx, id)
	if err != nil {
		return Task{}, Event{}, err
	}

	needsTransition := false
	reopen := false
	switch existing.State {
	case StateBacklog, StateReview, StateBlocked:
		needsTransition = true
	case StateDone, StateCanceled:
		needsTransition = true
		reopen = true
	case StateQueued, StateRunning, StateIntegrating:
	default:
		return Task{}, Event{}, fmt.Errorf("%w: %s: cannot follow up", ErrConflict, existing.State)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, Event{}, fmt.Errorf("tasks: begin followup: %w", err)
	}
	defer tx.Rollback()
	now := nowUTC()
	task := existing
	if needsTransition {
		allowed := canTransition(existing.State, StateQueued)
		if reopen {
			allowed = existing.State == StateReview || existing.State == StateDone || existing.State == StateCanceled
		}
		if !allowed {
			return Task{}, Event{}, fmt.Errorf("%w: %s → %s", ErrConflict, existing.State, StateQueued)
		}
		task, err = transitionTaskTx(ctx, tx, existing, StateQueued, now)
		if err != nil {
			return Task{}, Event{}, err
		}
	}
	if existing.State == StateBlocked {
		if _, err := insertEvent(ctx, tx, Event{
			TS: now, Kind: "task.retry", SpaceID: existing.SpaceID, TaskID: id,
			Payload: map[string]any{"auto": false, "attempt": 0, "reason": "followup"},
		}); err != nil {
			return Task{}, Event{}, err
		}
	}
	payload := map[string]any{"text": text, "followup": true}
	for k, v := range extra {
		payload[k] = v
	}
	event, err := insertEvent(ctx, tx, Event{
		TS: now, Kind: "task.comment", SpaceID: existing.SpaceID, TaskID: id,
		Payload: payload,
	})
	if err != nil {
		return Task{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, Event{}, fmt.Errorf("tasks: commit followup: %w", err)
	}
	return task, event, nil
}

var movableStates = map[State]bool{
	StateBacklog:  true,
	StateQueued:   true,
	StateReview:   true,
	StateDone:     true,
	StateCanceled: true,
}

func validMoveState(to State) bool {
	return movableStates[to]
}

// MoveTask moves a task to any movable state (backlog, queued, review, done or
// canceled), including out of terminal states, and records a manual task.state
// event carrying the note.
func (s *Store) MoveTask(ctx context.Context, id string, to State, note string) (Task, error) {
	return s.moveTask(ctx, id, to, note, "", nil)
}

func (s *Store) moveTask(ctx context.Context, id string, to State, note string, from State, before *string) (Task, error) {
	if !validMoveState(to) {
		return Task{}, ValidationError{Field: "state", Problem: "must be backlog, queued, review, done or canceled"}
	}
	if n := len([]rune(note)); n > 500 {
		return Task{}, ValidationError{Field: "note", Problem: "must be at most 500 characters"}
	}
	existing, err := s.GetTask(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if from != "" && existing.State != from {
		return Task{}, ErrConflict
	}
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: begin move: %w", err)
	}
	defer tx.Rollback()
	// A queued card may have been dispatched since the client saw it. Only
	// cancellation can take an active run out of the scheduler's hands.
	res, err := tx.ExecContext(ctx, `UPDATE tasks SET state=?, stage_rank=0, revision=revision+1, updated_at=?
		WHERE id=? AND revision=? AND (? OR NOT EXISTS (
			SELECT 1 FROM runs WHERE task_id=? AND state IN ('starting','running')
		))`,
		string(to), formatTime(now), id, existing.Revision, to == StateCanceled, id)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: move task: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, fmt.Errorf("tasks: move task: %w", err)
	}
	if n == 0 {
		return Task{}, ErrConflict
	}
	payload, err := json.Marshal(map[string]any{
		"from": string(existing.State), "to": string(to), "manual": true, "note": note,
	})
	if err != nil {
		return Task{}, fmt.Errorf("tasks: encode event: %w", err)
	}
	if _, err := insertEvent(ctx, tx, Event{
		TS: now, Kind: "task.state", SpaceID: existing.SpaceID, TaskID: id, Payload: json.RawMessage(payload),
	}); err != nil {
		return Task{}, err
	}
	if existing.State == StateBlocked && to == StateQueued {
		if _, err := insertEvent(ctx, tx, Event{TS: now, Kind: "task.retry", SpaceID: existing.SpaceID, TaskID: id,
			Payload: map[string]any{"auto": false, "attempt": 0, "reason": "manual move"}}); err != nil {
			return Task{}, err
		}
	}
	if before != nil {
		existing.State = to
		if err := placeTask(ctx, tx, existing, 0, before, now); err != nil {
			return Task{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("tasks: commit move: %w", err)
	}
	if to == StateDone || to == StateCanceled {
		_ = s.cleanupTaskUploads(ctx, id)
	}
	return s.GetTask(ctx, id)
}

// ReorderTask moves a queued task to position (0-based, clamped) among its
// space's queued tasks, rewrites their positions to 0..n-1 and records a
// task.reordered event.
func (s *Store) ReorderTask(ctx context.Context, id string, position int) (Task, error) {
	return s.reorderTask(ctx, id, StateQueued, position, nil)
}

func (s *Store) reorderTask(ctx context.Context, id string, expected State, position int, before *string) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scanTask(tx.QueryRowContext(ctx, "SELECT "+taskColumns()+" FROM tasks WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	if t.State != expected {
		return Task{}, ErrConflict
	}
	if err := placeTask(ctx, tx, t, position, before, nowUTC()); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, id)
}

// A drag names the next card, so filters and concurrent moves can't silently
// turn an index into a different destination. Legacy queue controls use indices.
func placeTask(ctx context.Context, tx *sql.Tx, t Task, position int, before *string, now time.Time) error {
	column, order := "stage_rank", "stage_rank, created_at DESC, id DESC"
	first, second := t.State, t.State
	switch t.State {
	case StateQueued:
		column, order = "position", "position, priority DESC, created_at, id"
	case StateBlocked, StateReview:
		first, second = StateBlocked, StateReview
	case StateRunning, StateIntegrating:
		first, second = StateRunning, StateIntegrating
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, "+column+" FROM tasks WHERE space_id=? AND state IN (?,?) AND id<>? ORDER BY "+order, t.SpaceID, first, second, t.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type sibling struct {
		id   string
		rank int
	}
	var others []sibling
	for rows.Next() {
		var item sibling
		if err := rows.Scan(&item.id, &item.rank); err != nil {
			return err
		}
		others = append(others, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if before != nil {
		position = len(others)
		if *before != "" {
			position = slices.IndexFunc(others, func(item sibling) bool { return item.id == *before })
			if position < 0 {
				return fmt.Errorf("%w: drop target changed", ErrConflict)
			}
		}
	}
	position = max(0, min(position, len(others)))
	ordered := slices.Insert(others, position, sibling{id: t.ID})
	for i, item := range ordered {
		rank := i
		// Rank zero keeps new arrivals first outside the queue.
		if t.State != StateQueued {
			rank++
		}
		if item.id != t.ID && item.rank == rank {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE tasks SET "+column+"=?, revision=revision+?, updated_at=? WHERE id=?", rank, item.id == t.ID, formatTime(now), item.id); err != nil {
			return err
		}
	}
	_, err = insertEvent(ctx, tx, Event{TS: now, Kind: "task.reordered", SpaceID: t.SpaceID, TaskID: t.ID, Payload: map[string]any{"position": position, "state": t.State}})
	return err
}

// RunTaskNow moves a backlog or queued task to the front of its space's queue
// without changing its priority or bypassing scheduling rules. It enqueues a
// backlog task and writes task.reordered (plus task.state for the transition).
func (s *Store) RunTaskNow(ctx context.Context, id string) (Task, error) {
	existing, err := s.GetTask(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if existing.State != StateBacklog && existing.State != StateQueued {
		return Task{}, fmt.Errorf("%w: %s: cannot run now", ErrConflict, existing.State)
	}
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, fmt.Errorf("tasks: begin run now: %w", err)
	}
	defer tx.Rollback()

	var minPos sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MIN(position) FROM tasks
		WHERE space_id = ? AND state = 'queued' AND id <> ?`, existing.SpaceID, id).Scan(&minPos); err != nil {
		return Task{}, fmt.Errorf("tasks: read queue front: %w", err)
	}
	newPos := 0
	if minPos.Valid {
		if minPos.Int64 > 0 {
			newPos = int(minPos.Int64) - 1
		} else {
			// Shift every other queued task back one slot to make room at 0.
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET position=position+1, updated_at=?
				WHERE space_id = ? AND state = 'queued' AND id <> ?`,
				formatTime(now), existing.SpaceID, id); err != nil {
				return Task{}, fmt.Errorf("tasks: shift queue: %w", err)
			}
		}
	}
	var res sql.Result
	if existing.State == StateBacklog {
		res, err = tx.ExecContext(ctx, `UPDATE tasks SET state='queued', position=?, revision=revision+1, updated_at=?
			WHERE id=? AND revision=?`,
			newPos, formatTime(now), id, existing.Revision)
		if err != nil {
			return Task{}, fmt.Errorf("tasks: run now: %w", err)
		}
		n, rerr := res.RowsAffected()
		if rerr != nil {
			return Task{}, fmt.Errorf("tasks: run now: %w", rerr)
		}
		if n == 0 {
			return Task{}, ErrConflict
		}
		payload, err := json.Marshal(map[string]string{"from": string(StateBacklog), "to": string(StateQueued)})
		if err != nil {
			return Task{}, fmt.Errorf("tasks: encode event: %w", err)
		}
		if _, err := insertEvent(ctx, tx, Event{TS: now, Kind: "task.state", SpaceID: existing.SpaceID, TaskID: id,
			Payload: json.RawMessage(payload)}); err != nil {
			return Task{}, err
		}
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE tasks SET position=?, revision=revision+1, updated_at=?
			WHERE id=? AND revision=?`,
			newPos, formatTime(now), id, existing.Revision)
		if err != nil {
			return Task{}, fmt.Errorf("tasks: run now: %w", err)
		}
		n, rerr := res.RowsAffected()
		if rerr != nil {
			return Task{}, fmt.Errorf("tasks: run now: %w", rerr)
		}
		if n == 0 {
			return Task{}, ErrConflict
		}
	}
	if _, err := insertEvent(ctx, tx, Event{TS: now, Kind: "task.reordered", SpaceID: existing.SpaceID, TaskID: id,
		Payload: map[string]any{"position": newPos, "run_now": true}}); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("tasks: commit run now: %w", err)
	}
	return s.GetTask(ctx, id)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertEvent(ctx context.Context, ex execer, e Event) (Event, error) {
	if e.TS.IsZero() {
		e.TS = nowUTC()
	}
	e.TS = e.TS.UTC().Truncate(time.Second)
	payload := []byte("{}")
	if e.Payload != nil {
		switch v := e.Payload.(type) {
		case json.RawMessage:
			if len(v) > 0 {
				payload = v
			}
		case []byte:
			if len(v) > 0 {
				payload = v
			}
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				return Event{}, fmt.Errorf("tasks: encode event payload: %w", err)
			}
			payload = raw
		}
	}
	res, err := ex.ExecContext(ctx, `INSERT INTO events(ts, kind, space_id, task_id, run_id, payload)
		VALUES(?,?,?,?,?,?)`,
		formatTime(e.TS), e.Kind, e.SpaceID, e.TaskID, e.RunID, string(payload))
	if err != nil {
		return Event{}, fmt.Errorf("tasks: insert event: %w", err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return Event{}, fmt.Errorf("tasks: event seq: %w", err)
	}
	e.Seq = seq
	e.Payload = json.RawMessage(payload)
	return e, nil
}

// AddEvent appends an event to the log.
func (s *Store) AddEvent(ctx context.Context, e Event) (Event, error) {
	return insertEvent(ctx, s.db, e)
}

// ListEvents returns events with seq > f.After in seq order, plus the last seq
// seen (or f.After when nothing matched).
func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]Event, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	where := []string{"seq > ?"}
	args := []any{f.After}
	if f.TaskID != "" {
		where = append(where, "task_id = ?")
		args = append(args, f.TaskID)
	}
	if f.SpaceID != "" {
		where = append(where, "space_id = ?")
		args = append(args, f.SpaceID)
	}
	q := `SELECT seq, ts, kind, space_id, task_id, run_id, payload FROM events
		WHERE ` + strings.Join(where, " AND ") + ` ORDER BY seq LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, f.After, fmt.Errorf("tasks: list events: %w", err)
	}
	defer rows.Close()
	out := []Event{}
	last := f.After
	for rows.Next() {
		var (
			e      Event
			ts, pl string
		)
		if err := rows.Scan(&e.Seq, &ts, &e.Kind, &e.SpaceID, &e.TaskID, &e.RunID, &pl); err != nil {
			return nil, f.After, err
		}
		parsed, err := parseTime(ts)
		if err != nil {
			return nil, f.After, fmt.Errorf("tasks: decode event ts: %w", err)
		}
		e.TS = parsed
		e.Payload = json.RawMessage(pl)
		out = append(out, e)
		last = e.Seq
	}
	if err := rows.Err(); err != nil {
		return nil, f.After, fmt.Errorf("tasks: list events: %w", err)
	}
	return out, last, nil
}

// CountEvents returns how many events the log holds.
func (s *Store) CountEvents(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
		return 0, fmt.Errorf("tasks: count events: %w", err)
	}
	return n, nil
}

// CountEventsBefore returns how many events are older than cutoff.
func (s *Store) CountEventsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE ts < ?`, formatTime(cutoff)).Scan(&n); err != nil {
		return 0, fmt.Errorf("tasks: count events: %w", err)
	}
	return n, nil
}

// PruneEvents deletes events older than cutoff and returns how many rows went.
func (s *Store) PruneEvents(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE ts < ?`, formatTime(cutoff))
	if err != nil {
		return 0, fmt.Errorf("tasks: prune events: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("tasks: prune events rows: %w", err)
	}
	return n, nil
}

// CreateRun inserts a run for a task, assigning seq when it is zero.
func (s *Store) CreateRun(ctx context.Context, r Run) (Run, error) {
	if r.TaskID == "" {
		return Run{}, ValidationError{Field: "task_id", Problem: "must not be empty"}
	}
	if _, err := s.GetTask(ctx, r.TaskID); err != nil {
		return Run{}, err
	}
	if r.ID == "" {
		id, err := newID("rn_")
		if err != nil {
			return Run{}, err
		}
		r.ID = id
	}
	if r.State == "" {
		r.State = RunQueued
	}
	if r.Seq == 0 {
		var maxSeq int
		if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM runs WHERE task_id = ?`, r.TaskID).Scan(&maxSeq); err != nil {
			return Run{}, fmt.Errorf("tasks: read run seq: %w", err)
		}
		r.Seq = maxSeq + 1
	}
	session, err := json.Marshal(r.Session)
	if err != nil {
		return Run{}, fmt.Errorf("tasks: encode session: %w", err)
	}
	workspace, err := json.Marshal(r.Workspace)
	if err != nil {
		return Run{}, fmt.Errorf("tasks: encode workspace: %w", err)
	}
	delivery, err := json.Marshal(r.Delivery)
	if err != nil {
		return Run{}, fmt.Errorf("tasks: encode delivery: %w", err)
	}
	usage, err := runUsageJSON(r.Usage)
	if err != nil {
		return Run{}, err
	}
	now := nowUTC()
	r.CreatedAt = now
	r.UpdatedAt = now
	if _, err := s.db.ExecContext(ctx, `INSERT INTO runs(
		id, task_id, seq, state, phase, session, workspace, delivery, usage, error, created_at, updated_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.TaskID, r.Seq, string(r.State), r.Phase, string(session), string(workspace),
		string(delivery), usage, r.Error, formatTime(r.CreatedAt), formatTime(r.UpdatedAt)); err != nil {
		return Run{}, fmt.Errorf("tasks: insert run: %w", err)
	}
	return r, nil
}

func runColumns() string {
	return `id, task_id, seq, state, phase, session, workspace, delivery, usage, error, created_at, updated_at`
}

// runUsageJSON encodes a run's usage snapshot for its JSON column. Missing
// usage is stored as an empty object so scans stay simple.
func runUsageJSON(u *TokenUsage) (string, error) {
	if u == nil || u.empty() {
		return "{}", nil
	}
	b, err := json.Marshal(u)
	if err != nil {
		return "", fmt.Errorf("tasks: encode usage: %w", err)
	}
	return string(b), nil
}

func scanRun(sc scanner) (Run, error) {
	var (
		r                            Run
		state                        string
		session, ws, delivery, usage string
		created, updated             string
	)
	if err := sc.Scan(&r.ID, &r.TaskID, &r.Seq, &state, &r.Phase, &session, &ws, &delivery, &usage,
		&r.Error, &created, &updated); err != nil {
		return Run{}, err
	}
	r.State = RunState(state)
	for _, item := range []struct {
		raw string
		dst any
	}{{session, &r.Session}, {ws, &r.Workspace}, {delivery, &r.Delivery}} {
		if item.raw != "" && item.raw != "{}" {
			if err := json.Unmarshal([]byte(item.raw), item.dst); err != nil {
				return Run{}, fmt.Errorf("tasks: decode run field: %w", err)
			}
		}
	}
	if strings.TrimSpace(usage) != "" && usage != "{}" && usage != "null" {
		var u TokenUsage
		if err := json.Unmarshal([]byte(usage), &u); err != nil {
			return Run{}, fmt.Errorf("tasks: decode run usage: %w", err)
		}
		if !u.empty() {
			r.Usage = &u
		}
	}
	var err error
	if r.CreatedAt, err = parseTime(created); err != nil {
		return Run{}, fmt.Errorf("tasks: decode created_at: %w", err)
	}
	if r.UpdatedAt, err = parseTime(updated); err != nil {
		return Run{}, fmt.Errorf("tasks: decode updated_at: %w", err)
	}
	return r, nil
}

// ListRuns returns the runs of a task in seq order.
func (s *Store) ListRuns(ctx context.Context, taskID string) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+runColumns()+` FROM runs
		WHERE task_id = ? ORDER BY seq, id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("tasks: list runs: %w", err)
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks: list runs: %w", err)
	}
	return out, nil
}

// TransitionRun updates a run's state and phase and records a run.state event.
func (s *Store) TransitionRun(ctx context.Context, id string, to RunState, phase string) (Run, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+runColumns()+` FROM runs WHERE id = ?`, id)
	existing, err := scanRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	}
	if err != nil {
		return Run{}, err
	}
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, fmt.Errorf("tasks: begin run transition: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET state=?, phase=?, updated_at=? WHERE id=?`,
		string(to), phase, formatTime(now), id); err != nil {
		return Run{}, fmt.Errorf("tasks: transition run: %w", err)
	}
	spaceID := ""
	var sp string
	if err := tx.QueryRowContext(ctx, `SELECT space_id FROM tasks WHERE id = ?`, existing.TaskID).Scan(&sp); err == nil {
		spaceID = sp
	}
	payload, err := json.Marshal(map[string]string{
		"from": string(existing.State), "to": string(to), "phase": phase,
	})
	if err != nil {
		return Run{}, fmt.Errorf("tasks: encode event: %w", err)
	}
	if _, err := insertEvent(ctx, tx, Event{
		TS: now, Kind: "run.state", SpaceID: spaceID, TaskID: existing.TaskID, RunID: id,
		Payload: json.RawMessage(payload),
	}); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, fmt.Errorf("tasks: commit run transition: %w", err)
	}
	row = s.db.QueryRowContext(ctx, `SELECT `+runColumns()+` FROM runs WHERE id = ?`, id)
	return scanRun(row)
}
