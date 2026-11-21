package herdrcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// Send is milestone C3: type a prompt into one herdr-core terminal and report
// the turn it started.
//
// It is the core's twin of the TUI adapter's Send (internal/agent/herdr/send.go),
// and it is gated the same way for the same reason: a core terminal is a live
// program a person is using. roost types only into a terminal it can prove
// belongs to a probe workspace, never into "the first one that answered".
//
//  1. ProbeWorkspace must be set (CLI: --probe-workspace). Empty means no I/O at
//     all, only an error that says why.
//  2. The target terminal's labels, as the core reports them, must carry that
//     workspace. herdr-core has no workspace object — a terminal has `labels`
//     (a free-form map, `hc run --label k=v`), and that map is the only
//     workspace-ish fact the core knows. So roost defines the key: a terminal
//     whose `roost-workspace` label equals the probe workspace is a test
//     terminal; anything else is the user's and is refused. A terminal with no
//     labels at all is refused too — "it did not say it is mine" is not consent.
//  3. The check is made against the core's own `terminal.get` answer, not against
//     the session list a client happens to hold (which may be stale).
//  4. The call is never retried: a retried prompt types the text twice.
//
// The result's text is the screen after the turn, marked "[terminal] " like the
// read side: the core keeps no message log, so what the program printed is the
// answer, and it says so.

// WorkspaceLabel is the terminal label that names the workspace a terminal
// belongs to. It is roost's own key, not herdr's: the core has no workspace
// concept, so the only honest way to gate a write is a label the caller had to
// put there when the terminal was created.
const WorkspaceLabel = "roost-workspace"

// DefaultPromptTimeout bounds one turn when the request names none. Same figure
// as the TUI adapter: a long agent turn is normal, an hour is not.
const DefaultPromptTimeout = 5 * time.Minute

// screenLines is how much screen + history the answer reads back.
const screenLines = 200

// sendParams is `terminal.send` on hc 0.1.21 (`hc schema`):
//
//	{"terminal":"t7","text":"…","wait":true,"timeout":120,"force":false,"if":null}
//
// `wait` makes the core hold the call until the turn this send started ends, and
// answer with how it ended — which is the only way to tell "the text went in"
// from "the turn finished" without polling.
type sendParams struct {
	Terminal string  `json:"terminal"`
	Text     string  `json:"text"`
	Wait     bool    `json:"wait,omitempty"`
	Timeout  float64 `json:"timeout,omitempty"`
}

// sendResult is the core's SendResult:
//
//	{"started":true,"status":"idle","turn":0,
//	 "wait":{"terminal":"t7","ended":true,"reason":"status","status":"done","turn":1,…}}
type sendResult struct {
	Started *bool       `json:"started"`
	Status  *string     `json:"status"`
	Turn    int64       `json:"turn"`
	Wait    *waitResult `json:"wait"`
}

// waitResult is how the turn ended (the core's own words).
type waitResult struct {
	Terminal string  `json:"terminal"`
	Ended    bool    `json:"ended"`
	Reason   string  `json:"reason"`
	Status   *string `json:"status"`
	Turn     int64   `json:"turn"`
	ExitCode *int    `json:"exit_code"`
}

// Send implements agent.Sender for herdr-core.
func (a *Adapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	if err := a.validateSend(req); err != nil {
		return nil, err
	}
	probe := strings.TrimSpace(a.ProbeWorkspace)
	if probe == "" {
		return nil, errors.New("herdr-core: refusing to send: no probe workspace was named. " +
			"roost only types into a terminal labelled `" + WorkspaceLabel + "=<workspace>` " +
			"(pass --probe-workspace <workspace>); a terminal you are working in is never a target")
	}

	// The workspace is checked against the core's own answer, at send time: a
	// list a client is holding can be minutes old, and the terminal could have
	// been relabelled (or replaced) since.
	var got struct {
		Address string            `json:"address"`
		Name    *string           `json:"name"`
		State   string            `json:"state"`
		Labels  map[string]string `json:"labels"`
	}
	if err := a.call(ctx, "terminal.get", map[string]any{"terminal": req.SessionID}, &got); err != nil {
		if KindOf(err) == "not_found" {
			return nil, &agent.NoSession{
				Msg: fmt.Sprintf("herdr-core: no terminal %q (the core knows the terminals `hc ls` shows)", req.SessionID),
				Err: err,
			}
		}
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(got.State), "live") {
		return nil, fmt.Errorf("herdr-core: refusing to send to %q: it is not live (%s). "+
			"Send to the terminal a program is running in, not to a finished one",
			req.SessionID, stateWord(got.State))
	}
	if err := workspaceRefusal("send to", req.SessionID, got.Labels, probe); err != nil {
		return nil, err
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultPromptTimeout
	}
	// The core owns the wait; the client deadline is slightly longer so the
	// core's own answer is what the caller reads, not a local deadline.
	callCtx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
	defer cancel()

	started := time.Now()
	var res sendResult
	if err := a.call(callCtx, "terminal.send", sendParams{
		Terminal: req.SessionID,
		Text:     req.Text,
		Wait:     true,
		Timeout:  timeout.Seconds(),
	}, &res); err != nil {
		return nil, fmt.Errorf("herdr-core: terminal.send %s: %w", req.SessionID, err)
	}
	if err := checkTurn(res); err != nil {
		return nil, err
	}
	elapsed := time.Since(started)

	// The answer: the core keeps no log, so it is the screen after the turn.
	screen, readErr := a.readScreen(callCtx, req.SessionID)
	out := &agent.SendResult{
		SessionID:   req.SessionID,
		SessionFrom: "terminal",
		Duration:    elapsed,
		Text:        screen,
	}
	seq := 0
	next := func() int { seq++; return seq }
	emit := func(ev proto.SendEvent) error {
		out.Events = append(out.Events, ev)
		if req.OnEvent != nil {
			return req.OnEvent(ev)
		}
		return nil
	}
	if err := emit(proto.SendEvent{
		Seq:       next(),
		Type:      proto.EventUserMessage,
		Frame:     "terminal.send",
		SessionID: req.SessionID,
		Text:      req.Text,
		Timestamp: started,
	}); err != nil {
		return out, err
	}
	if readErr == nil && strings.TrimSpace(screen) != "" {
		if err := emit(proto.SendEvent{
			Seq:       next(),
			Type:      proto.EventAssistantText,
			Frame:     "terminal.read",
			SessionID: req.SessionID,
			Text:      screenPrefix + screen,
			Timestamp: time.Now(),
		}); err != nil {
			return out, err
		}
	}
	// The turn frame carries the core's own verdict (ended / reason / status /
	// turn), so a client can show what actually happened without a second call.
	raw, _ := json.Marshal(res)
	if err := emit(proto.SendEvent{
		Seq:        next(),
		Type:       proto.EventTurnResult,
		Frame:      "terminal.send",
		SessionID:  req.SessionID,
		Text:       truncate(string(raw), 2000),
		DurationMS: elapsed.Milliseconds(),
		Timestamp:  time.Now(),
	}); err != nil {
		return out, err
	}
	return out, nil
}

