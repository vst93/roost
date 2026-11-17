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
			// The settled set herdr's own `agent prompt --wait` waits for.
			//
			// It used to be ["done"] and that made every real send fail: pi and
			// claude never report `done` — they go working -> idle — and `done` is
			// a per-client "completion you have not looked at yet" badge, not an
			// end-of-turn state (herdr skill: "Each TUI client tracks viewed
			// completions independently"). Waiting only for it meant a prompt
			// that had been answered 12 s earlier was reported as a 100 s timeout
			// (measured, M145-F4). All three settled states are listed explicitly
			// instead of leaving `until` out, so the wire frame says what roost
			// waits for. `blocked` is settled on purpose: herdr rejects a prompt
			// sent to an already-blocked agent before any input, so a `blocked`
			// answer here means this turn asked something, and the screen read
			// below shows what.
			Until:     []string{"idle", "done", "blocked"},
			TimeoutMS: uint64(timeout / time.Millisecond),
		},
	}
	var raw json.RawMessage
	if err := client.CallOnce(callCtx, "agent.prompt", params, &raw); err != nil {
		return nil, fmt.Errorf("herdr: agent.prompt %s: %w", target.PaneID, err)
	}
	// herdr's answer to agent.prompt carries the agent's own counters. If the
	// completion sequence did not move, no turn finished: herdr can answer a
	// settled state that an earlier turn produced (its wait tracks lifecycle
	// state, not one turn). Reported instead of handing back a screen and
	// calling it a reply.
	if err := checkPrompted(raw, target.CompletionSeq); err != nil {
		return nil, err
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

// promptedResult is herdr's `agent_prompted` payload: the agent as it settled.
// Only the counter roost verifies is decoded; the rest stays in raw for the
// result frame.
type promptedResult struct {
	Type  string      `json:"type"`
	Agent *agentEntry `json:"agent"`
}

// checkPrompted fails when herdr's answer proves no new turn completed. A pane
// whose completion_seq was absent before the prompt (an agent mid-turn, or one
// herdr cannot count yet) is not judged: there is nothing to compare, and
// inventing a failure from a missing counter would refuse a real reply.
func checkPrompted(raw json.RawMessage, before int) error {
	var res promptedResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil // an answer roost cannot read is reported by the screen read
	}
	if res.Agent == nil {
		return fmt.Errorf("herdr: agent.prompt returned no agent state: no turn can be confirmed. " +
			"Check the pane before resending")
	}
	// A zero counter means herdr is not counting completions for this pane (an
	// unknown agent, or one it cannot classify). Nothing to compare, so nothing
	// is claimed.
	if res.Agent.CompletionSeq == 0 || before == 0 {
		return nil
	}
	if res.Agent.CompletionSeq <= before {
		return fmt.Errorf("herdr: agent.prompt returned without a completed turn "+
			"(completion_seq %d, was %d): the text may have been typed without a turn "+
			"starting. Check the pane before resending", res.Agent.CompletionSeq, before)
	}
	return nil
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
