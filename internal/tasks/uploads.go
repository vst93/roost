package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// TaskUploadMaxBytes bounds one file uploaded for a task. It matches the
	// chat composer's attachment limit.
	TaskUploadMaxBytes = 20 << 20
	// taskUploadTTL is how long an unattached upload stays in staging before
	// the scheduler's periodic sweep removes it.
	taskUploadTTL = 24 * time.Hour
	// maxTaskAttachments bounds how many files one task may carry.
	maxTaskAttachments = 10
)

// taskUploadRow is the stored upload record behind TaskAttachment.
type taskUploadRow struct {
	TaskAttachment
	TaskID    string
	CreatedAt time.Time
}

func (s *Store) uploadRoot() string {
	return filepath.Join(s.dir, "uploads")
}

func safeTaskUploadName(raw string) string {
	name := filepath.Base(strings.TrimSpace(raw))
	if name == "" || name == "." || name == string(filepath.Separator) || name == ".." {
		name = "attachment"
	}
	ext := taskUploadPart(filepath.Ext(name))
	stem := taskUploadPart(strings.TrimSuffix(name, filepath.Ext(name)))
	if stem == "" {
		stem = "attachment"
	}
	if len(ext) > 16 {
		ext = ""
	}
	suffix := ""
	if ext != "" {
		suffix = "." + ext
	}
	if len(stem)+len(suffix) > 120 {
		stem = stem[:120-len(suffix)]
	}
	return stem + suffix
}

func taskUploadPart(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), ".-")
}

func taskAttachmentMIME(name string, data []byte) string {
	if mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); mt != "" {
		if i := strings.IndexByte(mt, ';'); i >= 0 {
			mt = mt[:i]
		}
		return mt
	}
	if len(data) > 0 {
		return http.DetectContentType(data)
	}
	return ""
}

func taskAttachmentKind(name, mimeType string) string {
	if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
		return "image"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".avif", ".heic":
		return "image"
	}
	return "file"
}

func taskAttachmentFromRow(r taskUploadRow) TaskAttachment {
	a := r.TaskAttachment
	a.Kind = taskAttachmentKind(r.Name, r.MIME)
	return a
}

