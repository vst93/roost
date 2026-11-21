package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// screenAdapter is the terminal half of a backend: it answers Screen and
// records what it was asked. It is a separate value from fakeAdapter because
// the point of the route is that *only* some backends have it — an adapter
// without a terminal must answer 501, and that is a different test.
type screenAdapter struct {
	mu    sync.Mutex
	text  agent.ScreenText
	err   error
	calls []screenCall
}

type screenCall struct {
	ID    string
	Lines int
}

func (s *screenAdapter) Screen(ctx context.Context, id string, lines int) (agent.ScreenText, error) {
	s.mu.Lock()
	s.calls = append(s.calls, screenCall{ID: id, Lines: lines})
	s.mu.Unlock()
	return s.text, s.err
}

// The route answers the runtime's own facts, not just the text: a client that
// shows a caption above the terminal needs to know which party said "complete".
func TestScreenRouteForwardsTheRuntimeAnswer(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1", Agent: "herdr-core"}}}
	sc := &screenAdapter{text: agent.ScreenText{
		Text:  "│ $ cargo test │\n│ ok           │",
		Lines: 200, How: "screen", Complete: boolPtr(false), Why: "working",
	}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: sc}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}

	rec := request(t, s, http.MethodGet, "/api/v1/sessions/t1/screen", testToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got screenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if !strings.Contains(got.Text, "cargo test") {
		t.Fatalf("text lost: %q", got.Text)
	}
	if got.How != "screen" {
		t.Fatalf("how = %q, want %q", got.How, "screen")
	}
	if got.Complete == nil || *got.Complete {
		t.Fatalf("complete = %v, want the adapter's false", got.Complete)
	}
	if got.Why != "working" {
		t.Fatalf("why = %q, want %q", got.Why, "working")
	}
	if got.Lines != 200 {
		t.Fatalf("lines = %d, want 200", got.Lines)
	}
	if len(sc.calls) != 1 || sc.calls[0].ID != "t1" || sc.calls[0].Lines != 0 {
		t.Fatalf("adapter calls = %+v, want one with id t1 and the default lines", sc.calls)
	}
}

// `lines` travels to the adapter, so the caption and the text describe the same
// read. The hub does not read a fixed amount and then claim otherwise.
func TestScreenRoutePassesLines(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	sc := &screenAdapter{text: agent.ScreenText{Text: "x", Lines: 40}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: sc}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodGet, "/api/v1/sessions/t1/screen?lines=40", testToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(sc.calls) != 1 || sc.calls[0].Lines != 40 {
		t.Fatalf("adapter calls = %+v, want lines 40", sc.calls)
	}
	// A bad number is the client's mistake, answered as such and never
	// forwarded as a read of some other size.
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions/t1/screen?lines=-1", testToken, "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("lines=-1 status = %d, want 400", rec.Code)
	}
}

// A backend with no terminal to read answers 501, not an empty screen: "the
// program printed nothing" and "this adapter has no screen" are different
// facts, and an empty 200 would say the first (D0 rule 8).
func TestScreenRouteIs501WithoutATerminal(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	s := newServer(t, f, Options{})
	rec := request(t, s, http.MethodGet, "/api/v1/sessions/t1/screen", testToken, "", nil)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != CodeUnsupported {
		t.Fatalf("code = %q, want %q", body.Error.Code, CodeUnsupported)
	}
}

// A missing terminal is a missing session (404), not a gateway failure: the
// adapter's own NoSession type is what the hub keys on.
func TestScreenRouteUnknownTerminalIs404(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	sc := &screenAdapter{err: &agent.NoSession{Msg: "herdr-core: no terminal \"gone\""}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: sc}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodGet, "/api/v1/sessions/gone/screen", testToken, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "no terminal") {
		t.Fatalf("the adapter's sentence must be forwarded verbatim: %s", rec.Body.String())
	}
}

// A read-only route: POST is refused, so nobody can turn the terminal view into
// a keystroke channel through the hub.
func TestScreenRouteIsReadOnly(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	sc := &screenAdapter{text: agent.ScreenText{Text: "x"}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: sc}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodPost, "/api/v1/sessions/t1/screen", testToken, "{}", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
	if len(sc.calls) != 0 {
		t.Fatalf("a refused method must not reach the adapter, calls = %+v", sc.calls)
	}
}

// /api/v1/agents reports the terminal bit, so a client can decide whether to
// offer the switch at all rather than discovering the 501 by pressing it.
func TestAgentsReportsTheTerminalBit(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	with := &screenAdapter{}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: with}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Agents []struct {
			Terminal *bool `json:"terminal"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Agents) != 1 || got.Agents[0].Terminal == nil || !*got.Agents[0].Terminal {
		t.Fatalf("terminal bit = %+v, want true", got.Agents)
	}

	// The same hub without a Screener says false, not "absent": it asked and the
	// answer is no (the tri-state rule the other bits follow).
	plain := newServer(t, f, Options{})
	rec = request(t, plain, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Agents) != 1 || got.Agents[0].Terminal == nil || *got.Agents[0].Terminal {
		t.Fatalf("terminal bit = %+v, want false", got.Agents)
	}
}

// An unavailable agent carries no capability key at all — including this one.
// The test reads the mounted agent's own object, not the whole body: the primary
// backend in this fixture is a plain fake that was asked and answered false,
// which is a different fact from "nobody got to ask".
func TestUnavailableAgentOmitsTheTerminalBit(t *testing.T) {
	opt := Options{Token: testToken, Agents: map[string]Backend{
		"dead": Unavailable(errors.New("no such directory")),
	}}
	s, err := New(Backend{Sessions: &fakeAdapter{}, Transcript: &fakeAdapter{}}, opt)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var dead map[string]any
	for _, a := range got.Agents {
		if a["name"] == "dead" {
			dead = a
		}
	}
	if dead == nil {
		t.Fatalf("the unavailable agent is not in the list: %s", rec.Body.String())
	}
	if _, ok := dead["terminal"]; ok {
		t.Fatalf("an unavailable agent must not claim a terminal: %v", dead)
	}
	if _, ok := dead["error"]; !ok {
		t.Fatalf("an unavailable agent must carry its opener's sentence: %v", dead)
	}
}

func boolPtr(v bool) *bool { return &v }
