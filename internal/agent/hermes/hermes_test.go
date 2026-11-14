package hermes

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// testSchema is the minimal isomorphic Hermes schema: only the tables/columns
// this adapter actually depends on. It deliberately drops the other ~330
// Hermes tables so the tests never touch the real machine store.
const testSchema = `
CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    source TEXT NOT NULL,
    title TEXT,
    cwd TEXT,
    profile_name TEXT,
    started_at REAL NOT NULL,
    last_activity_at REAL,
    message_count INTEGER DEFAULT 0,
    tool_call_count INTEGER DEFAULT 0,
    estimated_cost_usd REAL,
    cost_source TEXT,
    git_branch TEXT,
    archived INTEGER NOT NULL DEFAULT 0,
    hidden INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    role TEXT NOT NULL,
    content TEXT,
    tool_calls TEXT,
    tool_name TEXT,
    reasoning TEXT,
    display_order INTEGER,
    timestamp REAL NOT NULL,
    active INTEGER NOT NULL DEFAULT 1,
    compacted INTEGER NOT NULL DEFAULT 0
);`

func newTestStore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	if _, err := db.Exec(testSchema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	db.Close()
	return path
}

func execSQL(t *testing.T, path, query string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open for write: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

const insertSession = `INSERT INTO sessions
  (id, source, title, cwd, profile_name, started_at, last_activity_at,
   message_count, tool_call_count, estimated_cost_usd, git_branch, archived, hidden)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

func seedSessions(t *testing.T, path string) {
	t.Helper()
	execSQL(t, path, insertSession, "feishu-1", "feishu", "飞书会话", "/home/tar/w", "default",
		1000.0, 2000.0, 3, 1, 0.25, "main", 0, 0)
	execSQL(t, path, insertSession, "gui-1", "gui", "GUI 会话", "", "default",
		1000.0, 1500.0, 1, 0, 0.0, "", 0, 0)
	execSQL(t, path, insertSession, "cron-1", "cron", "cron job", "", "default",
		1000.0, 9000.0, 0, 0, 0.0, "", 0, 0)
	execSQL(t, path, insertSession, "subagent-1", "subagent", "sub", "", "default",
		1000.0, 8000.0, 0, 0, 0.0, "", 0, 0)
	execSQL(t, path, insertSession, "archived-1", "feishu", "archived", "", "default",
		1000.0, 7000.0, 0, 0, 0.0, "", 1, 0)
	execSQL(t, path, insertSession, "hidden-1", "tui", "hidden", "", "default",
		1000.0, 6000.0, 0, 0, 0.0, "", 0, 1)
}

// TestListSourceFilter covers (1) default foreground sources and (2) archived/
// hidden exclusion, plus ordering and the include-background expansion.
func TestListSourceFilter(t *testing.T) {
	path := newTestStore(t)
	seedSessions(t, path)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()
	ctx := context.Background()

	got, err := a.List(ctx, agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var ids []string
	for _, s := range got {
		ids = append(ids, s.ID)
		if s.Agent != AgentName {
			t.Errorf("session %s: agent = %q", s.ID, s.Agent)
		}
	}
	want := []string{"feishu-1", "gui-1"} // ordered by last_activity_at desc
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("default list = %v, want %v", ids, want)
	}
	if got[0].Source == "cron" || got[0].Source == "subagent" {
		t.Fatalf("background source leaked into default list: %+v", got[0])
	}
	if got[0].Title != "飞书会话" || got[0].Cwd != "/home/tar/w" || got[0].Profile != "default" {
		t.Errorf("first session fields wrong: %+v", got[0])
	}
	if got[0].CostUSD != 0.25 || got[0].GitBranch != "main" {
		t.Errorf("first session cost/branch wrong: %+v", got[0])
	}
	if got[0].UpdatedAt == nil || !got[0].UpdatedAt.Equal(floatToTime(2000.0)) {
		t.Errorf("updated_at = %v", got[0].UpdatedAt)
	}
	if got[0].Status != proto.StatusUnknown && got[0].Status != proto.StatusDone {
		t.Errorf("unexpected status %q", got[0].Status)
	}

	all, err := a.List(ctx, agent.ListOptions{IncludeBackground: true})
	if err != nil {
		t.Fatalf("List(background): %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("background list len = %d, want 4 (cron, subagent, feishu, gui; archived/hidden excluded)", len(all))
	}
	if all[0].ID != "cron-1" {
		t.Errorf("background list should be ordered by activity desc, got %s first", all[0].ID)
	}

	limited, err := a.List(ctx, agent.ListOptions{Limit: 1, IncludeBackground: true})
	if err != nil {
		t.Fatalf("List(limit): %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limit not honored: len=%d", len(limited))
	}
}

func seedMessages(t *testing.T, path string) {
	t.Helper()
	execSQL(t, path, `INSERT INTO messages
	  (session_id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp, active, compacted)
	  VALUES ('feishu-1','user','hello world',NULL,NULL,NULL,1,1000.0,1,0)`)
	execSQL(t, path, `INSERT INTO messages
	  (session_id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp, active, compacted)
	  VALUES ('feishu-1','assistant','',?,NULL,'thinking hard',2,1001.0,1,0)`,
		`[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}]`)
	execSQL(t, path, `INSERT INTO messages
	  (session_id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp, active, compacted)
	  VALUES ('feishu-1','tool','file contents',NULL,'read_file',NULL,3,1002.0,1,0)`)
	// compaction artifact: must be skipped, not deleted
	execSQL(t, path, `INSERT INTO messages
	  (session_id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp, active, compacted)
	  VALUES ('feishu-1','assistant','COMPACTED SUMMARY',NULL,NULL,NULL,4,1003.0,0,1)`)
	// superseded/inactive row: also skipped
	execSQL(t, path, `INSERT INTO messages
	  (session_id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp, active, compacted)
	  VALUES ('feishu-1','user','superseded',NULL,NULL,NULL,5,1004.0,0,0)`)
	execSQL(t, path, `INSERT INTO messages
	  (session_id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp, active, compacted)
	  VALUES ('feishu-1','session_meta','',NULL,NULL,NULL,NULL,1005.0,1,0)`)
}

// TestTranscriptSkipsCompacted covers (3) compacted/active filtering and the
// row -> event mapping.
func TestTranscriptSkipsCompacted(t *testing.T) {
	path := newTestStore(t)
	seedSessions(t, path)
	seedMessages(t, path)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()

	events, next, err := a.Transcript(context.Background(), "feishu-1", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 4 { // 6 rows: compacted + inactive skipped
		t.Fatalf("len(events) = %d, want 4: %+v", len(events), events)
	}
	for _, ev := range events {
		if strings.Contains(ev.Text, "COMPACTED") || strings.Contains(ev.Text, "superseded") {
			t.Fatalf("compacted/inactive row leaked: %+v", ev)
		}
	}
	types := make([]proto.EventType, len(events))
	for i, ev := range events {
		types[i] = ev.Type
	}
	want := []proto.EventType{
		proto.EventUserMessage, proto.EventToolCall, proto.EventToolResult,
		proto.EventSessionMeta,
	}
	if strings.Join(toStrings(types), ",") != strings.Join(toStrings(want), ",") {
		t.Fatalf("types = %v, want %v", types, want)
	}
	if events[1].ToolName != "read_file" || !strings.Contains(events[1].Text, `"path"`) {
		t.Errorf("tool_call rendering wrong: %+v", events[1])
	}
	if events[2].ToolName != "read_file" || events[2].Text != "file contents" {
		t.Errorf("tool_result rendering wrong: %+v", events[2])
	}
	if next.SinceID != 6 {
		t.Errorf("cursor = %d, want 6 (all rows seen, including skipped ones)", next.SinceID)
	}

	// (4) incremental cursor: only rows after the given id come back.
	inc, newNext, err := a.Transcript(context.Background(), "feishu-1", agent.Cursor{SinceID: 4}, 0)
	if err != nil {
		t.Fatalf("Transcript(incremental): %v", err)
	}
	if len(inc) != 1 || inc[0].Type != proto.EventSessionMeta {
		t.Fatalf("incremental transcript = %+v, want 1 session_meta", inc)
	}
	if newNext.SinceID != 6 {
		t.Errorf("incremental cursor = %d, want 6", newNext.SinceID)
	}
	replay, _, err := a.Transcript(context.Background(), "feishu-1", agent.Cursor{SinceID: newNext.SinceID}, 0)
	if err != nil {
		t.Fatalf("Transcript(replay): %v", err)
	}
	if len(replay) != 0 {
		t.Fatalf("replay with latest cursor returned %d events", len(replay))
	}

	// limit caps native rows
	ltd, _, err := a.Transcript(context.Background(), "feishu-1", agent.Cursor{}, 2)
	if err != nil {
		t.Fatalf("Transcript(limit): %v", err)
	}
	if len(ltd) != 2 {
		t.Fatalf("limit not honored: %d events", len(ltd))
	}
}

func toStrings[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	return out
}

func TestTranscriptUnknownSession(t *testing.T) {
	path := newTestStore(t)
	seedSessions(t, path)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()

	_, _, err = a.Transcript(context.Background(), "nope", agent.Cursor{}, 0)
	if err == nil || !strings.Contains(err.Error(), "unknown session") {
		t.Fatalf("err = %v, want unknown session error", err)
	}
}

// TestSearchFallback covers the LIKE path used when messages_fts is absent
// (the test schema has no FTS index at all).
func TestSearchFallback(t *testing.T) {
	path := newTestStore(t)
	seedSessions(t, path)
	seedMessages(t, path)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()
	if a.HasFTS() {
		t.Fatal("test store unexpectedly has FTS")
	}

	hits, err := a.Search(context.Background(), "file contents", agent.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits = %d, want 1: %+v", len(hits), hits)
	}
	if hits[0].SessionID != "feishu-1" || hits[0].Role != "tool" {
		t.Errorf("hit wrong: %+v", hits[0])
	}
	if !strings.Contains(hits[0].Snippet, "file contents") {
		t.Errorf("snippet = %q", hits[0].Snippet)
	}

	// a query FTS5 would reject must not panic or error on the LIKE path
	if _, err := a.Search(context.Background(), "AND OR (", agent.SearchOptions{}); err != nil {
		t.Fatalf("literal search failed: %v", err)
	}
	if _, err := a.Search(context.Background(), "", agent.SearchOptions{}); err != nil {
		t.Fatalf("empty search failed: %v", err)
	}
}

// TestUnknownSchema covers (5): a foreign/corrupt database yields a typed
// error, never a panic.
func TestUnknownSchema(t *testing.T) {
	ctx := context.Background()

	t.Run("not a sqlite file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.db")
		if err := os.WriteFile(path, []byte("definitely not sqlite"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); err == nil {
			t.Fatal("Open succeeded on a non-sqlite file")
		}
	})

	t.Run("missing tables", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.db")
		execSQL(t, path, `CREATE TABLE whatever (x INTEGER)`)
		_, err := Open(path)
		if err == nil {
			t.Fatal("Open succeeded on an unrelated schema")
		}
		var use *UnsupportedSchemaError
		if !errors.As(err, &use) {
			t.Fatalf("err = %T %v, want *UnsupportedSchemaError", err, err)
		}
	})

	t.Run("missing column", func(t *testing.T) {
		path := newTestStore(t)
		execSQL(t, path, `ALTER TABLE messages DROP COLUMN active`)
		_, err := Open(path)
		var use *UnsupportedSchemaError
		if !errors.As(err, &use) {
			t.Fatalf("err = %T %v, want *UnsupportedSchemaError", err, err)
		}
		if !strings.Contains(err.Error(), "active") {
			t.Errorf("error should name the missing column: %v", err)
		}
	})

	t.Run("nonexistent file", func(t *testing.T) {
		if _, err := Open(filepath.Join(t.TempDir(), "absent.db")); err == nil {
			t.Fatal("Open succeeded on a nonexistent file")
		}
		_ = ctx
	})
}

// TestRenderMessage pins the row -> event mapping, including the assistant
// precedence rule (text > tool calls > reasoning).
func TestRenderMessage(t *testing.T) {
	cases := []struct {
		name      string
		role      string
		content   string
		toolCalls string
		toolName  string
		reasoning string
		wantType  proto.EventType
		wantName  string
	}{
		{"user text", "user", "hi", "", "", "", proto.EventUserMessage, ""},
		{"assistant text", "assistant", "done", "", "", "hmm", proto.EventAssistantText, ""},
		{"assistant tool calls", "assistant", "", `[{"function":{"name":"a","arguments":"{}"}},{"function":{"name":"b","arguments":"{}"}}]`, "", "", proto.EventToolCall, "a,b"},
		{"assistant reasoning only", "assistant", "", "", "", "so...", proto.EventThinking, ""},
		{"tool result", "tool", "out", "", "shell", "", proto.EventToolResult, "shell"},
		{"session meta", "session_meta", "", "", "", "", proto.EventSessionMeta, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, ok := renderMessage(7, c.role, c.content, c.toolCalls, c.toolName, c.reasoning, 42.0)
			if !ok {
				t.Fatal("not rendered")
			}
			if ev.Type != c.wantType {
				t.Errorf("type = %q, want %q", ev.Type, c.wantType)
			}
			if ev.ToolName != c.wantName {
				t.Errorf("tool_name = %q, want %q", ev.ToolName, c.wantName)
			}
			if ev.ID != 7 {
				t.Errorf("id = %d", ev.ID)
			}
		})
	}
	if _, ok := renderMessage(1, "weird", "x", "", "", "", 1.0); ok {
		t.Error("unknown role should not render")
	}
}

// TestReadOnly proves the connection cannot write: the whole point of M0-H.
func TestReadOnly(t *testing.T) {
	path := newTestStore(t)
	seedSessions(t, path)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()

	if _, err := a.db.Exec(`INSERT INTO sessions (id, source, started_at) VALUES ('x','cron',1.0)`); err == nil {
		t.Fatal("write succeeded through the read-only adapter")
	}
	if _, err := a.db.Exec(`DELETE FROM messages`); err == nil {
		t.Fatal("delete succeeded through the read-only adapter")
	}
}

// TestCapabilities pins the declared capability surface. M0-H had no write
// side; M1-H adds Send/Resume/New and nothing else — capabilities that are not
// really implemented (watch/interrupt/approve/kill) stay undeclared.
func TestCapabilities(t *testing.T) {
	path := newTestStore(t)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()
	caps := a.Capabilities()
	for _, want := range []agent.Cap{agent.CapList, agent.CapRead, agent.CapUsage,
		agent.CapSend, agent.CapResume, agent.CapNew} {
		if caps&want == 0 {
			t.Errorf("capability %v missing from %v", want, caps)
		}
	}
	for _, absent := range []agent.Cap{agent.CapWatch, agent.CapInterrupt, agent.CapApprove,
		agent.CapKill, agent.CapRename, agent.CapAttach} {
		if caps&absent != 0 {
			t.Errorf("capability %v should not be declared: not implemented (%v)", absent, caps)
		}
	}
}

func TestDeriveStatus(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Minute)
	stale := now.Add(-time.Hour)
	cases := []struct {
		role string
		at   *time.Time
		want proto.Status
	}{
		{"user", &fresh, proto.StatusWorking},
		{"user", &stale, proto.StatusUnknown},
		{"user", nil, proto.StatusUnknown},
		{"assistant", &stale, proto.StatusDone},
		{"tool", &fresh, proto.StatusUnknown},
		{"", &fresh, proto.StatusUnknown},
	}
	for _, c := range cases {
		if got := deriveStatus(c.role, c.at, now); got != c.want {
			t.Errorf("deriveStatus(%q) = %q, want %q", c.role, got, c.want)
		}
	}
}