// CreateTaskUpload stores one uploaded file for a task. With taskID empty the
// file is staged until a task references its id; with taskID set it is stored
// under that task immediately (which requires the task to exist and still be
// open for work).
func (s *Store) CreateTaskUpload(ctx context.Context, name string, data []byte, taskID string) (TaskAttachment, error) {
	name = safeTaskUploadName(name)
	if len(data) == 0 {
		return TaskAttachment{}, ValidationError{Field: "file", Problem: "must not be empty"}
	}
	if len(data) > TaskUploadMaxBytes {
		return TaskAttachment{}, ValidationError{Field: "file", Problem: fmt.Sprintf("must be at most %d MB", TaskUploadMaxBytes>>20)}
	}
	if taskID != "" {
		task, err := s.GetTask(ctx, taskID)
		if err != nil {
			return TaskAttachment{}, err
		}
		if isTerminal(task.State) {
			return TaskAttachment{}, fmt.Errorf("%w: task is finished", ErrConflict)
		}
	}
	id, err := newID("up_")
	if err != nil {
		return TaskAttachment{}, err
	}
	root := s.uploadRoot()
	dir := filepath.Join(root, "staging", id)
	if taskID != "" {
		dir = filepath.Join(root, "tasks", taskID, id)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return TaskAttachment{}, fmt.Errorf("tasks: create upload dir: %w", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return TaskAttachment{}, fmt.Errorf("tasks: store upload: %w", err)
	}
	mimeType := taskAttachmentMIME(name, data)
	kind := taskAttachmentKind(name, mimeType)
	now := nowUTC()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO task_uploads(
		id, task_id, name, mime, kind, size, path, created_at
	) VALUES(?,?,?,?,?,?,?,?)`,
		id, taskID, name, mimeType, kind, len(data), path, formatTime(now)); err != nil {
		_ = os.RemoveAll(dir)
		return TaskAttachment{}, fmt.Errorf("tasks: record upload: %w", err)
	}
	return TaskAttachment{ID: id, Kind: kind, Name: name, MIME: mimeType, Size: int64(len(data)), Path: path}, nil
}

func (s *Store) taskUploadRowByID(ctx context.Context, id string) (taskUploadRow, error) {
	var (
		r          taskUploadRow
		createdRaw string
	)
	err := s.db.QueryRowContext(ctx, `SELECT id, task_id, name, mime, kind, size, path, created_at
		FROM task_uploads WHERE id = ?`, id).Scan(
		&r.ID, &r.TaskID, &r.Name, &r.MIME, &r.Kind, &r.Size, &r.Path, &createdRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return taskUploadRow{}, ErrNotFound
	}
	if err != nil {
		return taskUploadRow{}, fmt.Errorf("tasks: read upload: %w", err)
	}
	if r.CreatedAt, err = parseTime(createdRaw); err != nil {
		return taskUploadRow{}, fmt.Errorf("tasks: decode upload time: %w", err)
	}
	r.TaskAttachment = taskAttachmentFromRow(r)
	return r, nil
}

// GetTaskUpload returns one upload's metadata and bytes. Attached and staged
// uploads are both readable; the caller authenticates the request.
func (s *Store) GetTaskUpload(ctx context.Context, id string) (TaskAttachment, []byte, error) {
	row, err := s.taskUploadRowByID(ctx, id)
	if err != nil {
		return TaskAttachment{}, nil, err
	}
	data, err := os.ReadFile(row.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return TaskAttachment{}, nil, ErrNotFound
		}
		return TaskAttachment{}, nil, fmt.Errorf("tasks: read upload: %w", err)
	}
	return row.TaskAttachment, data, nil
}

// DeleteTaskUpload removes an unattached staged upload. Attached uploads are
// removed by editing the task or by its completion/deletion cleanup.
func (s *Store) DeleteTaskUpload(ctx context.Context, id string) error {
	row, err := s.taskUploadRowByID(ctx, id)
	if err != nil {
		return err
	}
	if row.TaskID != "" {
		return fmt.Errorf("%w: upload belongs to task %s", ErrConflict, row.TaskID)
	}
	if err := os.RemoveAll(filepath.Dir(row.Path)); err != nil {
		return fmt.Errorf("tasks: remove upload: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM task_uploads WHERE id = ?`, id); err != nil {
		return fmt.Errorf("tasks: delete upload row: %w", err)
	}
	return nil
}

type taskUploadMove struct {
	id   string
	from string
	to   string
	dir  string
}

// prepareTaskAttachments validates the requested attachments against staged
// uploads and returns the normalized metadata plus the files to move under the
// task's directory.
func (s *Store) prepareTaskAttachments(ctx context.Context, taskID string, requested []TaskAttachment) ([]TaskAttachment, []taskUploadMove, error) {
	if len(requested) > maxTaskAttachments {
		return nil, nil, ValidationError{Field: "attachments", Problem: fmt.Sprintf("at most %d files", maxTaskAttachments)}
	}
	if len(requested) == 0 {
		return []TaskAttachment{}, nil, nil
	}
	seen := map[string]bool{}
	resolved := make([]TaskAttachment, 0, len(requested))
	moves := make([]taskUploadMove, 0, len(requested))
	root := s.uploadRoot()
	for _, want := range requested {
		id := strings.TrimSpace(want.ID)
		if id == "" {
			return nil, nil, ValidationError{Field: "attachments", Problem: "each attachment needs an upload id"}
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		row, err := s.taskUploadRowByID(ctx, id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, nil, ValidationError{Field: "attachments", Problem: fmt.Sprintf("unknown upload %q", id)}
			}
			return nil, nil, err
		}
		if row.TaskID != "" && row.TaskID != taskID {
			return nil, nil, ValidationError{Field: "attachments", Problem: fmt.Sprintf("upload %q belongs to another task", id)}
		}
		att := row.TaskAttachment
		if row.TaskID == "" {
			dir := filepath.Join(root, "tasks", taskID, id)
			to := filepath.Join(dir, row.Name)
			moves = append(moves, taskUploadMove{id: id, from: row.Path, to: to, dir: dir})
			att.Path = to
		}
		resolved = append(resolved, att)
	}
	return resolved, moves, nil
}

