package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// keysAdapter is a backend whose terminal takes keystrokes. It records what the
// route handed it, so the tests can tell "the hub forwarded this" from "the hub
// decided that".
type keysAdapter struct {
	mu    sync.Mutex
	res   *agent.KeysResult
	err   error
	calls []agent.KeysRequest
}

func (k *keysAdapter) Keys(ctx context.Context, req agent.KeysRequest) (*agent.KeysResult, error) {
	k.mu.Lock()
	k.calls = append(k.calls, req)
	k.mu.Unlock()
	if k.err != nil {
		return nil, k.err
	}
	out := *k.res
	out.SessionID = req.SessionID
	return &out, nil
}

func keysServer(t *testing.T, ka *keysAdapter) *Server {
	t.Helper()
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Keyser: ka}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return s
}

// The route carries both halves of one keystroke call and answers with the
// screen afterwards: a client that had to ask again for the screen would render
// the frame between the two, and the two requests could straddle a redraw.
func TestKeysRouteForwardsAndReturnsTheScreen(t *testing.T) {
	ka := &keysAdapter{res: &agent.KeysResult{
		Text: "y", Keys: []string{"enter"},
		Screen: agent.ScreenText{Text: "Continue? [y/N] y\nok\n", Lines: 200},
	}}
	s := keysServer(t, ka)

	rec := request(t, s, http.MethodPost, "/api/v1/sessions/t1/keys", testToken,
		`{"text":"y","keys":["enter"]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got keysResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if got.SessionID != "t1" {
		t.Fatalf("session_id = %q", got.SessionID)
	}
	if got.Text != "y" || len(got.Keys) != 1 || got.Keys[0] != "enter" {
		t.Fatalf("echo = %+v", got)
	}
	if !strings.Contains(got.Screen.Text, "ok") || got.Screen.Lines != 200 {
		t.Fatalf("screen = %+v", got.Screen)
	}
	if len(ka.calls) != 1 {
		t.Fatalf("adapter calls = %d, want 1", len(ka.calls))
	}
	if c := ka.calls[0]; c.SessionID != "t1" || c.Text != "y" || len(c.Keys) != 1 || c.Keys[0] != "enter" {
		t.Fatalf("adapter request = %+v", c)
	}
}

// An empty call is the client's mistake, and it never reaches the adapter: the
// runtime would take "press nothing" as a no-op and a person would read the 200
// as "it typed".
func TestKeysRouteRefusesAnEmptyCall(t *testing.T) {
	ka := &keysAdapter{res: &agent.KeysResult{}}
	s := keysServer(t, ka)

	for _, body := range []string{`{}`, `{"text":""}`, `{"keys":[]}`} {
		rec := request(t, s, http.MethodPost, "/api/v1/sessions/t1/keys", testToken, body, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s → status = %d, want 400", body, rec.Code)
		}
	}
	if len(ka.calls) != 0 {
		t.Fatalf("an empty call reached the adapter: %+v", ka.calls)
	}
}

// A backend with no key path answers 501 rather than an OK nobody honoured.
func TestKeysRouteIs501WithoutAKeyPath(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	s := newServer(t, f, Options{})
	rec := request(t, s, http.MethodPost, "/api/v1/sessions/t1/keys", testToken, `{"keys":["enter"]}`, nil)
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

// Typing into a pane that is gone is 404, and the adapter's own sentence is
// forwarded: the person needs to know which pane, not that "the agent failed".
func TestKeysRouteUnknownPaneIs404(t *testing.T) {
	ka := &keysAdapter{err: &agent.NoSession{Msg: `herdr: unknown session "gone"`}}
	s := keysServer(t, ka)
	rec := request(t, s, http.MethodPost, "/api/v1/sessions/gone/keys", testToken, `{"keys":["enter"]}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "unknown session") {
		t.Fatalf("the adapter's sentence must be forwarded verbatim: %s", rec.Body.String())
	}
}

// The route is a write: GET is refused, so the surface cannot be read as if it
// returned anything on its own.
func TestKeysRouteIsWriteOnly(t *testing.T) {
	ka := &keysAdapter{res: &agent.KeysResult{}}
	s := keysServer(t, ka)
	rec := request(t, s, http.MethodGet, "/api/v1/sessions/t1/keys", testToken, "", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}
	if len(ka.calls) != 0 {
		t.Fatalf("a refused method reached the adapter: %+v", ka.calls)
	}
}

// /api/v1/agents reports the keys bit next to the terminal bit, because a client
// decides whether to draw an input line from these two answers and must not
// infer one from the other.
func TestAgentsReportsTheKeysBit(t *testing.T) {
	f := &fakeAdapter{sessions: []proto.Session{{ID: "t1"}}}
	ka := &keysAdapter{res: &agent.KeysResult{}}
	sc := &screenAdapter{text: agent.ScreenText{Text: "x"}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: sc, Keyser: ka}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	var got struct {
		Agents []struct {
			Terminal *bool `json:"terminal"`
			Keys     *bool `json:"keys"`
		} `json:"agents"`
	}
	rec := request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Agents) != 1 || got.Agents[0].Keys == nil || !*got.Agents[0].Keys {
		t.Fatalf("keys bit = %+v, want true", got.Agents)
	}

	// A terminal to read with no keys to send is a real combination (a screen a
	// runtime shows but refuses to type into), and the hub must say so.
	only := &screenAdapter{text: agent.ScreenText{Text: "x"}}
	s, err = New(Backend{Sessions: f, Transcript: f, Sender: f, Screener: only}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec = request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Agents[0].Keys == nil || *got.Agents[0].Keys {
		t.Fatalf("keys bit = %+v without a key path, want false", got.Agents)
	}
	if got.Agents[0].Terminal == nil || !*got.Agents[0].Terminal {
		t.Fatalf("terminal bit = %+v, want true (the screen still exists)", got.Agents)
	}
}
