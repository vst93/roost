package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// server is a minimal `hermes serve`: the read endpoints the adapter uses.
func server(t *testing.T, token string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Health{OK: true, Version: "0.23.1"})
	})
	mux.HandleFunc("/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("X-Hermes-Session-Token") != token {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"detail": "nope"})
			return
		}
		if r.URL.Query().Get("order") != "recent" {
			t.Errorf("order = %q, want recent", r.URL.Query().Get("order"))
		}
		json.NewEncoder(w).Encode(map[string]any{
			"sessions": []map[string]any{
				{"id": "s1", "title": "Fix the upload test", "cwd": "/tmp/p", "message_count": 6,
					"last_activity_at": 1700000000.0, "source": "gui"},
			},
			"total": 1,
		})
	})
	mux.HandleFunc("/api/sessions/s1/messages", func(w http.ResponseWriter, r *http.Request) {
		if order := r.URL.Query().Get("order"); order != "latest" && order != "oldest" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"detail": "order must be one of: oldest, latest"})
			return
		}
		content := "Found it: the test shares one server."
		reasoning := "the failure is a race"
		tool := "upload_test.go"
		json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"messages": []map[string]any{
				{"id": 1, "role": "user", "content": "why does it fail?", "timestamp": 1700000001.0},
				{"id": 2, "role": "assistant", "content": content, "reasoning": reasoning, "timestamp": 1700000002.0},
				{"id": 3, "role": "tool", "content": "package upload_test", "tool_name": "Read",
					"timestamp": 1700000003.0},
				{"id": 4, "role": "assistant", "content": nil, "tool_calls": []map[string]any{
					{"id": "c1", "function": map[string]any{"name": "Grep",
						"arguments": json.RawMessage(`{"pattern":"TempDir","path":"` + tool + `"}`)}},
				}, "timestamp": 1700000004.0},
			},
			"pagination": map[string]any{"limit": 200, "order": "latest", "returned": 4, "has_more": false},
		})
	})
	mux.HandleFunc("/api/sessions/nope/messages", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"detail": "unknown session"})
	})
	return httptest.NewServer(mux)
}

func TestListMapsRows(t *testing.T) {
	srv := server(t, "")
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d", len(ss))
	}
	s := ss[0]
	if s.ID != "s1" || s.Source != "src" || s.Title != "Fix the upload test" {
		t.Errorf("session = %+v", s)
	}
	if s.Messages != 6 || s.Updated.IsZero() {
		t.Errorf("meta missing: %+v", s)
	}
	if !s.Writable {
		t.Error("a Hermes session can take a reply")
	}
}

func TestTokenGoesInTheLegacyHeaderOnLoopback(t *testing.T) {
	srv := server(t, "secret")
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "secret"})
	if !a.cfg.IsLoopback() {
		t.Skip("the test server is not loopback here")
	}
	if _, err := a.List(context.Background()); err != nil {
		t.Fatalf("a correct token was refused: %v", err)
	}
	bad := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "wrong"})
	_, err := bad.List(context.Background())
	if !IsUnauthorized(err) {
		t.Fatalf("err = %v, want unauthorized", err)
	}
}