func moveTaskUploads(moves []taskUploadMove) (cleanup func(), rollback func(), err error) {
	done := make([]taskUploadMove, 0, len(moves))
	rollback = func() {
		for i := len(done) - 1; i >= 0; i-- {
			m := done[i]
			_ = os.MkdirAll(filepath.Dir(m.from), 0o700)
			_ = os.Rename(m.to, m.from)
			_ = os.Remove(m.dir)
		}
	}
	for _, m := range moves {
		if err := os.MkdirAll(m.dir, 0o700); err != nil {
			rollback()
			return nil, nil, fmt.Errorf("tasks: prepare attachment dir: %w", err)
		}
		if err := os.Rename(m.from, m.to); err != nil {
			rollback()
			return nil, nil, fmt.Errorf("tasks: attach upload: %w", err)
		}
		done = append(done, m)
	}
	cleanup = func() {
		for _, m := range done {
			_ = os.Remove(filepath.Dir(m.from))
		}
	}
	return cleanup, rollback, nil
}

func updateTaskUploadRowsTx(ctx context.Context, tx *sql.Tx, taskID string, moves []taskUploadMove) error {
	for _, m := range moves {
		if _, err := tx.ExecContext(ctx, `UPDATE task_uploads SET task_id=?, path=?
			WHERE id=? AND (task_id='' OR task_id=?)`, taskID, m.to, m.id, taskID); err != nil {
			return fmt.Errorf("tasks: associate upload: %w", err)
		}
	}
	return nil
}

func deleteRemovedUploadsTx(ctx context.Context, tx *sql.Tx, taskID string, removed []taskUploadRow) error {
	for _, row := range removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_uploads WHERE id=? AND task_id=?`, row.ID, taskID); err != nil {
			return fmt.Errorf("tasks: delete removed upload: %w", err)
		}
	}
	return nil
}

func removeUploadFiles(rows []taskUploadRow) error {
	var firstErr error
	for _, row := range rows {
		if row.Path == "" {
			continue
		}
		if err := os.RemoveAll(filepath.Dir(row.Path)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// cleanupTaskUploads removes every uploaded file owned by taskID and clears
// the task's attachment list. It is called when the task reaches a terminal
// state and when it is deleted.
func (s *Store) cleanupTaskUploads(ctx context.Context, taskID string) error {
	rows, err := s.listTaskUploadRows(ctx, taskID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Path != "" {
			if err := os.RemoveAll(filepath.Dir(row.Path)); err != nil {
				return fmt.Errorf("tasks: remove task attachment: %w", err)
			}
		}
	}
	if dir := filepath.Join(s.uploadRoot(), "tasks", taskID); dir != "" {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("tasks: remove task uploads: %w", err)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tasks: begin upload cleanup: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_uploads WHERE task_id = ?`, taskID); err != nil {
		return fmt.Errorf("tasks: delete task upload rows: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET attachments='[]' WHERE id=? AND attachments <> '[]'`, taskID); err != nil {
		return fmt.Errorf("tasks: clear task attachments: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tasks: commit upload cleanup: %w", err)
	}
	return nil
}

func (s *Store) listTaskUploadRows(ctx context.Context, taskID string) ([]taskUploadRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, name, mime, kind, size, path, created_at
		FROM task_uploads WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("tasks: list task uploads: %w", err)
	}
	defer rows.Close()
	var out []taskUploadRow
	for rows.Next() {
		var (
			r          taskUploadRow
			createdRaw string
		)
		if err := rows.Scan(&r.ID, &r.TaskID, &r.Name, &r.MIME, &r.Kind, &r.Size, &r.Path, &createdRaw); err != nil {
			return nil, fmt.Errorf("tasks: scan task upload: %w", err)
		}
		r.CreatedAt, _ = parseTime(createdRaw)
		r.TaskAttachment = taskAttachmentFromRow(r)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks: list task uploads: %w", err)
	}
	return out, nil
}

