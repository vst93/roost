package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

// herdrCallTimeout bounds one JSON-RPC round trip to the herdr TUI socket.
// Tests shorten it; waiting calls use callWithin with their own bound.
var herdrCallTimeout = 10 * time.Second

// herdrMaxResponse caps a single response line read from the socket.
const herdrMaxResponse = 16 << 20

var errHerdrNoSocket = errors.New("herdr: no socket configured")

// herdrClient speaks herdr TUI's line-delimited JSON-RPC over a unix socket.
// The server closes the connection after each reply, so every call dials anew.
type herdrClient struct {
	socket string
}

func newHerdrClient(socket string) *herdrClient {
	return &herdrClient{socket: socket}
}

type herdrError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *herdrError) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

type herdrPane struct {
	PaneID       string `json:"pane_id"`
	WorkspaceID  string `json:"workspace_id"`
	Agent        string `json:"agent"`
	AgentStatus  string `json:"agent_status"`
	Cwd          string `json:"cwd"`
	AgentSession struct {
		Agent  string `json:"agent"`
		Kind   string `json:"kind"`
		Source string `json:"source"`
		Value  string `json:"value"`
	} `json:"agent_session"`
}

type herdrRequest struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type herdrResponse struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *herdrError     `json:"error"`
}

func (c *herdrClient) call(ctx context.Context, method string, params any, out any) error {
	return c.callWithin(ctx, method, params, out, herdrCallTimeout)
}

// callWithin is call with an explicit round-trip bound: a wait on the agent
// legitimately holds the socket longer than an ordinary request.
func (c *herdrClient) callWithin(ctx context.Context, method string, params any, out any, limit time.Duration) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	req, err := json.Marshal(herdrRequest{ID: "r1", Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("herdr %s: %w", method, err)
	}
	req = append(req, '\n')

	d := net.Dialer{Timeout: limit}
	conn, err := d.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return fmt.Errorf("herdr %s: %w", method, err)
	}
	defer conn.Close()

	deadline := time.Now().Add(limit)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("herdr %s: %w", method, err)
	}
	line, err := bufio.NewReader(io.LimitReader(conn, herdrMaxResponse)).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return fmt.Errorf("herdr %s: %w", method, err)
	}
	var resp herdrResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("herdr %s: %w", method, err)
	}
	if resp.Error != nil {
		return fmt.Errorf("herdr %s: %w", method, resp.Error)
	}
	if out == nil || len(resp.Result) == 0 || string(resp.Result) == "null" {
		return nil
	}
	if err := json.Unmarshal(resp.Result, out); err != nil {
		return fmt.Errorf("herdr %s: %w", method, err)
	}
	return nil
}

func herdrMethodNotFound(err error) bool {
	var he *herdrError
	if !errors.As(err, &he) {
		return false
	}
	code := strings.ToLower(he.Code)
	msg := strings.ToLower(he.Message)
	if strings.Contains(code, "method") && strings.Contains(code, "not") {
		return true
	}
	return strings.Contains(msg, "unknown method") || strings.Contains(msg, "method not found") ||
		strings.Contains(msg, "no such method")
}

// herdrWorkspaceGone reports whether a close error only means the herdr
// workspace is already gone, so cleanup can still remove its git site.
func herdrWorkspaceGone(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errHerdrNoSocket) {
		return true
	}
	var he *herdrError
	if !errors.As(err, &he) {
		return false
	}
	code := strings.ToLower(he.Code)
	msg := strings.ToLower(he.Message)
	if strings.Contains(code, "workspace_not_found") || strings.Contains(msg, "workspace_not_found") {
		return true
	}
	return strings.Contains(msg, "workspace") && strings.Contains(msg, "not found")
}

