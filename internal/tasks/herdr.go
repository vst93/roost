package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// herdrCallTimeout bounds one JSON-RPC round trip to the herdr TUI socket.
const herdrCallTimeout = 10 * time.Second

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

func (c *herdrClient) createWorkspace(ctx context.Context, cwd, label string) (workspaceID, paneID string, err error) {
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
	if err := c.call(ctx, "workspace.create", map[string]any{"label": label, "cwd": cwd}, &res); err != nil {
		return "", "", err
	}
	return res.Workspace.WorkspaceID, res.RootPane.PaneID, nil
}

func (c *herdrClient) startAgent(ctx context.Context, paneID, kind, name string, args ...string) error {
	if c == nil || c.socket == "" {
		return errHerdrNoSocket
	}
	params := map[string]any{"name": name, "kind": kind, "pane_id": paneID}
	if len(args) > 0 {
		params["args"] = args
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := c.call(ctx, "agent.start", params, nil)
		if err == nil {
			return nil
		}
		var he *herdrError
		if !errors.As(err, &he) || he.Code != "agent_pane_busy" || !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(100 * time.Millisecond):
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

// agentLaunching asks herdr whether it still considers the agent in the pane
// to be launching. known is false when the runtime has no agent.get.
func (c *herdrClient) agentLaunching(ctx context.Context, paneID string) (pending, known bool, err error) {
	if c == nil || c.socket == "" {
		return false, false, errHerdrNoSocket
	}
	var out struct {
		Agent struct {
			Pending *bool `json:"launch_pending"`
		} `json:"agent"`
	}
	if err := c.call(ctx, "agent.get", map[string]any{"target": paneID}, &out); err != nil {
		if herdrMethodNotFound(err) {
			return false, false, nil
		}
		return false, false, err
	}
	if out.Agent.Pending == nil {
		return false, true, nil
	}
	return *out.Agent.Pending, true, nil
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
	if err := c.callWithin(ctx, "agent.prompt", params, nil, wait+2*time.Second); err != nil {
		// herdr reports "timeout" when our wait window closed before the
		// agent reported working; the submission itself went in, so the run
		// goes on and its idle check decides when the turn is over.
		var he *herdrError
		if errors.As(err, &he) && strings.EqualFold(he.Code, "timeout") {
			return nil
		}
		return err
	}
	return nil
}

// promptWhenReady waits for herdr to finish launching the agent, then submits
// the prompt once and lets herdr's wait confirm it took. While the runtime
// reports launch_pending the prompt is not attempted at all, so startup no
// longer shows as a burst of refused prompts; a runtime without agent.get
// falls back to retrying the prompt itself.
func (c *herdrClient) promptWhenReady(ctx context.Context, paneID, text string, timeout time.Duration) error {
	start := time.Now()
	for {
		pending, known, err := c.agentLaunching(ctx, paneID)
		if err != nil {
			return err
		}
		if known && pending {
			if time.Since(start) >= timeout {
				return fmt.Errorf("herdr: agent in %s was still launching after %s", paneID, timeout)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		remaining := timeout - time.Since(start)
		err = c.promptWait(ctx, paneID, text, remaining)
		if err == nil {
			return nil
		}
		if !herdrPromptRetryable(err) {
			return err
		}
		if time.Since(start) >= timeout {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(400 * time.Millisecond):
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

// agentArgs builds the CLI arguments for an agent: an optional --model flag
// followed by its extra args split with shell-like single/double quote
// handling.
func agentArgs(model, extra string) []string {
	args := []string{}
	if model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, splitArgs(extra)...)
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