// PruneTaskUploads removes stale staged uploads, upload rows whose task is
// gone, and leftover files of finished tasks. It is safe to call repeatedly.
func (s *Store) PruneTaskUploads(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-taskUploadTTL)
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.task_id, u.name, u.mime, u.kind, u.size, u.path, u.created_at
		FROM task_uploads u LEFT JOIN tasks t ON t.id = u.task_id
		WHERE (u.task_id = '' AND u.created_at < ?)
		   OR (u.task_id <> '' AND t.id IS NULL)`, formatTime(cutoff))
	if err == nil {
		var stale []taskUploadRow
		for rows.Next() {
			var (
				r          taskUploadRow
				createdRaw string
			)
			if scanErr := rows.Scan(&r.ID, &r.TaskID, &r.Name, &r.MIME, &r.Kind, &r.Size, &r.Path, &createdRaw); scanErr == nil {
				r.CreatedAt, _ = parseTime(createdRaw)
				r.TaskAttachment = taskAttachmentFromRow(r)
				stale = append(stale, r)
			}
		}
		rows.Close()
		for _, r := range stale {
			if r.Path != "" {
				_ = os.RemoveAll(filepath.Dir(r.Path))
			}
			_, _ = s.db.ExecContext(ctx, `DELETE FROM task_uploads WHERE id = ?`, r.ID)
		}
	}
	// Finished tasks keep no uploads. Transition cleanup already handles the
	// normal path; this catches rows left by an older binary or a crash.
	trows, err := s.db.QueryContext(ctx, `SELECT id FROM tasks
		WHERE state IN ('done', 'canceled')
		  AND (attachments <> '[]' OR EXISTS (SELECT 1 FROM task_uploads u WHERE u.task_id = tasks.id))`)
	if err == nil {
		var ids []string
		for trows.Next() {
			var id string
			if trows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		trows.Close()
		for _, id := range ids {
			_ = s.cleanupTaskUploads(ctx, id)
		}
	}
	s.removeOrphanUploadDirs(cutoff)
	return nil
}

// removeOrphanUploadDirs sweeps upload directories no row points at. Only
// directories old enough to be abandoned are removed.
func (s *Store) removeOrphanUploadDirs(cutoff time.Time) {
	root := s.uploadRoot()
	known := map[string]bool{}
	rows, err := s.db.QueryContext(context.Background(), `SELECT path FROM task_uploads`)
	if err == nil {
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				known[filepath.Dir(p)] = true
			}
		}
		rows.Close()
	}
	for _, area := range []string{"staging", "tasks"} {
		base := filepath.Join(root, area)
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			first := filepath.Join(base, entry.Name())
			if area == "staging" {
				if known[first] {
					continue
				}
				if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
					_ = os.RemoveAll(first)
				}
				continue
			}
			// tasks/<taskID>/<uploadID>
			subs, err := os.ReadDir(first)
			if err != nil {
				continue
			}
			for _, sub := range subs {
				dir := filepath.Join(first, sub.Name())
				if known[dir] {
					continue
				}
				if info, err := sub.Info(); err == nil && info.ModTime().Before(cutoff) {
					_ = os.RemoveAll(dir)
				}
			}
			if remaining, _ := os.ReadDir(first); len(remaining) == 0 {
				if info, err := os.Stat(first); err == nil && info.ModTime().Before(cutoff) {
					_ = os.Remove(first)
				}
			}
		}
	}
}

// ReconcileTaskUploads runs the upload sweep with the current clock.
func (s *Store) ReconcileTaskUploads(ctx context.Context) {
	_ = s.PruneTaskUploads(ctx, time.Now())
}