func TestTranscriptMapsRolesAndTools(t *testing.T) {
	srv := server(t, "")
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	evs, err := a.Transcript(context.Background(), "s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	var user, assistant, thinking, tool int
	for _, e := range evs {
		switch {
		case e.Kind == core.EventMessage && e.Role == core.RoleUser:
			user++
		case e.Kind == core.EventMessage && e.Role == core.RoleAssistant:
			assistant++
		case e.Kind == core.EventThinking:
			thinking++
		case e.Kind == core.EventTool:
			tool++
		}
	}
	if user != 1 || assistant != 1 || thinking != 1 {
		t.Errorf("user=%d assistant=%d thinking=%d", user, assistant, thinking)
	}
	// The tool row and the tool call in the assistant row are both tool events.
	if tool != 2 {
		t.Errorf("tool events = %d, want 2", tool)
	}
}

func TestToolCallSummaryUsesTheNamingArgument(t *testing.T) {
	srv := server(t, "")
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	evs, _ := a.Transcript(context.Background(), "s1", 0)
	for _, e := range evs {
		if e.Tool == "Grep" {
			if e.Title != "TempDir" && e.Title != "upload_test.go" {
				t.Errorf("tool title = %q, want the pattern or the path", e.Title)
			}
			return
		}
	}
	t.Error("no Grep event")
}

func TestUnknownSessionIsNoSession(t *testing.T) {
	srv := server(t, "")
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	_, err := a.Transcript(context.Background(), "nope", 0)
	if !adapter.IsNoSession(err) {
		t.Fatalf("err = %v, want NoSession", err)
	}
}

func TestUnreachableIsUnavailable(t *testing.T) {
	a := New(Config{BaseURL: "http://127.0.0.1:1", SourceID: "src"})
	_, err := a.List(context.Background())
	var u *adapter.Unavailable
	if !asUnavailable(err, &u) {
		t.Fatalf("err = %v, want Unavailable", err)
	}
}

func asUnavailable(err error, target **adapter.Unavailable) bool {
	for err != nil {
		if u, ok := err.(*adapter.Unavailable); ok {
			*target = u
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestHealthIsPublic(t *testing.T) {
	srv := server(t, "secret")
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	h, err := a.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !h.OK || h.Version == "" {
		t.Errorf("health = %+v", h)
	}
}

// TestAScheduledJobsPreambleIsNotThePersonsMessage is a shape only a live
// instance has: a cron session stores its instructions under the user role.
func TestAScheduledJobsPreambleIsNotThePersonsMessage(t *testing.T) {
	content := `"[IMPORTANT: You are running as a scheduled cron job. DELIVERY: your final response will be sent.]"`
	row := messageRow{ID: 1, Role: "user", Content: json.RawMessage(content), Timestamp: 1700000000}
	evs := eventsOf(row)
	if len(evs) != 1 {
		t.Fatalf("events = %d", len(evs))
	}
	if evs[0].Role == core.RoleUser {
		t.Error("the runtime's own instructions were shown as something the person said")
	}
	if evs[0].Kind != core.EventNotice {
		t.Errorf("kind = %v, want a notice", evs[0].Kind)
	}
}

// TestAPersonsMessageStartingWithABracketIsKept: the rule must not swallow a
// real message that happens to begin with punctuation.
func TestAPersonsMessageStartingWithABracketIsKept(t *testing.T) {
	content := `"[URGENT] the build is red on main"`
	row := messageRow{ID: 1, Role: "user", Content: json.RawMessage(content), Timestamp: 1700000000}
	evs := eventsOf(row)
	if len(evs) != 1 || evs[0].Role != core.RoleUser {
		t.Fatalf("a person's message was dropped: %+v", evs)
	}
}

// TestSessionMetaRowIsSkipped keeps a bookkeeping row out of the transcript.
func TestSessionMetaRowIsSkipped(t *testing.T) {
	row := messageRow{ID: 1, Role: "session_meta", Content: json.RawMessage(`""`), Timestamp: 1700000000}
	if evs := eventsOf(row); len(evs) != 0 {
		t.Errorf("a session_meta row became %d events", len(evs))
	}
}

func TestTranscriptPaginatesLongSessions(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions/long/messages", func(w http.ResponseWriter, r *http.Request) {
		if order := r.URL.Query().Get("order"); order != "latest" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"detail": "order must be one of: oldest, latest"})
			return
		}
		// 0.23 pages by keyset cursor: the token names the page it follows, and
		// the next page is strictly older than the rows already returned.
		switch before := r.URL.Query().Get("before_cursor"); before {
		case "":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "long",
				"messages": []map[string]any{
					{"id": 3, "role": "user", "content": "third", "timestamp": 1700000003.0},
					{"id": 4, "role": "assistant", "content": "fourth", "timestamp": 1700000004.0},
				},
				"pagination": map[string]any{"has_more": true, "next_cursor": "cursor-3"},
			})
		case "cursor-3":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "long",
				"messages": []map[string]any{
					{"id": 1, "role": "user", "content": "first", "timestamp": 1700000001.0},
					{"id": 2, "role": "assistant", "content": "second", "timestamp": 1700000002.0},
				},
				"pagination": map[string]any{"has_more": false},
			})
		default:
			t.Errorf("unexpected cursor %q", before)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})

	page1, err := a.TranscriptPage(context.Background(), "long", "", 2)
	if err != nil || !page1.HasMore || page1.Cursor != "cursor-3" || len(page1.Events) != 2 {
		t.Fatalf("page1 = %+v, err=%v", page1, err)
	}
	if page1.Events[0].Text != "third" || page1.Events[1].Text != "fourth" {
		t.Fatalf("page1 order = %+v", page1.Events)
	}
	page2, err := a.TranscriptPage(context.Background(), "long", page1.Cursor, 2)
	if err != nil || page2.HasMore || len(page2.Events) != 2 {
		t.Fatalf("page2 = %+v, err=%v", page2, err)
	}
	all, err := a.Transcript(context.Background(), "long", 0)
	if err != nil || len(all) != 4 {
		t.Fatalf("full transcript = %d events, err=%v", len(all), err)
	}
	for i, want := range []string{"first", "second", "third", "fourth"} {
		if all[i].Text != want {
			t.Fatalf("event %d = %q, want %q", i, all[i].Text, want)
		}
	}
}