func (c *herdrClient) panes(ctx context.Context) ([]herdrPane, error) {
	if c == nil || c.socket == "" {
		return nil, errHerdrNoSocket
	}
	var listing struct {
		Panes []herdrPane `json:"panes"`
	}
	err := c.call(ctx, "pane.list", map[string]any{}, &listing)
	if err == nil {
		return listing.Panes, nil
	}
	if !herdrMethodNotFound(err) {
		return nil, err
	}
	var agents struct {
		Agents []herdrPane `json:"agents"`
	}
	if err := c.call(ctx, "agent.list", map[string]any{}, &agents); err != nil {
		return nil, err
	}
	return agents.Agents, nil
}

func (c *herdrClient) createWorkspace(ctx context.Context, cwd, label string, env map[string]string) (workspaceID, paneID string, err error) {
	if c == nil || c.socket == "" {
		return "", "", errHerdrNoSocket
	}
	var res struct {
		Workspace struct {
			WorkspaceID string `json:"workspace_id"`
		} `json:"workspace"`
		RootPane struct {
			PaneID string `json:"pane_id"`
		} `json:"root_pane"`
	}
	params := map[string]any{"label": label, "cwd": cwd}
	if len(env) > 0 {
		params["env"] = env
	}
	if err := c.call(ctx, "workspace.create", params, &res); err != nil {
		return "", "", err
	}
	return res.Workspace.WorkspaceID, res.RootPane.PaneID, nil
}

// taskWorkspaceMetadataSource is the herdr metadata source under which the
// task scheduler reports task workspace markers. It follows the same
// custom:<tool> convention as roost's Pi integration.
const taskWorkspaceMetadataSource = "custom:roost-tasks"

// reportTaskWorkspace marks a herdr workspace as belonging to a roost task
// through herdr's own workspace metadata API. Other clients of the same herdr
// runtime can then tell a task's agent from a person's own workspace without
// roost keeping a local list. Best effort: an older herdr without the method
// leaves the label prefix as the fallback.
func (c *herdrClient) reportTaskWorkspace(ctx context.Context, workspaceID, taskID string) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	if strings.TrimSpace(workspaceID) == "" {
		return nil
	}
	params := map[string]any{
		"workspace_id": workspaceID,
		"source":       taskWorkspaceMetadataSource,
		"tokens":       map[string]string{core.WorkspaceTokenTask: taskID},
	}
	return c.call(ctx, "workspace.report_metadata", params, nil)
}

// herdrAgentState is the subset of agent.get/agent.start used to decide when
// an agent is ready for input. Pointer fields distinguish an older runtime
// that omits a flag from one that explicitly reports false.
type herdrAgentState struct {
	Agent            string `json:"agent"`
	AgentStatus      string `json:"agent_status"`
	LaunchPending    *bool  `json:"launch_pending"`
	InteractiveReady *bool  `json:"interactive_ready"`
}

func (a herdrAgentState) blocked() bool {
	return strings.EqualFold(a.AgentStatus, "blocked")
}

// herdrBlockedError means the agent stopped on an approval or question dialog
// and cannot take a prompt until a person answers it.
type herdrBlockedError struct {
	paneID  string
	message string
}

func (e *herdrBlockedError) Error() string {
	if e.message == "" {
		e.message = "waiting for input"
	}
	return fmt.Sprintf("herdr: agent in %s is blocked (%s); answer it in the session and retry", e.paneID, e.message)
}

