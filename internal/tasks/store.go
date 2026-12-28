package tasks

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store is the SQLite-backed tasks database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS task_spaces(
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	executor TEXT NOT NULL DEFAULT 'herdr-tui',
	target TEXT NOT NULL DEFAULT '',
	base_dir TEXT NOT NULL,
	agent TEXT NOT NULL DEFAULT '',
	target_branch TEXT NOT NULL,
	concurrency INTEGER NOT NULL DEFAULT 2,
	remote TEXT NOT NULL DEFAULT '',
	auto_push INTEGER NOT NULL DEFAULT 0,
	manual_accept INTEGER NOT NULL DEFAULT 0,
	hooks TEXT NOT NULL DEFAULT '{}',
	revision INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tasks(
	id TEXT PRIMARY KEY,
	space_id TEXT NOT NULL,
	title TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	acceptance TEXT NOT NULL DEFAULT '',
	priority INTEGER NOT NULL DEFAULT 0,
	state TEXT NOT NULL DEFAULT 'backlog',
	deps TEXT NOT NULL DEFAULT '[]',
	revision INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS runs(
	id TEXT PRIMARY KEY,
	task_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	state TEXT NOT NULL DEFAULT 'queued',
	phase TEXT NOT NULL DEFAULT '',
	session TEXT NOT NULL DEFAULT '{}',
	workspace TEXT NOT NULL DEFAULT '{}',
	delivery TEXT NOT NULL DEFAULT '{}',
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS events(
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	ts TEXT NOT NULL,
	kind TEXT NOT NULL,
	space_id TEXT NOT NULL DEFAULT '',
	task_id TEXT NOT NULL DEFAULT '',
	run_id TEXT NOT NULL DEFAULT '',
	payload TEXT NOT NULL DEFAULT '{}'
);
`

// Open opens or creates the SQLite store at path and migrates it to the
// current schema version.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("tasks: create data dir: %w", err)
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("tasks: open db: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("tasks: read user_version: %w", err)
	}
	if version >= 3 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("tasks: begin migration: %w", err)
	}
	if version < 1 {
		if _, err := tx.Exec(schema); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate schema: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 1`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 2 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN model TEXT NOT NULL DEFAULT ''`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v2 model: %w", err)
		}
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN agent_args TEXT NOT NULL DEFAULT ''`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v2 agent_args: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 2`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 3 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN delivery TEXT NOT NULL DEFAULT ''`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v3 space delivery: %w", err)
		}
		if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN delivery TEXT NOT NULL DEFAULT ''`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v3 task delivery: %w", err)
		}
		if _, err := tx.Exec(`UPDATE task_spaces SET delivery='manual' WHERE manual_accept=1`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v3 manual_accept: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 3`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	return tx.Commit()
}

// Close closes the underlying database.
func (s *Store) Close() error {
	return s.db.Close()
}

// GetMeta returns the value stored under key, or ok=false when it is absent.
func (s *Store) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("tasks: read meta %q: %w", key, err)
	}
	return value, true, nil
}

// SetMeta stores value under key, replacing any previous value.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)`, key, value); err != nil {
		return fmt.Errorf("tasks: write meta %q: %w", key, err)
	}
	return nil
}