// A 0.23 body is arbitrary JSON: a typed part list is how an image or a
// multi-block reply is stored. Decoding it as a string failed the whole page.
func TestStructuredContentIsFlattened(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"plain", `"hello"`, "hello"},
		{"parts", `[{"type":"text","text":"first"},{"type":"text","text":"second"}]`, "first\nsecond"},
		{"image", `[{"type":"text","text":"look"},{"type":"image","source":{}}]`, "look\n[image]"},
		{"object", `{"answer":42}`, `{"answer":42}`},
		// A service that stores the body as a JSON string holding JSON must not
		// render the inner JSON's escaping as the message.
		{"double encoded parts", `"[{\"type\":\"text\",\"text\":\"first\"},{\"type\":\"text\",\"text\":\"second\"}]"`, "first\nsecond"},
		{"null", `null`, ""},
		{"empty list", `[]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentText(json.RawMessage(tc.raw)); got != tc.want {
				t.Fatalf("contentText(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
	row := messageRow{ID: 7, Role: "user", Content: json.RawMessage(`[{"type":"text","text":"and the fixture?"}]`)}
	evs := eventsOf(row)
	if len(evs) != 1 || evs[0].Role != core.RoleUser || evs[0].Text != "and the fixture?" {
		t.Fatalf("a structured user message = %+v", evs)
	}
}

// A cursor page carries its own pagination object; the next request must send
// that token as before_cursor, not the oldest row id.
func TestCursorPagesWalkBackwards(t *testing.T) {
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions/s/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("order") != "latest" {
			t.Errorf("order = %q", r.URL.Query().Get("order"))
		}
		cursor := r.URL.Query().Get("before_cursor")
		seen = append(seen, cursor)
		switch cursor {
		case "":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "s",
				"messages": []map[string]any{
					{"id": 5, "role": "user", "content": "five", "timestamp": 1700000005.0},
					{"id": 6, "role": "assistant", "content": "six", "timestamp": 1700000006.0},
				},
				"pagination": map[string]any{"has_more": true, "next_cursor": "WyJtMSIsNCw0", "order": "latest"},
			})
		case "WyJtMSIsNCw0":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "s",
				"messages": []map[string]any{
					{"id": 1, "role": "user", "content": "one", "timestamp": 1700000001.0},
				},
				"pagination": map[string]any{"has_more": false},
			})
		default:
			t.Errorf("unexpected cursor %q", cursor)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})

	first, err := a.TranscriptPage(context.Background(), "s", "", 2)
	if err != nil || !first.HasMore || first.Cursor != "WyJtMSIsNCw0" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := a.TranscriptPage(context.Background(), "s", first.Cursor, 2)
	if err != nil || second.HasMore || len(second.Events) != 1 {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	if len(seen) != 2 || seen[0] != "" || seen[1] != first.Cursor {
		t.Fatalf("cursors sent = %v", seen)
	}
}

// A server that predates the cursor protocol is still readable: it refuses
// order=latest, and the older request shape answers.
func TestOlderServerFallsBackToTheLegacyShape(t *testing.T) {
	var legacyCalls, rejectedCalls int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions/old/messages", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order") == "latest" || q.Has("before_cursor") {
			rejectedCalls++
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"detail": "order must be one of: oldest, latest"})
			return
		}
		if q.Get("order") != "recent" {
			t.Errorf("legacy order = %q", q.Get("order"))
		}
		legacyCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "old",
			"messages": []map[string]any{
				{"id": 1, "role": "user", "content": "before the update", "timestamp": 1700000001.0},
			},
			"total": 1,
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	for range 2 {
		page, err := a.TranscriptPage(context.Background(), "old", "", 50)
		if err != nil || len(page.Events) != 1 || page.Events[0].Text != "before the update" {
			t.Fatalf("legacy page = %+v, %v", page, err)
		}
	}
	if legacyCalls != 2 || rejectedCalls != 1 {
		t.Fatalf("got %d legacy requests and %d rejected requests", legacyCalls, rejectedCalls)
	}
}

// A row the service shortened must stay expandable, and a compaction summary is
// history the person did not write.
func TestTruncatedAndSummaryRowsAreLabelled(t *testing.T) {
	truncated := messageRow{ID: 9, Role: "tool", ToolName: ptr("terminal"), Timestamp: 1700000000,
		Content: json.RawMessage(`"partial output"`), Truncated: true}
	evs := eventsOf(truncated)
	if len(evs) != 1 || !evs[0].Truncated || evs[0].Tool != "terminal" {
		t.Fatalf("truncated tool row = %+v", evs)
	}
	summary := messageRow{ID: 10, Role: "user", Timestamp: 1700000001, Summary: true,
		Content: json.RawMessage(`"earlier turns, condensed"`)}
	if evs := eventsOf(summary); len(evs) == 0 {
		t.Fatal("a compaction summary disappeared from the transcript")
	}
}

func ptr(s string) *string { return &s }

// A shortened tool body is expandable through the single-row read, which is
// what the page's `content_truncated` flag promises.
func TestExpandReadsTheWholeTruncatedRow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions/s/messages/37", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s",
			"message": map[string]any{"id": 37, "role": "tool", "tool_name": "terminal",
				"content": `{"output":"ZZZ_BIG_TAIL","exit_code":0}`, "timestamp": 1700000001.0},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	text, err := a.Expand(context.Background(), "s", "37-t0")
	if err != nil || !strings.Contains(text, "ZZZ_BIG_TAIL") {
		t.Fatalf("expand = %q, %v", text, err)
	}
	if _, err := a.Expand(context.Background(), "s", "missing"); err == nil {
		t.Fatal("a missing row expanded")
	}
}

// The service hides its own scaffolding rows and may carry the text it wants
// shown in display_content: a mid-turn steer, or a prompt a hook replaced.
func TestHiddenAndDisplayRowsFollowTheService(t *testing.T) {
	hidden := messageRow{ID: 11, Role: "user", DisplayKind: "hidden",
		Content: json.RawMessage(`"[System: stream timeout nudge]"`)}
	if evs := eventsOf(hidden); len(evs) != 0 {
		t.Fatalf("a hidden scaffold row was drawn: %+v", evs)
	}
	steer := messageRow{ID: 12, Role: "user", DisplayKind: "steer",
		Content:        json.RawMessage(`"[steer] keep going"`),
		DisplayContent: json.RawMessage(`"actually, use the other fixture"`)}
	evs := eventsOf(steer)
	if len(evs) != 1 || evs[0].Text != "actually, use the other fixture" {
		t.Fatalf("the steer showed the model-facing marker: %+v", evs)
	}
}

// TestAToolResultFoldsUnderItsCall: a result row is stored apart from the call
// that asked for it and carries no name of its own. Left alone it drew as a
// bare JSON body, which read as the conversation running together.
func TestAToolResultFoldsUnderItsCall(t *testing.T) {
	call := messageRow{ID: 1, Role: "assistant", ToolCalls: json.RawMessage(
		`[{"id":"call-1","type":"function","function":{"name":"terminal","arguments":"{\"command\":\"ls\"}"}}]`)}
	result := messageRow{ID: 2, Role: "tool", ToolCallID: "call-1",
		Content: json.RawMessage(`{"output":"a.go","exit_code":0}`)}
	var all []core.Event
	for _, m := range []messageRow{call, result} {
		all = append(all, eventsOf(m)...)
	}
	got := adapter.FoldToolResults(all)
	if len(got) != 1 {
		t.Fatalf("events = %d, want the result folded into its call: %+v", len(got), got)
	}
	if got[0].Tool != "terminal" || got[0].Output == "" {
		t.Errorf("folded row = tool %q output %q", got[0].Tool, got[0].Output)
	}
}

// TestAToolCallIsNamedByWhatItTouched: a service tool whose arguments name
// nothing a path list covers (cronjob's `action`, execute_code's `code`) still
// gets a readable title instead of its raw JSON.
func TestAToolCallIsNamedByWhatItTouched(t *testing.T) {
	for _, tc := range []struct {
		name string
		args string
		want string
	}{
		{"command", `{"command":"ls -la"}`, "ls -la"},
		{"action", `{"action":"list"}`, "list"},
		{"code", `{"code":"print(1)"}`, "print(1)"},
		{"question", `{"question":"where to?"}`, "where to?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := messageRow{ID: 1, Role: "assistant", ToolCalls: json.RawMessage(
				`[{"id":"c1","type":"function","function":{"name":"t","arguments":` + strconv.Quote(tc.args) + `}}]`)}
			evs := eventsOf(row)
			if len(evs) == 0 {
				t.Fatal("no events")
			}
			if evs[0].Title != tc.want {
				t.Errorf("title = %q, want %q", evs[0].Title, tc.want)
			}
		})
	}
}