// checkTurn fails when the core's answer proves no turn ran.
//
// `wait.ended=false` with `reason=timeout` is the check-in case: the text went
// in and the turn is still running. That is not a failure of the send, but it is
// not a finished turn either, and reporting it as one would put a half-answer in
// a client's transcript as if it were the reply.
func checkTurn(res sendResult) error {
	if res.Wait == nil {
		return nil // the core was not asked to wait; the read below is the answer
	}
	if !res.Wait.Ended {
		return fmt.Errorf("herdr-core: the text was typed into %q but the turn did not end "+
			"(%s): it is still running. Read the terminal again in a moment instead of resending",
			res.Wait.Terminal, orWord(res.Wait.Reason, "no reason given"))
	}
	switch strings.ToLower(strings.TrimSpace(res.Wait.Reason)) {
	case "", "status", "output":
		return nil
	case "exit":
		return fmt.Errorf("herdr-core: the program in %q exited (code %s) instead of finishing a turn",
			res.Wait.Terminal, codeWord(res.Wait.ExitCode))
	case "not_started":
		return fmt.Errorf("herdr-core: the text was typed into %q but the program never started working "+
			"(not_started): check the terminal before resending", res.Wait.Terminal)
	default:
		return nil
	}
}

// workspaceRefusal is the write gate, in one place so the two writes that exist
// (Send, C3; Interrupt, C6) cannot drift apart: a terminal may be written to only
// when its `roost-workspace` label says exactly the probe workspace. Anything
// else — a different workspace, no label at all — is the user's terminal, and
// roost never types into (or sends keys to) a terminal it cannot prove is a
// probe terminal (docs/PRINCIPLES.md rule 6).
//
// verb is the phrase that goes in the sentence ("send to", "interrupt"), so the
// person reading the refusal is told which write was stopped.
func workspaceRefusal(verb, id string, labels map[string]string, probe string) error {
	ws := strings.TrimSpace(labels[WorkspaceLabel])
	if ws == probe {
		return nil
	}
	said := "no `" + WorkspaceLabel + "` label"
	if ws != "" {
		said = fmt.Sprintf("%s=%q", WorkspaceLabel, ws)
	}
	return fmt.Errorf("herdr-core: refusing to %s terminal %q: it is in %s, not the probe workspace %q. "+
		"roost never types into a terminal you are working in (docs/PRINCIPLES.md rule 6)",
		verb, id, said, probe)
}

func stateWord(s string) string {
	if strings.TrimSpace(s) == "" {
		return "state unknown"
	}
	return s
}

func orWord(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func codeWord(code *int) string {
	if code == nil {
		return "unknown"
	}
	return fmt.Sprintf("%d", *code)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// validateSend enforces the CLI contract at the adapter boundary.
func (a *Adapter) validateSend(req agent.SendRequest) error {
	switch {
	case req.New && req.SessionID != "":
		return errors.New("herdr-core: --id and --new are mutually exclusive")
	case req.New:
		return errors.New("herdr-core: --new is not supported: roost does not start programs in a core " +
			"(that would create a terminal in your workspace); start it yourself and send to it")
	case req.SessionID == "":
		return errors.New("herdr-core: --id is required (the terminal address to type into)")
	case req.Cwd != "":
		return errors.New("herdr-core: --cwd does not apply: the terminal already has its own cwd")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("herdr-core: --text is required")
	}
	return nil
}