// ServerID returns this store's stable server identifier, generating and
// persisting one on first use.
func (s *Store) ServerID(ctx context.Context) (string, error) {
	id, ok, err := s.GetMeta(ctx, "server_id")
	if err != nil {
		return "", err
	}
	if ok && id != "" {
		return id, nil
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("tasks: generate server_id: %w", err)
	}
	id = hex.EncodeToString(buf)
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO meta(key, value) VALUES('server_id', ?)`, id); err != nil {
		return "", fmt.Errorf("tasks: store server_id: %w", err)
	}
	id, _, err = s.GetMeta(ctx, "server_id")
	if err != nil {
		return "", err
	}
	return id, nil
}

func normalizeSpace(sp *Space) error {
	sp.Name = strings.TrimSpace(sp.Name)
	if n := len([]rune(sp.Name)); n < 1 || n > 120 {
		return ValidationError{Field: "name", Problem: "must be 1..120 characters"}
	}
	if sp.BaseDir == "" || !filepath.IsAbs(sp.BaseDir) {
		return ValidationError{Field: "base_dir", Problem: "must be an absolute path"}
	}
	info, err := os.Stat(sp.BaseDir)
	if err != nil || !info.IsDir() {
		return ValidationError{Field: "base_dir", Problem: "must be an existing directory"}
	}
	if sp.TargetBranch == "" {
		return ValidationError{Field: "target_branch", Problem: "must not be empty"}
	}
	if strings.ContainsAny(sp.TargetBranch, " \t\r\n") {
		return ValidationError{Field: "target_branch", Problem: "must not contain whitespace"}
	}
	if strings.HasPrefix(sp.TargetBranch, "-") {
		return ValidationError{Field: "target_branch", Problem: "must not start with -"}
	}
	if sp.Executor == "" {
		sp.Executor = "herdr-tui"
	}
	if sp.Executor != "herdr-tui" {
		return ValidationError{Field: "executor", Problem: "must be herdr-tui"}
	}
	if strings.TrimSpace(sp.Agent) == "" {
		return ValidationError{Field: "agent", Problem: "must not be empty"}
	}
	sp.Model = strings.TrimSpace(sp.Model)
	if len([]rune(sp.Model)) > 120 {
		return ValidationError{Field: "model", Problem: "must be a model id without spaces"}
	}
	if strings.ContainsAny(sp.Model, " \t\r\n") || strings.HasPrefix(sp.Model, "-") || strings.IndexFunc(sp.Model, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return ValidationError{Field: "model", Problem: "must be a model id without spaces"}
	}
	sp.AgentArgs = strings.TrimSpace(sp.AgentArgs)
	if len([]rune(sp.AgentArgs)) > 500 {
		return ValidationError{Field: "agent_args", Problem: "must be at most 500 characters"}
	}
	if strings.ContainsAny(sp.AgentArgs, "\r\n\x00") {
		return ValidationError{Field: "agent_args", Problem: "must not contain newlines or NUL"}
	}
	if sp.Concurrency == 0 {
		sp.Concurrency = 2
	}
	if sp.Concurrency < 1 || sp.Concurrency > 32 {
		return ValidationError{Field: "concurrency", Problem: "must be 1..32"}
	}
	if sp.Delivery == "" {
		if sp.ManualAccept {
			sp.Delivery = "manual"
		} else {
			sp.Delivery = "auto"
		}
	}
	if !validDelivery(sp.Delivery) {
		return ValidationError{Field: "delivery", Problem: "must be auto, manual or none"}
	}
	sp.ManualAccept = sp.Delivery == "manual"
	return nil
}

func nowUTC() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func parseTime(s string) (time.Time, error) {
	return time.Parse(time.RFC3339, s)
}

// CreateSpace normalizes, validates and inserts a task space.
func (s *Store) CreateSpace(ctx context.Context, sp Space) (Space, error) {
	if err := normalizeSpace(&sp); err != nil {
		return Space{}, err
	}
	if sp.ID == "" {
		buf := make([]byte, 6)
		if _, err := rand.Read(buf); err != nil {
			return Space{}, fmt.Errorf("tasks: generate space id: %w", err)
		}
		sp.ID = "sp_" + hex.EncodeToString(buf)
	}
	hooks, err := json.Marshal(sp.Hooks)
	if err != nil {
		return Space{}, fmt.Errorf("tasks: encode hooks: %w", err)
	}
	now := nowUTC()
	sp.Revision = 1
	sp.CreatedAt = now
	sp.UpdatedAt = now
	_, err = s.db.ExecContext(ctx, `INSERT INTO task_spaces(
		id, name, executor, target, base_dir, agent, model, agent_args, target_branch, concurrency,
		remote, auto_push, manual_accept, delivery, hooks, revision, created_at, updated_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sp.ID, sp.Name, sp.Executor, sp.Target, sp.BaseDir, sp.Agent, sp.Model, sp.AgentArgs, sp.TargetBranch, sp.Concurrency,
		sp.Remote, boolInt(sp.AutoPush), boolInt(sp.ManualAccept), sp.Delivery, string(hooks), sp.Revision,
		formatTime(sp.CreatedAt), formatTime(sp.UpdatedAt))
	if err != nil {
		return Space{}, fmt.Errorf("tasks: insert space: %w", err)
	}
	return sp, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ListSpaces returns all task spaces in creation order.
func (s *Store) ListSpaces(ctx context.Context) ([]Space, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT
		id, name, executor, target, base_dir, agent, model, agent_args, target_branch, concurrency,
		remote, auto_push, manual_accept, delivery, hooks, revision, created_at, updated_at
		FROM task_spaces ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("tasks: list spaces: %w", err)
	}
	defer rows.Close()
	out := []Space{}
	for rows.Next() {
		sp, err := scanSpace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks: list spaces: %w", err)
	}
	return out, nil
}

