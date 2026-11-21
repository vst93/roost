package herdr

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
)

// The write half of the terminal view. These tests are about the gates, not
// about herdr: an adapter that types into the wrong pane is the one failure this
// path must not have, so every refusal is asserted before anything else, and the
// one happy path asserts the exact frame that reaches the runtime.

// keysHarness answers agent.list with one pane in `paneWorkspace`, then
// pane.send_input, then the read-back.
func keysHarness(t *testing.T, paneWorkspace string) *fakeSocket {
	t.Helper()
	return startFakeSocket(t, func(method string, params json.RawMessage) socketReply {
		switch method {
		case "agent.list":
			var env listEnvelope
			_ = json.Unmarshal([]byte(listJSON(agentJSONInWorkspace(paneWorkspace, "pi", "blocked",
				"wPR:p1"))), &env)
			return socketReply{Result: listResult{Agents: env.Result.Agents, Type: "agent_list"}}
		case "pane.send_input":
			return socketReply{Result: map[string]any{"type": "pane_sent"}}
		case "agent.read":
			return socketReply{Result: map[string]any{
				"type": "pane_read",
				"read": map[string]any{"text": "Continue? [y/N] y\nHERDR-KEYS-OK\n"},
			}}
		}
		return socketReply{Code: "invalid_request", Message: "unexpected " + method}
	})
}