// ready reports whether herdr says the agent can take a prompt. launch_pending
// and interactive_ready are the runtime's generic signals across agent kinds;
// working/idle/done also mean the agent is past its startup screen.
func (a herdrAgentState) ready() bool {
	if a.LaunchPending != nil && *a.LaunchPending {
		return false
	}
	switch strings.ToLower(a.AgentStatus) {
	case "blocked":
		return false
	case "working", "idle", "done":
		return true
	}
	if a.InteractiveReady != nil {
		return *a.InteractiveReady
	}
	return true
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// startAgent starts an interactive agent and waits for herdr to report it
// ready. herdr 0.9 waits inside agent.start for the startup timeout; the
// socket call must outlive that wait, and a slow startup must not be retried
// by starting a second agent in another pane.
func (c *herdrClient) startAgent(ctx context.Context, paneID, kind, name string, timeout time.Duration, args ...string) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	wait := timeout
	if wait < 5*time.Second {
		wait = 5 * time.Second
	}
	if wait > 5*time.Minute {
		wait = 5 * time.Minute
	}
	params := map[string]any{
		"name": name, "kind": kind, "pane_id": paneID,
		"timeout_ms": wait.Milliseconds(),
	}
	if len(args) > 0 {
		params["args"] = args
	}
	start := time.Now()
	deadline := start.Add(timeout)
	if timeout <= 0 {
		deadline = start.Add(wait)
	}
	// A fresh workspace's shell may not be at its prompt yet; pane_busy is a
	// transient startup race rather than a fatal error.
	busyUntil := start.Add(min(wait, 30*time.Second))
	for {
		err := c.callWithin(ctx, "agent.start", params, nil, wait+10*time.Second)
		if err == nil {
			return nil
		}
		var he *herdrError
		if !errors.As(err, &he) {
			return err
		}
		switch strings.ToLower(he.Code) {
		case "agent_pane_busy":
			if time.Now().After(busyUntil) {
				return err
			}
			if !sleepCtx(ctx, 100*time.Millisecond) {
				return ctx.Err()
			}
		case "agent_not_ready", "agent_launch_pending", "timeout":
			// herdr 0.9 returns agent_not_ready immediately when the agent
			// pauses on a startup dialog, and timeout when startup is still
			// in progress. Keep the one agent and ask agent.get until ready.
			return c.waitAgentReady(ctx, paneID, time.Until(deadline))
		default:
			return err
		}
	}
}

// prompt submits text without waiting for the agent's next state.
func (c *herdrClient) prompt(ctx context.Context, paneID, text string) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	return c.call(ctx, "agent.prompt", map[string]any{"target": paneID, "text": text}, nil)
}

// agentInfo asks herdr for the agent's live state. known is false when the
// runtime has no agent.get.
func (c *herdrClient) agentInfo(ctx context.Context, paneID string) (herdrAgentState, bool, error) {
	if c == nil || c.socket == "" {
		return herdrAgentState{}, false, errHerdrNoSocket
	}
	var out struct {
		Agent herdrAgentState `json:"agent"`
	}
	if err := c.call(ctx, "agent.get", map[string]any{"target": paneID}, &out); err != nil {
		if herdrMethodNotFound(err) {
			return herdrAgentState{}, false, nil
		}
		return herdrAgentState{}, false, err
	}
	return out.Agent, true, nil
}

// waitAgentReady polls herdr's generic agent state until it can accept input.
// A blocked startup dialog is reported immediately instead of waiting out the
// whole prompt timeout.
func (c *herdrClient) waitAgentReady(ctx context.Context, paneID string, timeout time.Duration) error {
	start := time.Now()
	for {
		info, known, err := c.agentInfo(ctx, paneID)
		if err != nil {
			return err
		}
		if !known {
			return nil
		}
		if info.blocked() {
			return &herdrBlockedError{paneID: paneID}
		}
		if info.ready() {
			return nil
		}
		if timeout <= 0 || time.Since(start) >= timeout {
			status := info.AgentStatus
			if status == "" {
				status = "unknown"
			}
			return fmt.Errorf("herdr: agent in %s was not ready after %s (status %s)", paneID, time.Since(start).Round(100*time.Millisecond), status)
		}
		if !sleepCtx(ctx, 250*time.Millisecond) {
			return ctx.Err()
		}
	}
}

// herdrPromptRetryable reports whether a refused prompt is only a startup
// race worth asking about again.
func herdrPromptRetryable(err error) bool {
	var he *herdrError
	if !errors.As(err, &he) {
		return false
	}
	switch strings.ToLower(he.Code) {
	case "agent_not_ready", "agent_launch_pending", "agent_pane_busy":
		return true
	}
	return false
}

