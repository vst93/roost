package herdrcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	core "github.com/vst93/roost/internal/herdrcore"
	"github.com/vst93/roost/internal/herdrcore/hctest"
	"github.com/vst93/roost/internal/proto"
)

// newSendCore is a stand-in core that knows one probe terminal (labelled with
// the workspace) and one terminal that belongs to the user (no label). Its
// answers are the shapes measured on hc 0.1.21 (docs/M151-C3.md §2).
func newSendCore(t *testing.T, override func(method string, params json.RawMessage) (any, *hctest.Error, bool)) (*Adapter, *hctest.Core, *[]string) {
	t.Helper()
	calls := &[]string{}
	c := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		*calls = append(*calls, method)
		if override != nil {
			if res, rerr, ok := override(method, params); ok {
				return res, rerr
			}
		}
		switch method {
		case "terminal.get":
			var p struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(params, &p)
			switch p.Terminal {
			case "t1":
				return map[string]any{
					"address": "t1", "name": "probe", "state": "live",
					"labels": map[string]string{WorkspaceLabel: "ws-probe"},
				}, nil
			case "t2":
				return map[string]any{
					"address": "t2", "name": "mine", "state": "live",
					"labels": map[string]string{},
				}, nil
			case "t9":
				return map[string]any{
					"address": "t9", "name": "gone", "state": "finished",
					"labels": map[string]string{WorkspaceLabel: "ws-probe"},
				}, nil
			}
			return nil, &hctest.Error{Code: -32000, Message: "no terminal \"" + p.Terminal + "\"",
				Kind: "not_found", Hint: "see `hc ls --all`"}
		case "terminal.send":
			var p struct {
				Terminal string `json:"terminal"`
				Text     string `json:"text"`
				Wait     bool   `json:"wait"`
			}
			_ = json.Unmarshal(params, &p)
			started := true
			status := "idle"
			return map[string]any{
				"started": started, "status": status, "turn": 0,
				"wait": map[string]any{
					"terminal": p.Terminal, "ended": true, "reason": "status",
					"status": "done", "turn": 1, "exit_code": nil,
				},
			}, nil
		case "terminal.read":
			var p struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(params, &p)
			return map[string]any{
				"text": "answer: " + p.Terminal + " done\n", "complete": true,
				"how": "history", "why": nil,
			}, nil
		}
		return nil, &hctest.Error{Code: -32601, Message: "unknown method " + method, Kind: "unknown_method"}
	})
	a, err := Open(c.Path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	a.ProbeWorkspace = "ws-probe"
	return a, c, calls
}

// Without --probe-workspace nothing is dialled at all: the refusal has to happen
// before the first byte, or a mistaken invocation has already typed into
// somebody's terminal.
func TestSendRefusesWithoutProbeWorkspace(t *testing.T) {
	a, c, calls := newSendCore(t, nil)
	a.ProbeWorkspace = ""

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t1", Text: "hi"})
	if err == nil {
		t.Fatal("Send: want a refusal, got nil")
	}
	if !strings.Contains(err.Error(), "no probe workspace") {
		t.Fatalf("err = %v, want it to name the missing workspace", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("calls = %v, want no I/O before the refusal", *calls)
	}
	if n := len(c.Frames()); n != 0 {
		t.Fatalf("frames = %d, want 0", n)
	}
}

// A terminal in the user's own workspace is refused even when the caller passed
// a valid probe workspace: the check is on the terminal the core reports, not on
// what the caller claims.
func TestSendRefusesTerminalOutsideProbeWorkspace(t *testing.T) {
	a, _, calls := newSendCore(t, nil)

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t2", Text: "hi"})
	if err == nil {
		t.Fatal("Send: want a refusal, got nil")
	}
	if !strings.Contains(err.Error(), "not the probe workspace") {
		t.Fatalf("err = %v, want it to name the workspace mismatch", err)
	}
	for _, m := range *calls {
		if m == "terminal.send" {
			t.Fatalf("calls = %v, want no terminal.send for a refused target", *calls)
		}
	}
}

// A finished terminal is refused: typing into it would reach nothing, and the
// core would answer a stale turn number.
func TestSendRefusesFinishedTerminal(t *testing.T) {
	a, _, _ := newSendCore(t, nil)

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t9", Text: "hi"})
	if err == nil {
		t.Fatal("Send: want a refusal, got nil")
	}
	if !strings.Contains(err.Error(), "not live") {
		t.Fatalf("err = %v, want it to say the terminal is not live", err)
	}
}

// An unknown terminal is a missing session (hub 404), not a broken core (502).
func TestSendUnknownTerminalIsNoSession(t *testing.T) {
	a, _, _ := newSendCore(t, nil)

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "nope", Text: "hi"})
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("err = %v (%T), want *agent.NoSession", err, err)
	}
}

