package herdr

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

// Send implements agent.Adapter by typing the text into one pane — and only
// into a pane inside the probe workspace the caller named.
//
// The behaviour is "as if you typed it yourself": herdr's `agent.prompt` submits
// the text to the pane's agent and presses enter. roost adds no flags, no
// prefix, no wrapper prompt; the agent sees exactly the text the person wrote.
//
// Why this is a separate, gated method rather than a normal adapter write
// (docs/PRINCIPLES.md rule 6): the pane is the user's live terminal. A prompt
// that lands in the wrong pane types into a session someone is working in. So:
//
//  1. ProbeWorkspace must be set (CLI: --probe-workspace). Empty means no I/O
//     at all, only an error that says why.
//  2. The target pane's `workspace_id`, as herdr reports it, must equal that
//     workspace. This is checked against herdr's own answer, not against a
//     pattern in the id string: a pane in the user's workspace is refused even
//     if the caller passed that workspace's id by mistake.
//  3. The request goes over the socket, never the CLI: the CLI would type into
//     whatever pane it is given, and roost's workspace check must sit in front
//     of the keystrokes.
//  4. The call is never retried (CallOnce). Retrying a prompt types the text a
//     second time.
//
// The result reports the pane as the session, and the events carry the text that
// was submitted plus the pane's screen after the turn, prefixed "[pane] " like
// every other scraped text in this adapter: herdr has no message log to read
// back from, so the answer is what is on screen.
func (a *Adapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	if err := a.validateSend(req); err != nil {
		return nil, err
	}
	probe := strings.TrimSpace(a.ProbeWorkspace)
	if probe == "" {
		return nil, errors.New("herdr: refusing to send: no probe workspace was named. " +
			"roost only types into a pane inside a workspace it created for a test " +
			"(pass --probe-workspace <workspace_id>); a pane in the user's own workspace is never a target")
	}

	entries, err := a.listAgents(ctx)
	if err != nil {
		return nil, err
	}
	var target *agentEntry
	for i := range entries {
		if entries[i].PaneID == req.SessionID {
			target = &entries[i]
			break
		}
	}
	if target == nil {
		return nil, &agent.NoSession{Msg: fmt.Sprintf("herdr: unknown session %q (no pane with that id in herdr agent list)", req.SessionID)}
	}
	if target.WorkspaceID != probe {
		return nil, fmt.Errorf("herdr: refusing to prompt pane %q: it is in workspace %q, not the probe workspace %q. "+
			"roost never types into a workspace the user is working in (docs/PRINCIPLES.md rule 6)",
			target.PaneID, target.WorkspaceID, probe)
	}

	client, ep, err := a.socket(ctx)
	if err != nil {
		return nil, fmt.Errorf("herdr: send needs the socket (the CLI path would type into whatever pane it is handed, "+
			"with no workspace check in front of it): %w", err)
	}
	a.setChannel("socket " + ep.String())

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultPromptTimeout
	}
	// The server owns the wait; the client deadline is slightly longer so the
	// server's own timeout/error is what the caller reads, not a local one.
	callCtx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
	defer cancel()

	started := time.Now()
	params := promptParams{
		Target: target.PaneID,
		Text:   req.Text,
		Wait: &promptWait{
			// "done" is herdr's own end-of-turn state for this agent family; the
			// same set `herdr agent prompt --wait` defaults to minus idle, so a
			// prompt that is still being worked on is not reported as finished.
			Until:     []string{"done"},
			TimeoutMS: uint64(timeout / time.Millisecond),
		},
	}
	var raw json.RawMessage
	if err := client.CallOnce(callCtx, "agent.prompt", params, &raw); err != nil {
		return nil, fmt.Errorf("herdr: agent.prompt %s: %w", target.PaneID, err)
	}
	elapsed := time.Since(started)

	// The reply: herdr keeps no message log for a pane, so what the agent said
	// is what is on its screen. Reading it is a read, and it is marked as a
	// screen read exactly like transcriptScreen does.
	screen, readErr := a.readPane(ctx, target.PaneID, screenLines)
	screen = strings.TrimRight(screen, "\n")

	res := &agent.SendResult{
		SessionID:   target.PaneID,
		SessionFrom: "pane",
		Duration:    elapsed,
		Text:        screen,
	}
	emit := func(ev proto.SendEvent) error {
		res.Events = append(res.Events, ev)
		if req.OnEvent != nil {
			return req.OnEvent(ev)
		}
		return nil
	}
	seq := 0
	next := func() int { seq++; return seq }

	if err := emit(proto.SendEvent{
		Seq:       next(),
		Type:      proto.EventUserMessage,
		Frame:     "agent.prompt",
		SessionID: target.PaneID,
		Text:      req.Text,
		Timestamp: started,
	}); err != nil {
		return res, err
	}
	if readErr == nil && strings.TrimSpace(screen) != "" {
		if err := emit(proto.SendEvent{
			Seq:       next(),
			Type:      proto.EventAssistantText,
			Frame:     "agent.read",
			SessionID: target.PaneID,
			Text:      screenPrefix + screen,
			Timestamp: time.Now(),
		}); err != nil {
			return res, err
		}
	}
	// The terminal frame carries what herdr answered to `agent.prompt`, so a
	// client can show the raw provenance without a second call.
	if err := emit(proto.SendEvent{
		Seq:        next(),
		Type:       proto.EventTurnResult,
		Frame:      "agent.prompt",
		SessionID:  target.PaneID,
		Text:       truncateRunes(strings.TrimSpace(string(raw)), 2000),
		DurationMS: elapsed.Milliseconds(),
		Timestamp:  time.Now(),
	}); err != nil {
		return res, err
	}
	return res, nil
}

// promptParams is `agent.prompt` (schemas.request.$defs.AgentPromptParams).
type promptParams struct {
	Target string      `json:"target"`
	Text   string      `json:"text"`
	Wait   *promptWait `json:"wait,omitempty"`
}

// promptWait is AgentPromptWaitOptions: which states end the wait, and how long
// the server may wait for one.
type promptWait struct {
	Until     []string `json:"until,omitempty"`
	TimeoutMS uint64   `json:"timeout_ms,omitempty"`
}

// validateSend enforces the CLI contract at the adapter boundary, so no caller
// can smuggle in an ambiguous turn.
func (a *Adapter) validateSend(req agent.SendRequest) error {
	switch {
	case req.New && req.SessionID != "":
		return errors.New("herdr: --id and --new are mutually exclusive")
	case req.New:
		return errors.New("herdr: --new is not supported: roost does not start agents in herdr " +
			"(it would create a pane in the user's workspace); start the agent yourself and send to its pane")
	case req.SessionID == "":
		return errors.New("herdr: --id is required (the pane id to type into)")
	case req.Cwd != "":
		return errors.New("herdr: --cwd does not apply: the pane already has its own cwd")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("herdr: --text is required")
	}
	return nil
}
