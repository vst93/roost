package hub

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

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
		// Every flag is false because there is no adapter to ask, not because
		// the agent cannot do these things. A client must read Error first.
		if got.Send || got.Watch || got.Approvals || got.Interrupt || got.Search {
			t.Fatalf("capabilities = send:%v watch:%v approvals:%v interrupt:%v search:%v, want all false next to an error",
				got.Send, got.Watch, got.Approvals, got.Interrupt, got.Search)
		}
		if got.Expand != nil {
			t.Fatalf("expand = %v, want the key absent: no adapter was ever opened to be asked", *got.Expand)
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
