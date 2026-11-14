// Package hermes is the Hermes adapter. M0-H is the read side: it reads the
// machine-level session store at ~/.hermes/state.db (SQLite) and maps it onto
// proto types. M1-H adds the write side (chat.go): it drives `hermes chat
// --format stream-json` as a child process to send a message or start a session.
//
// Hard rules for this package:
//   - the database is opened with mode=ro (+ PRAGMA query_only); nothing is
//     ever written to Hermes state — the write side goes through Hermes' own
//     headless CLI, never through SQL;
//   - only tables/columns that were actually observed are used, and an
//     unrecognized schema produces an explicit error instead of a guess;
//   - no global file scans, no network, and no long-lived process: each turn is
//     one short child process with a bounded timeout.
package hermes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite, keeps CGO_ENABLED=0 builds working
)

// AgentName is the adapter id used with --agent.
const AgentName = "hermes"

// DefaultDBPath is where Hermes keeps its authoritative session store.
const DefaultDBPath = "~/.hermes/state.db"

// ForegroundSources are the interactive session sources roost lists by default.
// Hermes' own cron (2708 rows on this machine) and subagent sessions are
// background noise and only appear with --include-background.
var ForegroundSources = []string{"feishu", "gui", "tui", "cli"}

// UnsupportedSchemaError is returned when the SQLite file is not a Hermes state
// store (or is a version whose schema we do not recognize). Callers should
// surface it as "known unsupported" and fall back to another channel.
type UnsupportedSchemaError struct {
	Path    string
	Problem string
}

func (e *UnsupportedSchemaError) Error() string {
	return fmt.Sprintf("hermes: unsupported schema in %s: %s", e.Path, e.Problem)
}

// requiredColumns is the schema contract this adapter depends on. Columns not
// listed here may change under us; these may not.
var requiredColumns = map[string][]string{
	"sessions": {
		"id", "source", "title", "cwd", "profile_name", "message_count",
		"tool_call_count", "last_activity_at", "started_at",
		"estimated_cost_usd", "git_branch", "archived", "hidden",
	},
	"messages": {
		"id", "session_id", "role", "content", "tool_calls", "tool_name",
		"reasoning", "display_order", "timestamp", "active", "compacted",
	},
}

// Adapter is the Hermes adapter: a read-only state.db handle plus a headless
// chat driver.
type Adapter struct {
	path   string
	db     *sql.DB
	hasFTS bool // messages_fts (external-content FTS5) is present and usable

	// BinPath is the hermes executable used by Send. Empty means look up
	// "hermes" on PATH at call time; tests point it at a fake script.
	BinPath string
}

// Open opens the Hermes state store read-only and validates its schema.
func Open(path string) (*Adapter, error) {
	if path == "" {
		path = DefaultDBPath
	}
	abs, err := expandPath(path)
	if err != nil {
		return nil, err
	}
	// file: URI with mode=ro, plus query_only as belt-and-braces. The modernc
	// driver passes both to SQLite.
	u := &url.URL{
		Scheme:   "file",
		Path:     abs,
		RawQuery: "mode=ro&_pragma=query_only(1)",
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("hermes: open %s: %w", abs, err)
	}
	// One connection: read-only, and it keeps the connection's pragmas stable.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("hermes: open %s: %w", abs, err)
	}
	var queryOnly int
	if err := db.QueryRowContext(ctx, "PRAGMA query_only").Scan(&queryOnly); err != nil {
		db.Close()
		return nil, fmt.Errorf("hermes: verify read-only mode: %w", err)
	}
	if queryOnly != 1 {
		db.Close()
		return nil, errors.New("hermes: refusing to use a writable connection")
	}

	a := &Adapter{path: abs, db: db}
	if err := a.checkSchema(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return a, nil
}

// Close releases the database handle.
func (a *Adapter) Close() error { return a.db.Close() }

// Path is the resolved on-disk database path (for diagnostics).
func (a *Adapter) Path() string { return a.path }

// HasFTS reports whether full-text search is available (otherwise Search falls
// back to a literal scan).
func (a *Adapter) HasFTS() bool { return a.hasFTS }

func (a *Adapter) checkSchema(ctx context.Context) error {
	for _, table := range sortedKeys(requiredColumns) {
		exists, err := a.tableExists(ctx, table)
		if err != nil {
			return fmt.Errorf("hermes: inspect %s: %w", a.path, err)
		}
		if !exists {
			return &UnsupportedSchemaError{a.path, fmt.Sprintf("table %q not found", table)}
		}
		cols, err := a.columns(ctx, table)
		if err != nil {
			return fmt.Errorf("hermes: inspect %s.%s: %w", a.path, table, err)
		}
		var missing []string
		for _, want := range requiredColumns[table] {
			if _, ok := cols[want]; !ok {
				missing = append(missing, want)
			}
		}
		if len(missing) > 0 {
			return &UnsupportedSchemaError{a.path, fmt.Sprintf(
				"table %q is missing columns %s (schema changed upstream?)",
				table, strings.Join(missing, ", "))}
		}
	}
	fts, err := a.tableExists(ctx, "messages_fts")
	if err != nil {
		return fmt.Errorf("hermes: inspect %s: %w", a.path, err)
	}
	a.hasFTS = fts
	return nil
}

func (a *Adapter) tableExists(ctx context.Context, name string) (bool, error) {
	var n int
	err := a.db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE name = ? AND type IN ('table','view')`,
		name).Scan(&n)
	return n > 0, err
}

func (a *Adapter) columns(ctx context.Context, table string) (map[string]struct{}, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = struct{}{}
	}
	return out, rows.Err()
}

func expandPath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") || path == "~" {
		home, err := homeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
	}
	return filepath.Abs(path)
}

func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func nullString(s sql.NullString) string {
	if s.Valid {
		return s.String
	}
	return ""
}

func homeDir() (string, error) { return os.UserHomeDir() }

// floatToTime converts Hermes' REAL unix-seconds timestamps into a UTC time.
// The fractional part carries sub-second precision (observed: 1794627109.0505908).
func floatToTime(f float64) time.Time {
	sec := int64(f)
	nsec := int64((f - float64(sec)) * 1e9)
	return time.Unix(sec, nsec).UTC()
}