// The happy path: one prompt into the labelled terminal, three events (what was
// typed, what the program printed, how the turn ended), and the text is marked
// as a screen read.
func TestSendTypesIntoProbeTerminalAndReportsTheTurn(t *testing.T) {
	a, c, calls := newSendCore(t, nil)

	res, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t1", Text: "what is 2+2?"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "t1" || res.SessionFrom != "terminal" {
		t.Fatalf("result = %+v, want t1 via terminal", res)
	}
	if len(res.Events) != 3 {
		t.Fatalf("events = %d (%+v), want 3", len(res.Events), res.Events)
	}
	if res.Events[0].Type != proto.EventUserMessage || res.Events[0].Text != "what is 2+2?" {
		t.Fatalf("event[0] = %+v, want the text that was typed", res.Events[0])
	}
	if res.Events[1].Type != proto.EventAssistantText {
		t.Fatalf("event[1] = %+v, want the screen", res.Events[1])
	}
	if !strings.HasPrefix(res.Events[1].Text, screenPrefix) {
		t.Fatalf("event[1].text = %q, want the %q marker", res.Events[1].Text, screenPrefix)
	}
	if !strings.Contains(res.Events[1].Text, "answer: t1 done") {
		t.Fatalf("event[1].text = %q, want the program's output", res.Events[1].Text)
	}
	if res.Events[2].Type != proto.EventTurnResult || !strings.Contains(res.Events[2].Text, "done") {
		t.Fatalf("event[2] = %+v, want the core's turn verdict", res.Events[2])
	}

	// The wire: the workspace was checked first, then exactly one send, then one
	// read. Order matters — a send before the get would be a send without a check.
	want := []string{"terminal.get", "terminal.send", "terminal.read"}
	if strings.Join(*calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v", *calls, want)
	}
	var sent struct {
		Terminal string  `json:"terminal"`
		Text     string  `json:"text"`
		Wait     bool    `json:"wait"`
		Timeout  float64 `json:"timeout"`
	}
	for _, f := range c.Frames() {
		if strings.Contains(f, "terminal.send") {
			_ = json.Unmarshal([]byte(f), &struct {
				Params *struct {
					Terminal string  `json:"terminal"`
					Text     string  `json:"text"`
					Wait     bool    `json:"wait"`
					Timeout  float64 `json:"timeout"`
				} `json:"params"`
			}{Params: (*struct {
				Terminal string  `json:"terminal"`
				Text     string  `json:"text"`
				Wait     bool    `json:"wait"`
				Timeout  float64 `json:"timeout"`
			})(&sent)})
		}
	}
	if sent.Terminal != "t1" || sent.Text != "what is 2+2?" || !sent.Wait {
		t.Fatalf("sent = %+v, want t1 with the text and wait=true", sent)
	}
	if sent.Timeout <= 0 {
		t.Fatalf("timeout = %v, want the turn bound on the wire", sent.Timeout)
	}
}

