package hermes

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// restServer answers the endpoints roost reads, and can be told to fail.
func restServer(t *testing.T, h http.HandlerFunc) *testServer {
	t.Helper()
	return newTestServer(t, h)
}

func restClient(srv *testServer) *REST {
	return NewREST(Config{URL: srv.URL, Token: "secret"})
}

// TestHealthIsPublic: /api/health needs no token, which is what makes it the
// right probe for "is the service up" as opposed to "is my token right".
func TestHealthIsPublic(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("X-Hermes-Session-Token"); got != "secret" {
			t.Errorf("token header = %q, want it sent anyway (harmless, and it keeps one code path)", got)
		}
		_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
	})
	h, err := restClient(srv).Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if !h.OK || h.Version != "0.23.1" || !h.AuthRequired {
		t.Errorf("health = %+v, want ok/0.23.1/auth_required", h)
	}
}

// TestSessionsQuery: roost asks for the ordering and the background filter it
// documents, instead of relying on the endpoint's defaults (limit 20, order
// created).
func TestSessionsQuery(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order") != "recent" {
			t.Errorf("order = %q, want recent (newest activity first)", q.Get("order"))
		}
		if q.Get("archived") != "exclude" {
			t.Errorf("archived = %q, want exclude", q.Get("archived"))
		}
		if q.Get("exclude_sources") != "cron,subagent" {
			t.Errorf("exclude_sources = %q, want cron,subagent", q.Get("exclude_sources"))
		}
		if q.Get("limit") != "5" {
			t.Errorf("limit = %q, want 5", q.Get("limit"))
		}
		_, _ = w.Write([]byte(`{"sessions":[{"id":"s1","title":"t","source":"gui","cwd":"/tmp",
			"profile_name":"default","message_count":3,"tool_call_count":1,
			"started_at":1794627109.05,"last_activity_at":1794651903.33,
			"estimated_cost_usd":0.12,"git_branch":"main","archived":false,"hidden":0,
			"is_active":true}],"total":7,"limit":5,"offset":0}`))
	})
	rows, err := restClient(srv).Sessions(context.Background(), 5, []string{"cron", "subagent"})
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "s1" || rows[0].MessageCount != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].LastActivity == nil || *rows[0].LastActivity != 1794651903.33 {
		t.Errorf("last_activity_at = %v", rows[0].LastActivity)
	}
	if rows[0].GitBranch == nil || *rows[0].GitBranch != "main" {
		t.Errorf("git_branch = %v", rows[0].GitBranch)
	}
}

// TestSessionsPageTotal: the page is capped, the total is not — that is what
// `roostd connect` reports.
func TestSessionsPageTotal(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sessions":[],"total":194}`))
	})
	rows, total, err := restClient(srv).SessionsPage(context.Background(), 1, nil)
	if err != nil {
		t.Fatalf("SessionsPage: %v", err)
	}
	if len(rows) != 0 || total != 194 {
		t.Errorf("rows=%d total=%d, want 0 and 194", len(rows), total)
	}
}

// TestUnauthorized: a 401 is its own answer ("your token is wrong"), not a
// generic failure, because the user's next step is different.
func TestUnauthorized(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"invalid session token"}`))
	})
	_, err := restClient(srv).Sessions(context.Background(), 1, nil)
	if err == nil {
		t.Fatal("Sessions succeeded against a 401")
	}
	if !IsUnauthorized(err) {
		t.Errorf("err = %v, want IsUnauthorized", err)
	}
	if IsUnreachable(err) {
		t.Error("a 401 is not an unreachable service")
	}
	for _, want := range []string{"HTTP 401", "invalid session token"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

// TestNotFound: an unknown session is 404 and must be recognizable, so the hub
// can answer 404 instead of 502.
func TestNotFound(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"Session not found"}`))
	})
	_, err := restClient(srv).Messages(context.Background(), "nope", 0, 0)
	if !IsNotFound(err) {
		t.Fatalf("err = %v, want IsNotFound", err)
	}
	if !strings.Contains(err.Error(), "GET /api/sessions/nope/messages") {
		t.Errorf("error %q does not name the request", err)
	}
}

// TestServerErrorKeepsBody: a 500 must carry the status and the beginning of the
// body. "HTTP 500" alone has never helped anyone debug anything.
func TestServerErrorKeepsBody(t *testing.T) {
	long := strings.Repeat("z", 900)
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"detail":"Internal server error","trace":"` + long + `"}`))
	})
	_, err := restClient(srv).Sessions(context.Background(), 1, nil)
	if err == nil {
		t.Fatal("Sessions succeeded against a 500")
	}
	var he *HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("err = %T, want *HTTPError", err)
	}
	if he.Status != 500 {
		t.Errorf("status = %d, want 500", he.Status)
	}
	if !strings.Contains(err.Error(), "Internal server error") {
		t.Errorf("error %q lost the service's detail", err)
	}
	// The body prefix is bounded: an error message is not a log dump.
	if len([]rune(he.Body)) > 301 {
		t.Errorf("body prefix = %d runes, want <= 300 (+1 for the ellipsis)", len([]rune(he.Body)))
	}
}

// TestTimeout: a service that never answers is reported as a timeout, not as a
// hang. The bound is the client's, so a slow Hermes cannot wedge a hub.
func TestTimeout(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	c := restClient(srv)
	c.SetTimeout(80 * time.Millisecond)
	start := time.Now()
	_, err := c.Sessions(context.Background(), 1, nil)
	if err == nil {
		t.Fatal("Sessions succeeded against a stalled server")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("took %s, want the client's 80ms bound", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

// TestUnreachable: nothing is listening. That is the case the hint exists for.
func TestUnreachable(t *testing.T) {
	srv := restServer(t, func(http.ResponseWriter, *http.Request) {})
	cfg := Config{URL: srv.URL, Token: "secret"}
	srv.Close()

	_, err := NewREST(cfg).Health(context.Background())
	if err == nil {
		t.Fatal("Health succeeded against a closed port")
	}
	if !IsUnreachable(err) {
		t.Fatalf("err = %v, want IsUnreachable", err)
	}
	if !strings.Contains(err.Error(), cfg.URL) {
		t.Errorf("error %q does not name the endpoint", err)
	}
}

// TestSearchDecodesHits: the search row is wide and mostly unused; the three
// fields a result renders must survive the decode.
func TestSearchDecodesHits(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "roost" {
			t.Errorf("q = %q, want roost", r.URL.Query().Get("q"))
		}
		_, _ = w.Write([]byte(`{"results":[{"session_id":"s1","id":"s1","snippet":"…roost…",
			"role":"tool","source":"feishu","session_started":1794627109.05,
			"last_active":1794651903.33}]}`))
	})
	hits, err := restClient(srv).Search(context.Background(), "roost", 3)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].SessionID != "s1" || hits[0].Role != "tool" {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Snippet != "…roost…" {
		t.Errorf("snippet = %q", hits[0].Snippet)
	}
	if hits[0].LastActive == nil || *hits[0].LastActive != 1794651903.33 {
		t.Errorf("last_active = %v", hits[0].LastActive)
	}
}
