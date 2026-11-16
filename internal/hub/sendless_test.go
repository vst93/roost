package hub

// M94-S11: a read-only adapter is an agent to observe, not a broken one.
//
// `M90-S7` made /api/v1/agents tri-state so a client could know before pressing;
// that only helps if the bits are true. `send` was computed from "does the
// backend have a Sender", and every adapter has one (the CLI's own `send` calls
// it and prints the refusal), so a hub over claude wrote `send:true` for an
// adapter whose Capabilities() deliberately has no send bit — and the press came
// back `502 upstream_error`, the shape that reads as "the agent is broken"
// (M92-S9's complaint, one endpoint over).
//
// The fix has two halves and this file pins both: the bit says false, and the
// endpoints say 501 in the adapter's own terms.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/vst93/roost/internal/proto"
)

// readOnlyServer is a hub whose backend has the two mandatory reads and no
// Sender — what `serve --agent claude` now assembles (internal/cli/serve.go).
func readOnlyServer(t *testing.T) (*Server, *fakeAdapter) {
	t.Helper()
	f := &fakeAdapter{
		sessions:   fixtureSessions(),
		transcript: map[string][]proto.Event{},
	}
	s, err := New(Backend{Sessions: f, Transcript: f}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New refused a read-only backend: %v", err)
	}
	return s, f
}

func TestReadOnlyAgentSaysSendFalse(t *testing.T) {
	s, _ := readOnlyServer(t)
	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)

	var body agentsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(body.Agents) != 1 {
		t.Fatalf("agents = %+v", body.Agents)
	}
	a := body.Agents[0]
	if a.Send == nil {
		t.Fatalf("send bit is absent (%+v): an adapter that opened answers every bit, and false is an answer", a)
	}
	if *a.Send {
		t.Fatalf("send = true for a backend with no sender: a client would offer Send and learn by press")
	}
	// The reads it does have are still true: the fix must not turn the whole
	// row into silence.
	if a.Error != "" {
		t.Fatalf("error = %q, want none: the adapter opened", a.Error)
	}
}

func TestReadOnlyAgentRefusesInItsOwnTerms(t *testing.T) {
	s, f := readOnlyServer(t)

	t.Run("existing session", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/sessions/s1/send", testToken, `{"text":"hello"}`, nil)
		// 501, not 502: nothing upstream failed, this adapter has no turn to run.
		wantStatus(t, rec, http.StatusNotImplemented)
		wantCode(t, rec, CodeUnsupported)
	})

	t.Run("new session", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/sessions", testToken, `{"text":"hello"}`, nil)
		wantStatus(t, rec, http.StatusNotImplemented)
		wantCode(t, rec, CodeUnsupported)
	})

	// And nothing reached a sender: there is none to reach, which is the point.
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sends) != 0 {
		t.Fatalf("a sender was called on a read-only backend: %+v", f.sends)
	}
}