// A turn that did not end is not a reply: the text went in, the program is still
// working, and handing back a half-answer as if it were the answer would put
// "still thinking" in a transcript as a finished turn.
func TestSendReportsATurnThatDidNotEnd(t *testing.T) {
	a, _, _ := newSendCore(t, func(method string, params json.RawMessage) (any, *hctest.Error, bool) {
		if method != "terminal.send" {
			return nil, nil, false
		}
		return map[string]any{
			"started": true, "status": "working", "turn": 0,
			"wait": map[string]any{
				"terminal": "t1", "ended": false, "reason": "timeout",
				"status": "working", "turn": 1, "exit_code": nil,
			},
		}, nil, true
	})

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t1", Text: "hi"})
	if err == nil {
		t.Fatal("Send: want an error for a turn that did not end, got nil")
	}
	if !strings.Contains(err.Error(), "did not end") || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("err = %v, want it to say the turn is still running", err)
	}
}

// A program that never started working is reported, not counted as a turn.
func TestSendReportsNotStarted(t *testing.T) {
	a, _, _ := newSendCore(t, func(method string, params json.RawMessage) (any, *hctest.Error, bool) {
		if method != "terminal.send" {
			return nil, nil, false
		}
		return map[string]any{
			"started": false, "status": "idle", "turn": 0,
			"wait": map[string]any{
				"terminal": "t1", "ended": true, "reason": "not_started",
				"status": "idle", "turn": 0, "exit_code": nil,
			},
		}, nil, true
	})

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t1", Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "never started working") {
		t.Fatalf("err = %v, want not_started reported", err)
	}
}

// A program that exited instead of finishing a turn is a different failure, and
// the message carries the exit code.
func TestSendReportsExitInsteadOfTurn(t *testing.T) {
	a, _, _ := newSendCore(t, func(method string, params json.RawMessage) (any, *hctest.Error, bool) {
		if method != "terminal.send" {
			return nil, nil, false
		}
		code := 3
		return map[string]any{
			"started": true, "status": "idle", "turn": 0,
			"wait": map[string]any{
				"terminal": "t1", "ended": true, "reason": "exit",
				"status": nil, "turn": 1, "exit_code": code,
			},
		}, nil, true
	})

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t1", Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "exited (code 3)") {
		t.Fatalf("err = %v, want the exit code", err)
	}
}

// --new is refused: roost does not start programs in a core.
func TestSendRefusesNew(t *testing.T) {
	a, c, _ := newSendCore(t, nil)
	_, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "--new is not supported") {
		t.Fatalf("err = %v, want --new refused", err)
	}
	if len(c.Frames()) != 0 {
		t.Fatalf("frames = %d, want 0", len(c.Frames()))
	}
}

// An unparseable answer is not silently treated as a success.
func TestSendRejectsAnUnreadableAnswer(t *testing.T) {
	a, _, _ := newSendCore(t, func(method string, params json.RawMessage) (any, *hctest.Error, bool) {
		if method == "terminal.send" {
			return "not an object", nil, true
		}
		return nil, nil, false
	})
	if _, err := a.Send(context.Background(), agent.SendRequest{SessionID: "t1", Text: "hi"}); err == nil {
		t.Fatal("Send: want an error for an unreadable answer, got nil")
	}
}

// The transport error keeps the core's own hint underneath the sentence: the
// NoSession message says what was searched, and the core's "see `hc ls --all`"
// stays reachable on the wrapped cause instead of being flattened away.
func TestSendKeepsTheCoreHint(t *testing.T) {
	a, _, _ := newSendCore(t, nil)
	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "nope", Text: "hi"})
	if err == nil {
		t.Fatal("Send: want an error, got nil")
	}
	if !strings.Contains(err.Error(), "no terminal") || !strings.Contains(err.Error(), "hc ls") {
		t.Fatalf("err = %v, want the id and what was searched", err)
	}
	var rpcErr *core.RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %v (%T), want the core's RPC error reachable", err, err)
	}
	if rpcErr.Kind != "not_found" {
		t.Fatalf("kind = %q, want not_found kept", rpcErr.Kind)
	}
	if !strings.Contains(errors.Unwrap(err).Error(), "hc ls --all") {
		t.Fatalf("cause = %v, want the core's own hint kept", errors.Unwrap(err))
	}
}
