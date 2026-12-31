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
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Store is the SQLite-backed tasks database.
type Store struct {
	db  *sql.DB
	dir string

	configMu       sync.RWMutex
	onConfigChange func()
}

// setConfigChange registers a callback invoked after scheduler-relevant
// configuration changes (spaces, agents, host settings).
func (s *Store) setConfigChange(fn func()) {
	s.configMu.Lock()
	s.onConfigChange = fn
	s.configMu.Unlock()
}

func (s *Store) configChanged() {
	s.configMu.RLock()
	fn := s.onConfigChange
	s.configMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// defaultMaxAutoRetries is the number of automatic retries a space gets when
// max_auto_retries is not configured.
const defaultMaxAutoRetries = 2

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
CREATE TABLE IF NOT EXISTS task_uploads(
	id TEXT PRIMARY KEY,
	task_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	mime TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT 'file',
	size INTEGER NOT NULL DEFAULT 0,
	path TEXT NOT NULL,
	created_at TEXT NOT NULL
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
CREATE TABLE IF NOT EXISTS task_agents(
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	kind TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	args TEXT NOT NULL DEFAULT '',
	instructions TEXT NOT NULL DEFAULT '',
	revision INTEGER NOT NULL DEFAULT 1,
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
	s := &Store{db: db, dir: filepath.Dir(path)}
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
	if version >= 15 {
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
	if version < 4 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS task_agents(
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	kind TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	args TEXT NOT NULL DEFAULT '',
	instructions TEXT NOT NULL DEFAULT '',
	revision INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
)`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v4 task_agents: %w", err)
		}
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN agent_id TEXT NOT NULL DEFAULT ''`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v4 space agent_id: %w", err)
		}
		if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN agent_id TEXT NOT NULL DEFAULT ''`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v4 task agent_id: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 4`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 5 {
		for _, stmt := range []string{
			`ALTER TABLE task_spaces ADD COLUMN isolation TEXT NOT NULL DEFAULT 'direct'`,
			`ALTER TABLE task_spaces ADD COLUMN auto_schedule INTEGER NOT NULL DEFAULT 1`,
			`ALTER TABLE task_spaces ADD COLUMN auto_commit INTEGER NOT NULL DEFAULT 1`,
			`ALTER TABLE task_spaces ADD COLUMN auto_merge INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE task_spaces ADD COLUMN human_review INTEGER NOT NULL DEFAULT 1`,
			`ALTER TABLE task_spaces ADD COLUMN auto_retry INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE tasks ADD COLUMN number INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE tasks ADD COLUMN position INTEGER NOT NULL DEFAULT 0`,
			`UPDATE task_spaces SET isolation='worktree', auto_schedule=1, auto_commit=1, auto_retry=1`,
			`UPDATE task_spaces SET human_review=0, auto_merge=1 WHERE delivery='auto' OR (delivery='' AND manual_accept=0)`,
			`UPDATE task_spaces SET human_review=0, auto_merge=0 WHERE delivery='none'`,
			`UPDATE task_spaces SET human_review=1, auto_merge=0 WHERE delivery='manual' OR manual_accept=1`,
			`UPDATE tasks SET number = (
				SELECT COUNT(*) FROM tasks AS t2
				WHERE t2.space_id = tasks.space_id
				  AND (t2.created_at < tasks.created_at OR (t2.created_at = tasks.created_at AND t2.id <= tasks.id))
			)`,
			`UPDATE tasks SET position = number`,
		} {
			if _, err := tx.Exec(stmt); err != nil {
				tx.Rollback()
				return fmt.Errorf("tasks: migrate v5: %w", err)
			}
		}
		if _, err := tx.Exec(`PRAGMA user_version = 5`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 6 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN timeout_seconds INTEGER NOT NULL DEFAULT 0`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v6 timeout_seconds: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 6`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 7 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS inbox_read(id TEXT PRIMARY KEY, read_at TEXT NOT NULL)`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v7 inbox_read: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 7`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 8 {
		// A store reopened from a hand-made older version may already carry the
		// column; adding it twice is the only error worth ignoring here.
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v8 space archived: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 8`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 9 {
		if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN stage_rank INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v9 stage rank: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 9`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 10 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN instructions TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v10 space instructions: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 10`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 11 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN max_auto_retries INTEGER NOT NULL DEFAULT 2`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v11 space max_auto_retries: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 11`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 12 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN auto_push_target INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v12 space auto_push_target: %w", err)
		}
		// Older rows used auto_push for the target-branch push after merge.
		// Preserve that behavior as the explicit target switch and start the
		// new feature-branch switch off.
		if _, err := tx.Exec(`UPDATE task_spaces SET auto_push_target = auto_push, auto_push = 0 WHERE auto_push = 1`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v12 auto push split: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 12`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 13 {
		if _, err := tx.Exec(`ALTER TABLE task_spaces ADD COLUMN reply_language TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v13 space reply_language: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 13`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 14 {
		if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN attachments TEXT NOT NULL DEFAULT '[]'`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v14 task attachments: %w", err)
		}
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS task_uploads(
	id TEXT PRIMARY KEY,
	task_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	mime TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT 'file',
	size INTEGER NOT NULL DEFAULT 0,
	path TEXT NOT NULL,
	created_at TEXT NOT NULL
)`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v14 task_uploads: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 14`); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: set user_version: %w", err)
		}
	}
	if version < 15 {
		if _, err := tx.Exec(`ALTER TABLE runs ADD COLUMN usage TEXT NOT NULL DEFAULT '{}'`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			tx.Rollback()
			return fmt.Errorf("tasks: migrate v15 run usage: %w", err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = 15`); err != nil {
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

// HostSettings are the roostd-wide scheduler settings kept in meta.
type HostSettings struct {
	Paused bool `json:"paused"`
}

// HostStatus is GET/PATCH /v1/task-host's host object.
type HostStatus struct {
	ID     string `json:"id"`
	Paused bool   `json:"paused"`
	Active int    `json:"active"`
	Queued int    `json:"queued"`
	Review int    `json:"review"`
}

// GetHostSettings reads the host settings from meta, returning the defaults
// {Paused: false} when unset.
func (s *Store) GetHostSettings(ctx context.Context) (HostSettings, error) {
	var hs HostSettings
	p, ok, err := s.GetMeta(ctx, "host.paused")
	if err != nil {
		return HostSettings{}, err
	}
	if ok {
		hs.Paused = p == "1" || p == "true"
	}
	return hs, nil
}

// SetHostSettings persists the host settings.
func (s *Store) SetHostSettings(ctx context.Context, hs HostSettings) error {
	paused := "0"
	if hs.Paused {
		paused = "1"
	}
	if err := s.SetMeta(ctx, "host.paused", paused); err != nil {
		return err
	}
	s.configChanged()
	return nil
}

// HostStatus returns the host id, settings and current run/task counts.
func (s *Store) HostStatus(ctx context.Context) (HostStatus, error) {
	hs, err := s.GetHostSettings(ctx)
	if err != nil {
		return HostStatus{}, err
	}
	id, err := s.ServerID(ctx)
	if err != nil {
		return HostStatus{}, err
	}
	out := HostStatus{ID: id, Paused: hs.Paused}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE state IN ('starting', 'running')`).Scan(&out.Active); err != nil {
		return HostStatus{}, fmt.Errorf("tasks: count active runs: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE state = 'queued'`).Scan(&out.Queued); err != nil {
		return HostStatus{}, fmt.Errorf("tasks: count queued tasks: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE state = 'review'`).Scan(&out.Review); err != nil {
		return HostStatus{}, fmt.Errorf("tasks: count review tasks: %w", err)
	}
	return out, nil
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

func validateModelField(model string) (string, error) {
	model = strings.TrimSpace(model)
	if len([]rune(model)) > 120 {
		return "", ValidationError{Field: "model", Problem: "must be a model id without spaces"}
	}
	if strings.ContainsAny(model, " \t\r\n") || strings.HasPrefix(model, "-") || strings.IndexFunc(model, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "", ValidationError{Field: "model", Problem: "must be a model id without spaces"}
	}
	return model, nil
}

func validateArgsField(args string) (string, error) {
	args = strings.TrimSpace(args)
	if len([]rune(args)) > 500 {
		return "", ValidationError{Field: "args", Problem: "must be at most 500 characters"}
	}
	if strings.ContainsAny(args, "\r\n\x00") {
		return "", ValidationError{Field: "args", Problem: "must not contain newlines or NUL"}
	}
	return args, nil
}

func validAgentKind(kind string) bool {
	switch kind {
	case "pi", "codex", "claude", "dsh", "acp", "hermes", "gemini", "cursor",
		"opencode", "copilot", "omp", "mastracode", "droid", "amp", "grok",
		"qwen", "kimi", "cline", "devin", "agy", "kiro", "kilo", "letta",
		"qodercli", "maki", "muse", "antigravity-cli":
		return true
	}
	return false
}

func normalizeAgent(a *Agent) error {
	a.Name = strings.TrimSpace(a.Name)
	if n := len([]rune(a.Name)); n < 1 || n > 80 {
		return ValidationError{Field: "name", Problem: "must be 1..80 characters"}
	}
	a.Kind = strings.ToLower(strings.TrimSpace(a.Kind))
	if !validAgentKind(a.Kind) {
		return ValidationError{Field: "kind", Problem: "must be a supported bot kind (pi, codex, claude, dsh, acp, hermes, ...)"}
	}
	model, err := validateModelField(a.Model)
	if err != nil {
		return err
	}
	a.Model = model
	args, err := validateArgsField(a.Args)
	if err != nil {
		return err
	}
	a.Args = args
	if len([]rune(a.Instructions)) > 4000 {
		return ValidationError{Field: "instructions", Problem: "must be at most 4000 characters"}
	}
	return nil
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
	model, err := validateModelField(sp.Model)
	if err != nil {
		return err
	}
	sp.Model = model
	args, verr := validateArgsField(sp.AgentArgs)
	if verr != nil {
		var ve ValidationError
		if errors.As(verr, &ve) {
			ve.Field = "agent_args"
			return ve
		}
		return verr
	}
	sp.AgentArgs = args
	sp.Instructions = strings.TrimSpace(sp.Instructions)
	if len([]rune(sp.Instructions)) > 4000 {
		return ValidationError{Field: "instructions", Problem: "must be at most 4000 characters"}
	}
	sp.ReplyLanguage = strings.TrimSpace(sp.ReplyLanguage)
	if len([]rune(sp.ReplyLanguage)) > 100 {
		return ValidationError{Field: "reply_language", Problem: "must be at most 100 characters"}
	}
	if sp.Concurrency == 0 {
		sp.Concurrency = 2
	}
	if sp.Concurrency < 1 || sp.Concurrency > 32 {
		return ValidationError{Field: "concurrency", Problem: "must be 1..32"}
	}
	if sp.Delivery != "" && !validDelivery(sp.Delivery) {
		return ValidationError{Field: "delivery", Problem: "must be auto, manual or none"}
	}
	autoMergeExplicit := sp.fieldSet("auto_merge")
	humanExplicit := sp.fieldSet("human_review")
	switch {
	case sp.Delivery == "none":
		// Research/question spaces keep no-delivery regardless of the switches.
		sp.AutoMerge = false
		sp.HumanReview = false
		sp.ManualAccept = false
	case autoMergeExplicit || humanExplicit:
		// New clients send the independent auto-accept (human_review off) and
		// auto-merge switches; keep delivery in step for legacy readers. An
		// auto_merge-only client keeps the older default: auto merge skips
		// review, otherwise it waits for review.
		if !humanExplicit {
			sp.HumanReview = !sp.AutoMerge
		}
		sp.ManualAccept = sp.HumanReview
		if sp.HumanReview {
			sp.Delivery = "manual"
		} else {
			sp.Delivery = "auto"
		}
	case sp.Delivery != "":
		// Legacy delivery-only clients: keep the older switches in step.
		sp.ManualAccept = sp.Delivery == "manual"
		sp.HumanReview = sp.Delivery == "manual"
		sp.AutoMerge = sp.Delivery == "auto"
	}
	if sp.Isolation == "" {
		sp.Isolation = "direct"
	}
	if sp.Isolation != "direct" && sp.Isolation != "worktree" {
		return ValidationError{Field: "isolation", Problem: "must be direct or worktree"}
	}
	if sp.TimeoutSeconds < 0 || sp.TimeoutSeconds > 86400*7 {
		return ValidationError{Field: "timeout_seconds", Problem: "must be 0..604800"}
	}
	if sp.MaxAutoRetries == 0 {
		sp.MaxAutoRetries = defaultMaxAutoRetries
	}
	if sp.MaxAutoRetries < 1 || sp.MaxAutoRetries > 10 {
		return ValidationError{Field: "max_auto_retries", Problem: "must be 1..10"}
	}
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

// applySpaceDefaults fills the conservative settings for a brand-new space
// (isolation is empty). Callers that pass an explicit isolation always supply
// every field themselves.
func applySpaceDefaults(sp *Space) {
	if sp.Isolation != "" {
		return
	}
	sp.Isolation = "direct"
	if !sp.fieldSet("auto_schedule") {
		sp.AutoSchedule = true
	}
	if !sp.fieldSet("auto_commit") {
		sp.AutoCommit = true
	}
	if !sp.fieldSet("auto_merge") {
		sp.AutoMerge = false
	}
	if !sp.fieldSet("human_review") && !sp.fieldSet("auto_merge") {
		sp.HumanReview = true
	}
	if !sp.fieldSet("auto_retry") {
		sp.AutoRetry = false
	}
	if sp.MaxAutoRetries == 0 {
		sp.MaxAutoRetries = defaultMaxAutoRetries
	}
}

// CreateSpace normalizes, validates and inserts a task space.
func (s *Store) CreateSpace(ctx context.Context, sp Space) (Space, error) {
	sp.Running = 0
	applySpaceDefaults(&sp)
	if err := normalizeSpace(&sp); err != nil {
		return Space{}, err
	}
	if err := s.validateAgentRef(ctx, sp.AgentID); err != nil {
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
		id, name, executor, target, base_dir, agent, agent_id, model, agent_args, instructions, reply_language, target_branch, concurrency,
		remote, auto_push_target, manual_accept, delivery, isolation, auto_schedule, auto_commit, auto_merge, human_review, auto_retry, max_auto_retries, timeout_seconds, hooks, archived, revision, created_at, updated_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sp.ID, sp.Name, sp.Executor, sp.Target, sp.BaseDir, sp.Agent, sp.AgentID, sp.Model, sp.AgentArgs, sp.Instructions, sp.ReplyLanguage, sp.TargetBranch, sp.Concurrency,
		sp.Remote, boolInt(sp.AutoPushTarget), boolInt(sp.ManualAccept), sp.Delivery, sp.Isolation,
		boolInt(sp.AutoSchedule), boolInt(sp.AutoCommit), boolInt(sp.AutoMerge), boolInt(sp.HumanReview), boolInt(sp.AutoRetry), sp.MaxAutoRetries, sp.TimeoutSeconds, string(hooks), boolInt(sp.Archived), sp.Revision,
		formatTime(sp.CreatedAt), formatTime(sp.UpdatedAt))
	if err != nil {
		return Space{}, fmt.Errorf("tasks: insert space: %w", err)
	}
	s.configChanged()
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
		id, name, executor, target, base_dir, agent, agent_id, model, agent_args, instructions, reply_language, target_branch, concurrency,
		remote, auto_push_target, manual_accept, delivery, isolation, auto_schedule, auto_commit, auto_merge, human_review, auto_retry, max_auto_retries, timeout_seconds, hooks, archived, revision, created_at, updated_at,
		(SELECT COUNT(*) FROM tasks tk WHERE tk.space_id = task_spaces.id AND tk.state = 'running') AS running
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
		id, name, executor, target, base_dir, agent, agent_id, model, agent_args, instructions, reply_language, target_branch, concurrency,
		remote, auto_push_target, manual_accept, delivery, isolation, auto_schedule, auto_commit, auto_merge, human_review, auto_retry, max_auto_retries, timeout_seconds, hooks, archived, revision, created_at, updated_at,
		(SELECT COUNT(*) FROM tasks tk WHERE tk.space_id = task_spaces.id AND tk.state = 'running') AS running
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
		sp                                                          Space
		autoPushTarget, manualAccept                                int
		autoSchedule, autoCommit, autoMerge, humanReview, autoRetry int
		archived                                                    int
		hooks                                                       string
		createdAt, updatedAt                                        string
	)
	if err := sc.Scan(
		&sp.ID, &sp.Name, &sp.Executor, &sp.Target, &sp.BaseDir, &sp.Agent, &sp.AgentID, &sp.Model, &sp.AgentArgs, &sp.Instructions, &sp.ReplyLanguage, &sp.TargetBranch,
		&sp.Concurrency, &sp.Remote, &autoPushTarget, &manualAccept, &sp.Delivery, &sp.Isolation,
		&autoSchedule, &autoCommit, &autoMerge, &humanReview, &autoRetry, &sp.MaxAutoRetries, &sp.TimeoutSeconds, &hooks, &archived, &sp.Revision,
		&createdAt, &updatedAt, &sp.Running,
	); err != nil {
		return Space{}, err
	}
	sp.AutoPushTarget = autoPushTarget != 0
	sp.ManualAccept = manualAccept != 0
	sp.AutoSchedule = autoSchedule != 0
	sp.AutoCommit = autoCommit != 0
	sp.AutoMerge = autoMerge != 0
	sp.HumanReview = humanReview != 0
	sp.AutoRetry = autoRetry != 0
	sp.Archived = archived != 0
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
	if err := s.validateAgentRef(ctx, sp.AgentID); err != nil {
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
		name=?, executor=?, target=?, base_dir=?, agent=?, agent_id=?, model=?, agent_args=?, instructions=?, reply_language=?, target_branch=?, concurrency=?,
		remote=?, auto_push_target=?, manual_accept=?, delivery=?, isolation=?, auto_schedule=?, auto_commit=?, auto_merge=?, human_review=?, auto_retry=?, max_auto_retries=?, timeout_seconds=?, hooks=?, archived=?, revision=revision+1, updated_at=?
		WHERE id=? AND revision=?`,
		sp.Name, sp.Executor, sp.Target, sp.BaseDir, sp.Agent, sp.AgentID, sp.Model, sp.AgentArgs, sp.Instructions, sp.ReplyLanguage, sp.TargetBranch, sp.Concurrency,
		sp.Remote, boolInt(sp.AutoPushTarget), boolInt(sp.ManualAccept), sp.Delivery, sp.Isolation,
		boolInt(sp.AutoSchedule), boolInt(sp.AutoCommit), boolInt(sp.AutoMerge), boolInt(sp.HumanReview), boolInt(sp.AutoRetry), sp.MaxAutoRetries, sp.TimeoutSeconds, string(hooks), boolInt(sp.Archived), formatTime(now),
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
	updated, err := s.GetSpace(ctx, sp.ID)
	if err != nil {
		return Space{}, err
	}
	s.configChanged()
	return updated, nil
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tasks: delete space: %w", err)
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`DELETE FROM runs WHERE task_id IN (SELECT id FROM tasks WHERE space_id = ?)`, []any{id}},
		{`DELETE FROM tasks WHERE space_id = ?`, []any{id}},
		{`DELETE FROM events WHERE space_id = ?`, []any{id}},
		{`DELETE FROM task_spaces WHERE id = ?`, []any{id}},
	} {
		if _, err := tx.ExecContext(ctx, stmt.q, stmt.args...); err != nil {
			tx.Rollback()
			return fmt.Errorf("tasks: delete space: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tasks: delete space: %w", err)
	}
	s.configChanged()
	return nil
}

// validateAgentRef checks that a non-empty agent id points at an existing
// task_agents row.
func (s *Store) validateAgentRef(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if _, err := s.GetAgent(ctx, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ValidationError{Field: "agent_id", Problem: fmt.Sprintf("unknown agent %q", id)}
		}
		return err
	}
	return nil
}

func agentColumns() string {
	return `id, name, kind, model, args, instructions, revision, created_at, updated_at`
}

func scanAgent(sc scanner) (Agent, error) {
	var (
		a               Agent
		created, update string
	)
	if err := sc.Scan(&a.ID, &a.Name, &a.Kind, &a.Model, &a.Args, &a.Instructions, &a.Revision, &created, &update); err != nil {
		return Agent{}, err
	}
	var err error
	if a.CreatedAt, err = parseTime(created); err != nil {
		return Agent{}, fmt.Errorf("tasks: decode agent created_at: %w", err)
	}
	if a.UpdatedAt, err = parseTime(update); err != nil {
		return Agent{}, fmt.Errorf("tasks: decode agent updated_at: %w", err)
	}
	return a, nil
}

// CreateAgent validates and inserts an agent.
func (s *Store) CreateAgent(ctx context.Context, a Agent) (Agent, error) {
	if err := normalizeAgent(&a); err != nil {
		return Agent{}, err
	}
	if a.ID == "" {
		id, err := newID("ag_")
		if err != nil {
			return Agent{}, err
		}
		a.ID = id
	}
	now := nowUTC()
	a.Revision = 1
	a.CreatedAt = now
	a.UpdatedAt = now
	if _, err := s.db.ExecContext(ctx, `INSERT INTO task_agents(
		id, name, kind, model, args, instructions, revision, created_at, updated_at
	) VALUES(?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Name, a.Kind, a.Model, a.Args, a.Instructions, a.Revision,
		formatTime(a.CreatedAt), formatTime(a.UpdatedAt)); err != nil {
		return Agent{}, fmt.Errorf("tasks: insert agent: %w", err)
	}
	s.configChanged()
	return a, nil
}

// GetAgent returns one agent by id.
func (s *Store) GetAgent(ctx context.Context, id string) (Agent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+agentColumns()+` FROM task_agents WHERE id = ?`, id)
	a, err := scanAgent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	return a, err
}

// ListAgents returns all agents ordered by created_at, id.
func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentColumns()+` FROM task_agents ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("tasks: list agents: %w", err)
	}
	defer rows.Close()
	out := []Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks: list agents: %w", err)
	}
	return out, nil
}

// UpdateAgent applies a to the stored agent if its revision still matches.
func (s *Store) UpdateAgent(ctx context.Context, a Agent) (Agent, error) {
	if err := normalizeAgent(&a); err != nil {
		return Agent{}, err
	}
	if a.ID == "" {
		return Agent{}, ErrNotFound
	}
	now := nowUTC()
	res, err := s.db.ExecContext(ctx, `UPDATE task_agents SET
		name=?, kind=?, model=?, args=?, instructions=?, revision=revision+1, updated_at=?
		WHERE id=? AND revision=?`,
		a.Name, a.Kind, a.Model, a.Args, a.Instructions, formatTime(now), a.ID, a.Revision)
	if err != nil {
		return Agent{}, fmt.Errorf("tasks: update agent: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Agent{}, fmt.Errorf("tasks: update agent: %w", err)
	}
	if n == 0 {
		if _, err := s.GetAgent(ctx, a.ID); err != nil {
			return Agent{}, err
		}
		return Agent{}, ErrConflict
	}
	updated, err := s.GetAgent(ctx, a.ID)
	if err != nil {
		return Agent{}, err
	}
	s.configChanged()
	return updated, nil
}

// DeleteAgent removes an agent and clears space and task references to it.
func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	if _, err := s.GetAgent(ctx, id); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tasks: begin delete agent: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE task_spaces SET agent_id = '' WHERE agent_id = ?`, id); err != nil {
		return fmt.Errorf("tasks: clear space agent refs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET agent_id = '' WHERE agent_id = ?`, id); err != nil {
		return fmt.Errorf("tasks: clear task agent refs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_agents WHERE id = ?`, id); err != nil {
		return fmt.Errorf("tasks: delete agent: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tasks: commit delete agent: %w", err)
	}
	s.configChanged()
	return nil
}
