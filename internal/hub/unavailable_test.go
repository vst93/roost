package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// An agent the operator named but that never opened is not a capability fact:
// the adapter was never asked anything. M84-C18 keeps the hub up for the agents
// that did open, and this test pins what the hub is allowed to say about the
// one that did not — the opener's sentence and nothing else.
func TestAnUnavailableAgentIsExplainedNotInvented(t *testing.T) {
	primary := &fakeAdapter{sessions: []proto.Session{{ID: "a"}}}
	cause := errors.New("claude: config directory /nobody/.claude: no such file or directory (Claude Code stores its history there; set $CLAUDE_CONFIG_DIR to point roost elsewhere)")
	s, err := New(Backend{Sessions: primary, Transcript: primary, Sender: primary}, Options{
		Token:       testToken,
		PrimaryName: "hermes",
		Agents:      map[string]Backend{"claude": Unavailable(cause)},
	})
	if err != nil {
		t.Fatalf("hub.New with an unavailable agent: %v", err)
	}

	t.Run("agents lists the reason instead of capabilities", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		var body agentsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("agents body is not JSON: %v (%s)", err, rec.Body.String())
		}
		var got *agentInfo
		for i := range body.Agents {
			if body.Agents[i].Name == "claude" {
				got = &body.Agents[i]
			}
		}
		if got == nil {
			t.Fatalf("agents = %+v, want the named agent listed even though it could not be opened", body.Agents)
		}
		if !strings.Contains(got.Error, "/nobody/.claude") {
			t.Fatalf("error = %q, want the opener's own words about the missing directory", got.Error)
		}
		// No adapter was ever opened, so nothing was asked: every capability
		// key is **absent** from the JSON, not written as false (M90-S7). A
		// plain false is a claim — "asked and it cannot" — about an adapter
		// that was never constructed.
		var raw struct {
			Agents []map[string]json.RawMessage `json:"agents"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("agents body is not JSON: %v", err)
		}
		var dead map[string]json.RawMessage
		for _, a := range raw.Agents {
			var name string
			_ = json.Unmarshal(a["name"], &name)
			if name == "claude" {
				dead = a
			}
		}
		if dead == nil {
			t.Fatalf("agents = %s, want the named agent listed even though it could not be opened", rec.Body.String())
		}
		for _, key := range []string{"send", "watch", "approvals", "interrupt", "search", "expand"} {
			if v, ok := dead[key]; ok {
				t.Errorf("the unavailable agent wrote %q = %s, want the key absent: no adapter was opened to be asked", key, v)
			}
		}
		if got.Send != nil || got.Watch != nil || got.Approvals != nil || got.Interrupt != nil || got.Search != nil {
			t.Fatalf("capabilities = send:%v watch:%v approvals:%v interrupt:%v search:%v, want all nil next to an error",
				got.Send, got.Watch, got.Approvals, got.Interrupt, got.Search)
		}
	})

	t.Run("every endpoint answers 503 in the opener's words", func(t *testing.T) {
		cases := []struct {
			method string
			target string
			body   string
		}{
			{http.MethodGet, "/api/v1/agents/claude/sessions", ""},
			{http.MethodGet, "/api/v1/agents/claude/sessions/s1/transcript", ""},
			{http.MethodPost, "/api/v1/agents/claude/sessions", `{"text":"hi"}`},
			{http.MethodPost, "/api/v1/agents/claude/sessions/s1/send", `{"text":"hi"}`},
			// Search, approvals, interrupt and events key off an optional
			// interface: without the guard they say "this adapter cannot do
			// that" (501), or answer 200 with a heartbeat that looks like a
			// healthy feed. Neither is true of an agent that never opened
			// (M85-S6).
			{http.MethodGet, "/api/v1/agents/claude/search?q=hello", ""},
			{http.MethodGet, "/api/v1/agents/claude/approvals", ""},
			{http.MethodPost, "/api/v1/agents/claude/approvals/srq-1", `{"choice":"once"}`},
			{http.MethodPost, "/api/v1/agents/claude/sessions/s1/interrupt", ""},
		}
		for _, c := range cases {
			rec := request(t, s, c.method, c.target, testToken, c.body, nil)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s: status = %d, want 503 (body: %s)", c.method, c.target, rec.Code, rec.Body.String())
			}
			wantCode(t, rec, CodeUnavailable)
			env := decode[errorEnvelope](t, rec)
			if !strings.Contains(env.Error.Message, "no such file or directory") {
				t.Fatalf("%s %s: message = %q, want the opener's own sentence", c.method, c.target, env.Error.Message)
			}
		}
	})

	t.Run("a dead agent has no stream to open", func(t *testing.T) {
		// The events handler is the one that would lie without the guard: 200
		// plus ": ping" is exactly what a healthy feed looks like, so a client
		// would sit on it forever. Over a real socket: Do returns as soon as the
		// status line and headers are flushed, which is also why this cannot
		// hang when the guard is gone.
		srv := httptest.NewServer(s)
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/agents/claude/events?token="+testToken, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("events: %v — a dead agent's stream must answer, not hang", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("events status = %d, want 503 (a 200 heartbeat is a healthy feed, and this agent never opened)", resp.StatusCode)
		}
		var env errorEnvelope
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("events body is not the error envelope: %v", err)
		}
		if env.Error.Code != CodeUnavailable || !strings.Contains(env.Error.Message, "no such file or directory") {
			t.Fatalf("events body = %+v, want %s with the opener's sentence", env.Error, CodeUnavailable)
		}
	})

	t.Run("an opened adapter still answers for itself", func(t *testing.T) {
		// The guard must not turn every 501 into a 503: this primary has no
		// Searcher, so search is genuinely unsupported and still says so.
		rec := request(t, s, http.MethodGet, "/api/v1/search?q=hello", testToken, "", nil)
		wantStatus(t, rec, http.StatusNotImplemented)
		wantCode(t, rec, CodeUnsupported)
	})

	t.Run("the agents that did open are unaffected", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if ids := sessionIDs(t, rec); len(ids) != 1 || ids[0] != "a" {
			t.Fatalf("bare /sessions = %v, want [a]", ids)
		}
	})

	t.Run("a hub with everything unavailable still refuses the primary", func(t *testing.T) {
		// The primary answers the bare paths; silently mounting another agent
		// there would answer old clients with a name they never asked for.
		if _, err := New(Unavailable(errors.New("hermes: boom")), Options{Token: testToken, PrimaryName: "hermes"}); err != nil {
			t.Fatalf("New with an unavailable primary: %v (the backend's shape is still valid; refusing belongs to the opener)", err)
		}
	})
}