func TestKeysTypesIntoTheProbePane(t *testing.T) {
	srv := keysHarness(t, "wPROBE")
	a, calls := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	res, err := a.Keys(context.Background(), agent.KeysRequest{
		SessionID: "wPR:p1",
		Text:      "y",
		Keys:      []string{"enter"},
	})
	if err != nil {
		t.Fatalf("Keys: %v", err)
	}
	if res.SessionID != "wPR:p1" {
		t.Fatalf("result session = %q", res.SessionID)
	}
	if res.Text != "y" || len(res.Keys) != 1 || res.Keys[0] != "enter" {
		t.Fatalf("echo = %+v", res)
	}
	// The effect: the screen after the keys, read back in the same call so a
	// client does not have to ask twice and render the frame in between.
	if !strings.Contains(res.Screen.Text, "HERDR-KEYS-OK") {
		t.Fatalf("screen = %q", res.Screen.Text)
	}
	if res.Screen.Lines != screenLines {
		t.Fatalf("screen lines = %d, want %d", res.Screen.Lines, screenLines)
	}
	// No completeness claim: herdr's TUI read has no partial/full distinction,
	// and inventing one would be the runtime saying something it never said.
	if res.Screen.Complete != nil {
		t.Fatalf("screen complete = %v, want nil (herdr does not say)", *res.Screen.Complete)
	}

	// The frame: one call carrying both halves, and no CLI invocation (the CLI
	// path would type into whatever pane it was handed).
	var frame string
	for _, f := range srv.seen() {
		if strings.Contains(f, `"pane.send_input"`) {
			frame = f
		}
	}
	if frame == "" {
		t.Fatalf("no pane.send_input frame: %v", srv.seen())
	}
	var req struct {
		Params struct {
			PaneID string   `json:"pane_id"`
			Text   string   `json:"text"`
			Keys   []string `json:"keys"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(frame), &req); err != nil {
		t.Fatalf("frame: %v\n%s", err, frame)
	}
	if req.Params.PaneID != "wPR:p1" || req.Params.Text != "y" ||
		len(req.Params.Keys) != 1 || req.Params.Keys[0] != "enter" {
		t.Fatalf("send_input params = %+v", req.Params)
	}
	if raw, err := os.ReadFile(calls); err == nil {
		t.Fatalf("the CLI ran even though the socket worked:\n%s", raw)
	}
}

// TestKeysRefusesPaneOutsideTheProbeWorkspace is the D0 rule 6 test: the pane is
// the user's live terminal, and the runtime's own workspace answer is what
// decides, not the shape of the id.
func TestKeysRefusesPaneOutsideTheProbeWorkspace(t *testing.T) {
	srv := keysHarness(t, "w3S") // the user's workspace on this machine
	a, calls := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	_, err := a.Keys(context.Background(), agent.KeysRequest{SessionID: "wPR:p1", Keys: []string{"enter"}})
	if err == nil {
		t.Fatal("Keys: want a refusal for a pane outside the probe workspace, got nil")
	}
	if !strings.Contains(err.Error(), "refusing to type") || !strings.Contains(err.Error(), "w3S") {
		t.Fatalf("refusal = %v", err)
	}
	// Refused before any keystroke: no send frame, and the CLI never ran.
	for _, f := range srv.seen() {
		if strings.Contains(f, `"pane.send_input"`) {
			t.Fatalf("a keystroke reached the runtime anyway: %s", f)
		}
	}
	if raw, err := os.ReadFile(calls); err == nil {
		t.Fatalf("the CLI ran: %s", raw)
	}
}

// TestKeysRefusesWithoutAProbeWorkspace: no named workspace means no I/O at all.
// The refusal has to say what to pass, because "nothing happened" is otherwise
// indistinguishable from a broken channel.
func TestKeysRefusesWithoutAProbeWorkspace(t *testing.T) {
	srv := keysHarness(t, "wPROBE")
	a, _ := newSocketAdapter(t, srv)

	_, err := a.Keys(context.Background(), agent.KeysRequest{SessionID: "wPR:p1", Text: "y", Keys: []string{"enter"}})
	if err == nil {
		t.Fatal("Keys: want a refusal without a probe workspace, got nil")
	}
	if !strings.Contains(err.Error(), "--probe-workspace") {
		t.Fatalf("refusal = %v", err)
	}
	if got := srv.methods(t); len(got) != 0 {
		t.Fatalf("a call was made without a gate: %v", got)
	}
}

// TestKeysRefusesWhatTheRuntimeWouldTakeSilently covers the input that would
// otherwise become a keystroke nobody typed: an empty call, a control character
// riding in as text, and a key name this path does not send.
func TestKeysRefusesWhatTheRuntimeWouldTakeSilently(t *testing.T) {
	srv := keysHarness(t, "wPROBE")
	a, _ := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	cases := []struct {
		name string
		req  agent.KeysRequest
		want string
	}{
		{"empty", agent.KeysRequest{SessionID: "wPR:p1"}, "nothing to send"},
		{"blank text", agent.KeysRequest{SessionID: "wPR:p1", Text: "   "}, "nothing to send"},
		{"no pane", agent.KeysRequest{Keys: []string{"enter"}}, "pane id is required"},
		{"control char", agent.KeysRequest{SessionID: "wPR:p1", Text: "y\x03"}, "control character"},
		{"unknown key", agent.KeysRequest{SessionID: "wPR:p1", Keys: []string{"ctrl+alt+f2"}}, "is not a key this channel sends"},
		{"long text", agent.KeysRequest{SessionID: "wPR:p1", Text: strings.Repeat("x", maxKeysText+1)}, "the limit is"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := a.Keys(context.Background(), c.req)
			if err == nil {
				t.Fatalf("want a refusal, got nil")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refusal = %v, want it to mention %q", err, c.want)
			}
		})
	}
	// Every refusal happened before the socket was asked anything.
	for _, f := range srv.seen() {
		if strings.Contains(f, `"pane.send_input"`) {
			t.Fatalf("refused input was typed anyway: %s", f)
		}
	}
}

// TestKeysUnknownPaneIs404: a pane id nobody has is a session that is not there
// (agent.NoSession → the hub answers 404), not a 502 about a broken agent.
func TestKeysUnknownPaneIs404(t *testing.T) {
	srv := keysHarness(t, "wPROBE")
	a, _ := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	_, err := a.Keys(context.Background(), agent.KeysRequest{SessionID: "wZZ:p9", Keys: []string{"enter"}})
	if err == nil {
		t.Fatal("want a refusal for an unknown pane, got nil")
	}
	var noSession *agent.NoSession
	if !asNoSession(err, &noSession) {
		t.Fatalf("error is %T (%v), want *agent.NoSession", err, err)
	}
}

// asNoSession is errors.As for *agent.NoSession without importing errors in
// every test that asks the question.
func asNoSession(err error, target **agent.NoSession) bool {
	for err != nil {
		if ns, ok := err.(*agent.NoSession); ok {
			*target = ns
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

// TestKeysTextOnlyTypesWithoutSubmitting pins the other half of the contract:
// text without a key is a line typed and not sent. A client that always added
// Enter would submit half-typed input.
func TestKeysTextOnlyTypesWithoutSubmitting(t *testing.T) {
	srv := keysHarness(t, "wPROBE")
	a, _ := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	if _, err := a.Keys(context.Background(), agent.KeysRequest{SessionID: "wPR:p1", Text: "y"}); err != nil {
		t.Fatalf("Keys: %v", err)
	}
	var frame string
	for _, f := range srv.seen() {
		if strings.Contains(f, `"pane.send_input"`) {
			frame = f
		}
	}
	if strings.Contains(frame, `"keys"`) {
		t.Fatalf("text-only call asked for keys: %s", frame)
	}
	if !strings.Contains(frame, `"text":"y"`) {
		t.Fatalf("text-only call did not carry the text: %s", frame)
	}
}