// GetSpace returns one task space by id.
func (s *Store) GetSpace(ctx context.Context, id string) (Space, error) {
	row := s.db.QueryRowContext(ctx, `SELECT
		id, name, executor, target, base_dir, agent, model, agent_args, target_branch, concurrency,
		remote, auto_push, manual_accept, delivery, hooks, revision, created_at, updated_at
		FROM task_spaces WHERE id = ?`, id)
	sp, err := scanSpace(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Space{}, ErrNotFound
	}
	return sp, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanSpace(sc scanner) (Space, error) {
	var (
		sp                     Space
		autoPush, manualAccept int
		hooks                  string
		createdAt, updatedAt   string
	)
	if err := sc.Scan(
		&sp.ID, &sp.Name, &sp.Executor, &sp.Target, &sp.BaseDir, &sp.Agent, &sp.Model, &sp.AgentArgs, &sp.TargetBranch,
		&sp.Concurrency, &sp.Remote, &autoPush, &manualAccept, &sp.Delivery, &hooks, &sp.Revision,
		&createdAt, &updatedAt,
	); err != nil {
		return Space{}, err
	}
	sp.AutoPush = autoPush != 0
	sp.ManualAccept = manualAccept != 0
	if hooks != "" {
		if err := json.Unmarshal([]byte(hooks), &sp.Hooks); err != nil {
			return Space{}, fmt.Errorf("tasks: decode hooks: %w", err)
		}
	}
	var err error
	if sp.CreatedAt, err = parseTime(createdAt); err != nil {
		return Space{}, fmt.Errorf("tasks: decode created_at: %w", err)
	}
	if sp.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return Space{}, fmt.Errorf("tasks: decode updated_at: %w", err)
	}
	return sp, nil
}

// UpdateSpace applies sp to the stored space if its revision still matches.
func (s *Store) UpdateSpace(ctx context.Context, sp Space) (Space, error) {
	if err := normalizeSpace(&sp); err != nil {
		return Space{}, err
	}
	if sp.ID == "" {
		return Space{}, ErrNotFound
	}
	hooks, err := json.Marshal(sp.Hooks)
	if err != nil {
		return Space{}, fmt.Errorf("tasks: encode hooks: %w", err)
	}
	now := nowUTC()
	res, err := s.db.ExecContext(ctx, `UPDATE task_spaces SET
		name=?, executor=?, target=?, base_dir=?, agent=?, model=?, agent_args=?, target_branch=?, concurrency=?,
		remote=?, auto_push=?, manual_accept=?, delivery=?, hooks=?, revision=revision+1, updated_at=?
		WHERE id=? AND revision=?`,
		sp.Name, sp.Executor, sp.Target, sp.BaseDir, sp.Agent, sp.Model, sp.AgentArgs, sp.TargetBranch, sp.Concurrency,
		sp.Remote, boolInt(sp.AutoPush), boolInt(sp.ManualAccept), sp.Delivery, string(hooks), formatTime(now),
		sp.ID, sp.Revision)
	if err != nil {
		return Space{}, fmt.Errorf("tasks: update space: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Space{}, fmt.Errorf("tasks: update space: %w", err)
	}
	if n == 0 {
		if _, err := s.GetSpace(ctx, sp.ID); err != nil {
			return Space{}, err
		}
		return Space{}, ErrConflict
	}
	return s.GetSpace(ctx, sp.ID)
}

// DeleteSpace removes a space unless it still has unfinished tasks.
func (s *Store) DeleteSpace(ctx context.Context, id string) error {
	if _, err := s.GetSpace(ctx, id); err != nil {
		return err
	}
	var unfinished int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks
		WHERE space_id = ? AND state NOT IN ('done', 'canceled')`, id).Scan(&unfinished); err != nil {
		return fmt.Errorf("tasks: count unfinished tasks: %w", err)
	}
	if unfinished > 0 {
		return fmt.Errorf("%w: space has unfinished tasks", ErrConflict)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM task_spaces WHERE id = ?`, id); err != nil {
		return fmt.Errorf("tasks: delete space: %w", err)
	}
	return nil
}
