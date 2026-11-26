package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
		if r.URL.Query().Get("order") != "oldest" {
			t.Errorf("order = %q, want oldest", r.URL.Query().Get("order"))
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
	a := New(Config{BaseURL: "http://127.0.0.1:1", SourceID: "s"})
	content := "[IMPORTANT: You are running as a scheduled cron job. DELIVERY: your final response will be sent.]"
	row := messageRow{ID: 1, Role: "user", Content: &content, Timestamp: 1700000000}
	evs := a.eventsOf(row)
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
	a := New(Config{BaseURL: "http://127.0.0.1:1", SourceID: "s"})
	content := "[URGENT] the build is red on main"
	row := messageRow{ID: 1, Role: "user", Content: &content, Timestamp: 1700000000}
	evs := a.eventsOf(row)
	if len(evs) != 1 || evs[0].Role != core.RoleUser {
		t.Fatalf("a person's message was dropped: %+v", evs)
	}
}

// TestSessionMetaRowIsSkipped keeps a bookkeeping row out of the transcript.
func TestSessionMetaRowIsSkipped(t *testing.T) {
	a := New(Config{BaseURL: "http://127.0.0.1:1", SourceID: "s"})
	empty := ""
	row := messageRow{ID: 1, Role: "session_meta", Content: &empty, Timestamp: 1700000000}
	if evs := a.eventsOf(row); len(evs) != 0 {
		t.Errorf("a session_meta row became %d events", len(evs))
	}
}