// herdrPromptStalledError means herdr wrote the prompt but observed no
// working/blocked state within its five-second window. The caller reads the
// agent before deciding whether a retry is safe.
type herdrPromptStalledError struct {
	paneID  string
	message string
}

func (e *herdrPromptStalledError) Error() string {
	if e.message == "" {
		e.message = "no working or blocked state observed"
	}
	return fmt.Sprintf("herdr: prompt to %s stalled: %s", e.paneID, e.message)
}

// promptWait submits the prompt and lets herdr confirm that the agent picked
// it up (working) or stopped to ask something (blocked): the runtime's own
// state machine answers "did the prompt start a turn", so no caller-side
// polling is needed.
func (c *herdrClient) promptWait(ctx context.Context, paneID, text string, timeout time.Duration) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	wait := timeout
	if wait <= 0 || wait > 30*time.Second {
		wait = 30 * time.Second
	}
	params := map[string]any{
		"target": paneID,
		"text":   text,
		"wait": map[string]any{
			"until":      []string{"working", "blocked"},
			"timeout_ms": wait.Milliseconds(),
		},
	}
	var out struct {
		Agent herdrAgentState `json:"agent"`
	}
	if err := c.callWithin(ctx, "agent.prompt", params, &out, wait+5*time.Second); err != nil {
		var he *herdrError
		if errors.As(err, &he) {
			switch strings.ToLower(he.Code) {
			case "timeout":
				// The caller's wait window closed after the input was written;
				// the run goes on and its idle check decides when it ends.
				return nil
			case "agent_prompt_stalled":
				return &herdrPromptStalledError{paneID: paneID, message: he.Message}
			}
		}
		return err
	}
	if out.Agent.blocked() {
		return &herdrBlockedError{paneID: paneID, message: "prompt stopped at an approval or question dialog"}
	}
	return nil
}

// promptObserved reports whether a stalled prompt is actually present in the
// agent. herdr's docs warn that some startup dialogs look idle; reading the
// screen before retrying avoids sending the prompt twice blindly.
func (c *herdrClient) promptObserved(ctx context.Context, paneID, text string) (bool, error) {
	info, known, err := c.agentInfo(ctx, paneID)
	if err != nil {
		return false, err
	}
	if known {
		if info.blocked() {
			return false, &herdrBlockedError{paneID: paneID, message: "prompt stopped at an approval or question dialog"}
		}
		if strings.EqualFold(info.AgentStatus, "working") {
			return true, nil
		}
	}
	screen, err := c.readAgent(ctx, paneID, 80)
	if err != nil {
		// Without a readable screen, do not risk a duplicate prompt.
		return true, nil
	}
	return screenHasPrompt(screen, text), nil
}

// screenHasPrompt looks for the first non-empty prompt line in a terminal
// snapshot, collapsing whitespace so soft wraps do not hide it.
func screenHasPrompt(screen, prompt string) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	want := ""
	for _, line := range strings.Split(prompt, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			want = line
			break
		}
	}
	if want == "" {
		return true
	}
	if r := []rune(want); len(r) > 32 {
		want = string(r[:32])
	}
	return strings.Contains(norm(screen), norm(want))
}

// promptWhenReady waits for herdr's generic readiness state, then submits the
// prompt once and lets herdr's wait confirm it took. When herdr reports a
// stalled prompt (for example a startup dialog swallowed the input), it reads
// the agent and retries once only if the prompt is not present. A runtime
// without agent.get falls back to retrying the prompt itself.
func (c *herdrClient) promptWhenReady(ctx context.Context, paneID, text string, timeout time.Duration) error {
	start := time.Now()
	stalled := false
	for {
		if err := c.waitAgentReady(ctx, paneID, timeout-time.Since(start)); err != nil {
			return err
		}
		remaining := timeout - time.Since(start)
		if remaining <= 0 {
			remaining = time.Second
		}
		err := c.promptWait(ctx, paneID, text, remaining)
		if err == nil {
			return nil
		}
		var stalledErr *herdrPromptStalledError
		if errors.As(err, &stalledErr) {
			accepted, checkErr := c.promptObserved(ctx, paneID, text)
			if checkErr != nil {
				return checkErr
			}
			if accepted {
				return nil
			}
			if stalled || time.Since(start) >= timeout {
				return fmt.Errorf("herdr: agent in %s did not accept the prompt (still idle); check the session and retry", paneID)
			}
			stalled = true
			if !sleepCtx(ctx, 300*time.Millisecond) {
				return ctx.Err()
			}
			continue
		}
		if !herdrPromptRetryable(err) {
			return err
		}
		if time.Since(start) >= timeout {
			return err
		}
		if !sleepCtx(ctx, 400*time.Millisecond) {
			return ctx.Err()
		}
	}
}

func (c *herdrClient) readAgent(ctx context.Context, paneID string, lines int) (string, error) {
	// herdr's agent.read answers with a pane_read payload: the text lives under
	// result.read.text (a bare {text} is accepted too for older builds).
	type readResult struct {
		Text string `json:"text"`
		Read struct {
			Text string `json:"text"`
		} `json:"read"`
	}
	text := func(r readResult) string {
		if strings.TrimSpace(r.Read.Text) != "" {
			return r.Read.Text
		}
		return r.Text
	}
	var err error
	for _, source := range []string{"visible", "recent"} {
		var out readResult
		err = c.call(ctx, "agent.read", map[string]any{
			"target": paneID, "source": source, "format": "text",
			"lines": lines, "strip_ansi": true}, &out)
		if err == nil && strings.TrimSpace(text(out)) != "" {
			return text(out), nil
		}
	}
	if err != nil {
		return "", err
	}
	return "", nil
}

func (c *herdrClient) closeWorkspace(ctx context.Context, workspaceID string) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	return c.call(ctx, "workspace.close", map[string]any{"workspace_id": workspaceID}, nil)
}

// agentLaunchProfile returns the workspace environment and CLI arguments that
// let a supported agent run unattended in a roost-owned task worktree.
// Permission and first-run trust prompts would otherwise block every task; the
// person explicitly asked for bypass mode when tasks start agents. Unknown
// kinds keep herdr's defaults.
func agentLaunchProfile(kind string) (env map[string]string, args []string) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "claude":
		// The flag bypasses tool approvals; the sandbox marker also skips
		// Claude Code's first-run workspace trust dialog in a new worktree.
		return map[string]string{"CLAUDE_CODE_SANDBOXED": "1"}, []string{"--dangerously-skip-permissions"}
	case "codex":
		return nil, []string{"--dangerously-bypass-approvals-and-sandbox"}
	case "gemini", "hermes":
		return nil, []string{"--yolo"}
	case "pi":
		// Pi asks before loading project-local files; approve that trust
		// step for roost-owned worktrees.
		return nil, []string{"--approve"}
	}
	return nil, nil
}

// agentArgs builds the CLI arguments for an agent: an optional --model flag,
// its extra args split with shell-like single/double quote handling, and the
// permission-bypass flags for the kind when not already present.
func agentArgs(kind, model, extra string) []string {
	args := []string{}
	if model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, splitArgs(extra)...)
	_, bypass := agentLaunchProfile(kind)
	for _, flag := range bypass {
		if !slices.Contains(args, flag) {
			args = append(args, flag)
		}
	}
	return args
}

// splitArgs splits s on whitespace, honoring simple single/double quoting.
// An unterminated quote runs literal to the end of the string.
func splitArgs(s string) []string {
	var (
		out     []string
		cur     strings.Builder
		inToken bool
		quote   rune
	)
	flush := func() {
		if inToken {
			out = append(out, cur.String())
			cur.Reset()
			inToken = false
		}
	}
	for _, r := range s {
		if quote != 0 {
			if r == quote {
				quote = 0
				inToken = true
			} else {
				cur.WriteRune(r)
				inToken = true
			}
			continue
		}
		switch {
		case r == '\'' || r == '"':
			quote = r
			inToken = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	flush()
	return out
}
