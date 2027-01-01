package tasks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/core"
)

// ACP (Agent Client Protocol) is the generic transport for coding agents that
// expose it: DSH ships `dsh --profile acp`, and any other ACP peer can be run
// as a stdio command or reached at a Unix socket. The herdr terminal executor
// remains the path for Pi, Codex, Claude Code and its other built-in kinds.

type acpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *acpRPCError) Error() string {
	return fmt.Sprintf("ACP %d: %s", e.Code, e.Message)
}

type acpMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *acpRPCError    `json:"error,omitempty"`
}

type acpWire struct {
	tr        acpTransport
	writeMu   sync.Mutex
	mu        sync.Mutex
	next      int
	pending   map[string]chan acpMessage
	done      chan struct{}
	err       error
	onNotify  func(method string, params json.RawMessage)
	onRequest func(id json.RawMessage, method string, params json.RawMessage)
}

type acpTransport interface {
	io.ReadWriteCloser
	Stderr() string
}

type acpSocket struct{ net.Conn }

func (s *acpSocket) Stderr() string { return "" }

type acpTailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (b *acpTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.b = append(b.b, p...)
	if len(b.b) > 8<<10 {
		b.b = b.b[len(b.b)-8<<10:]
	}
	return len(p), nil
}

func (b *acpTailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.b))
}

type acpProcess struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
	stderr *acpTailBuffer
	once   sync.Once
}

func (p *acpProcess) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *acpProcess) Write(b []byte) (int, error) { return p.in.Write(b) }
func (p *acpProcess) Stderr() string              { return p.stderr.String() }

func (p *acpProcess) Close() error {
	p.once.Do(func() {
		_ = p.in.Close()
		done := make(chan struct{})
		go func() {
			_ = p.cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			if p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			<-done
		}
		_ = p.out.Close()
	})
	return nil
}

func isACPAgentKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "acp", "dsh":
		return true
	}
	return false
}

func isACPRun(run *Run) bool {
	return run != nil && run.Session.Source == "acp"
}

func startACPProcess(ctx context.Context, dir, name string, args []string) (acpTransport, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	stderr := &acpTailBuffer{}
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, fmt.Errorf("start ACP agent %s: %w", name, err)
	}
	return &acpProcess{cmd: cmd, in: in, out: out, stderr: stderr}, nil
}

func dialACPSocket(ctx context.Context, path string) (acpTransport, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("ACP socket must be an absolute path: %q", path)
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	return &acpSocket{Conn: conn}, nil
}

// openACPTransport resolves the configured agent endpoint:
//   - dsh: spawns `dsh --profile acp` (dsh's shipped ACP stdio server)
//   - acp: `unix:/path/to.sock` or an existing Unix socket path; otherwise a
//     command line spawned over stdio, e.g. `claude-code-acp` or
//     `dsh --profile acp`.
func openACPTransport(ctx context.Context, kind, args, workdir string) (acpTransport, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "dsh":
		argv := append([]string{"--profile", "acp"}, splitArgs(args)...)
		return startACPProcess(ctx, workdir, "dsh", argv)
	case "acp":
		ep := strings.TrimSpace(args)
		if ep == "" {
			return nil, errors.New("acp agent requires agent_args: a command or unix:<socket path>")
		}
		if strings.HasPrefix(ep, "unix:") {
			return dialACPSocket(ctx, strings.TrimSpace(strings.TrimPrefix(ep, "unix:")))
		}
		if strings.HasPrefix(ep, "/") && !strings.ContainsAny(ep, " \t") {
			if info, err := os.Stat(ep); err == nil && info.Mode()&os.ModeSocket != 0 {
				return dialACPSocket(ctx, ep)
			}
		}
		argv := splitArgs(ep)
		if len(argv) == 0 {
			return nil, errors.New("acp agent requires a command")
		}
		return startACPProcess(ctx, workdir, argv[0], argv[1:])
	}
	return nil, fmt.Errorf("unsupported ACP agent kind %q", kind)
}

func acpIDKey(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func newACPWire(tr acpTransport) *acpWire {
	return &acpWire{
		tr:      tr,
		pending: make(map[string]chan acpMessage),
		done:    make(chan struct{}),
	}
}

func (w *acpWire) fail(err error) {
	w.mu.Lock()
	if w.err == nil {
		w.err = err
		close(w.done)
	}
	w.mu.Unlock()
}

func (w *acpWire) failure() error {
	w.mu.Lock()
	err := w.err
	w.mu.Unlock()
	if err == nil {
		err = errors.New("ACP connection closed")
	}
	if detail := w.tr.Stderr(); detail != "" {
		return fmt.Errorf("%w: %s", err, detail)
	}
	return err
}

func (w *acpWire) readLoop() {
	sc := bufio.NewScanner(w.tr)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg acpMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			w.fail(fmt.Errorf("decode ACP message: %w", err))
			return
		}
		if msg.Method != "" {
			if len(msg.ID) != 0 && string(msg.ID) != "null" {
				if w.onRequest != nil {
					w.onRequest(msg.ID, msg.Method, msg.Params)
				} else {
					_ = w.respond(msg.ID, nil, &acpRPCError{Code: -32601, Message: "client method unavailable"})
				}
			} else if w.onNotify != nil {
				w.onNotify(msg.Method, msg.Params)
			}
			continue
		}
		key := acpIDKey(msg.ID)
		w.mu.Lock()
		ch := w.pending[key]
		delete(w.pending, key)
		w.mu.Unlock()
		if ch != nil {
			ch <- msg
		}
	}
	if err := sc.Err(); err != nil {
		w.fail(fmt.Errorf("read ACP: %w", err))
		return
	}
	w.fail(errors.New("ACP agent closed the connection"))
}

func (w *acpWire) write(msg acpMessage) error {
	msg.JSONRPC = "2.0"
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	select {
	case <-w.done:
		return w.failure()
	default:
	}
	if _, err := w.tr.Write(append(data, '\n')); err != nil {
		w.fail(fmt.Errorf("write ACP: %w", err))
		return err
	}
	return nil
}

func (w *acpWire) call(ctx context.Context, method string, params any, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.next++
	id := strconv.Itoa(w.next)
	ch := make(chan acpMessage, 1)
	w.pending[id] = ch
	w.mu.Unlock()
	remove := func() {
		w.mu.Lock()
		delete(w.pending, id)
		w.mu.Unlock()
	}
	if err := w.write(acpMessage{ID: json.RawMessage(strconv.Quote(id)), Method: method, Params: raw}); err != nil {
		remove()
		return err
	}
	select {
	case msg := <-ch:
		if msg.Error != nil {
			return msg.Error
		}
		if out != nil && len(msg.Result) > 0 && string(msg.Result) != "null" {
			if err := json.Unmarshal(msg.Result, out); err != nil {
				return fmt.Errorf("decode ACP %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		remove()
		return ctx.Err()
	case <-w.done:
		remove()
		return w.failure()
	}
}

func (w *acpWire) notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return w.write(acpMessage{Method: method, Params: raw})
}

func (w *acpWire) respond(id json.RawMessage, result any, rpcErr *acpRPCError) error {
	msg := acpMessage{ID: id, Result: json.RawMessage("null")}
	if rpcErr != nil {
		msg.Error = rpcErr
	} else {
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		msg.Result = raw
	}
	return w.write(msg)
}

type acpConfigChoice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

type acpConfigOption struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Category string          `json:"category"`
	Type     string          `json:"type"`
	Current  json.RawMessage `json:"currentValue"`
	Options  json.RawMessage `json:"options"`
}

func acpSelectChoices(raw json.RawMessage) []acpConfigChoice {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var flat []acpConfigChoice
	if json.Unmarshal(raw, &flat) == nil {
		out := make([]acpConfigChoice, 0, len(flat))
		for _, c := range flat {
			if c.Value != "" {
				out = append(out, c)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	var groups []struct {
		Options []acpConfigChoice `json:"options"`
	}
	if json.Unmarshal(raw, &groups) == nil {
		var out []acpConfigChoice
		for _, g := range groups {
			for _, c := range g.Options {
				if c.Value != "" {
					out = append(out, c)
				}
			}
		}
		return out
	}
	return nil
}

func applyACPModel(ctx context.Context, w *acpWire, sessionID, model string, options []acpConfigOption) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil
	}
	var opt *acpConfigOption
	for i := range options {
		if strings.EqualFold(options[i].Category, "model") || strings.EqualFold(options[i].ID, "model") {
			opt = &options[i]
			break
		}
	}
	if opt == nil {
		return fmt.Errorf("ACP agent does not advertise a model option for %q", model)
	}
	var current string
	if json.Unmarshal(opt.Current, &current) != nil {
		current = strings.TrimSpace(string(opt.Current))
	}
	if strings.EqualFold(current, model) {
		return nil
	}
	value := ""
	for _, choice := range acpSelectChoices(opt.Options) {
		if strings.EqualFold(choice.Value, model) || strings.EqualFold(choice.Name, model) {
			value = choice.Value
			break
		}
	}
	if value == "" {
		return fmt.Errorf("ACP agent does not offer model %q", model)
	}
	err := w.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID, "configId": opt.ID, "value": value,
	}, nil)
	if err != nil {
		var rpc *acpRPCError
		if errors.As(err, &rpc) && (rpc.Code == -32601 || rpc.Code == -32602) {
			if err2 := w.call(ctx, "session/set_model", map[string]any{
				"sessionId": sessionID, "modelId": value,
			}, nil); err2 == nil {
				return nil
			}
		}
		return err
	}
	return nil
}

type acpPromptUsage struct {
	InputTokens       int64 `json:"inputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	ThoughtTokens     int64 `json:"thoughtTokens"`
	CachedReadTokens  int64 `json:"cachedReadTokens"`
	CachedWriteTokens int64 `json:"cachedWriteTokens"`
}

type acpPromptCost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type acpPromptResult struct {
	StopReason string          `json:"stopReason"`
	Usage      *acpPromptUsage `json:"usage"`
	Cost       *acpPromptCost  `json:"cost"`
}

type acpRunState struct {
	mu        sync.Mutex
	sessionID string
	active    bool
	lastMsgID string
	current   strings.Builder
	last      string
	errText   string
	usage     core.TokenUsage
}

func (s *acpRunState) begin(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionID, s.active = sessionID, true
	s.lastMsgID, s.last = "", ""
	s.current.Reset()
	s.errText = ""
	s.usage = core.TokenUsage{}
}

func (s *acpRunState) setErr(text string) {
	s.mu.Lock()
	if s.errText == "" {
		s.errText = text
	}
	s.mu.Unlock()
}

func (s *acpRunState) error() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errText
}

func (s *acpRunState) reply() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current.Len() > 0 {
		return s.current.String()
	}
	return s.last
}

func (s *acpRunState) recordPromptResult(result *acpPromptResult) {
	if result == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if result.Usage != nil {
		cachedRead, cachedWrite := result.Usage.CachedReadTokens, result.Usage.CachedWriteTokens
		input := result.Usage.InputTokens - cachedRead - cachedWrite
		if input < 0 {
			input = 0
		}
		reasoning := result.Usage.ThoughtTokens
		if reasoning > result.Usage.OutputTokens {
			reasoning = result.Usage.OutputTokens
		}
		s.usage.Input, s.usage.Output = input, result.Usage.OutputTokens
		s.usage.CacheRead, s.usage.CacheWrite, s.usage.Reasoning = cachedRead, cachedWrite, reasoning
	}
	if result.Cost != nil {
		if usd := acpCostUSD(result.Cost.Amount, result.Cost.Currency); usd > 0 {
			s.usage.CostUSD, s.usage.CostKnown, s.usage.CostComplete = usd, true, true
		}
	}
}

func (s *acpRunState) tokenUsage() *TokenUsage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.usage.HasUsage() {
		return nil
	}
	u := TokenUsage{}.fromCore(s.usage)
	return &u
}

func (s *acpRunState) recordPromptUsage(u *TokenUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u == nil {
		return
	}
	s.usage = u.coreUsage()
	s.usage.CostKnown = u.CostKnown
	s.usage.CostComplete = u.CostComplete
}

func (s *acpRunState) notification(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var body struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Type      string          `json:"sessionUpdate"`
			MessageID string          `json:"messageId"`
			Content   json.RawMessage `json:"content"`
			Cost      *struct {
				Amount   float64 `json:"amount"`
				Currency string  `json:"currency"`
			} `json:"cost"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &body) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || (s.sessionID != "" && body.SessionID != s.sessionID) {
		return
	}
	if body.Update.Type == "usage_update" {
		if body.Update.Cost != nil {
			if usd := acpCostUSD(body.Update.Cost.Amount, body.Update.Cost.Currency); usd > 0 {
				s.usage.CostUSD, s.usage.CostKnown, s.usage.CostComplete = usd, true, true
			}
		}
		return
	}
	if body.Update.Type != "agent_message_chunk" {
		return
	}
	var block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(body.Update.Content, &block) != nil || block.Type != "text" || block.Text == "" {
		return
	}
	if body.Update.MessageID != "" && body.Update.MessageID != s.lastMsgID {
		if s.current.Len() > 0 {
			s.last = s.current.String()
			s.current.Reset()
		}
		s.lastMsgID = body.Update.MessageID
	}
	s.current.WriteString(block.Text)
}

func (s *acpRunState) request(w *acpWire, id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "session/request_permission":
		var p struct {
			SessionID string `json:"sessionId"`
			Options   []struct {
				OptionID string `json:"optionId"`
				Name     string `json:"name"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		if json.Unmarshal(params, &p) != nil {
			_ = w.respond(id, nil, &acpRPCError{Code: -32602, Message: "invalid permission request"})
			return
		}
		best, bestScore := "", -1
		for _, opt := range p.Options {
			if opt.OptionID == "" {
				continue
			}
			kind, name := strings.ToLower(opt.Kind), strings.ToLower(opt.Name)
			score := -1
			switch {
			case strings.HasPrefix(kind, "allow_always"):
				score = 4
			case strings.HasPrefix(kind, "allow_once"):
				score = 3
			case strings.Contains(kind, "allow"):
				score = 2
			case strings.Contains(name, "allow") || strings.Contains(name, "approve") || strings.Contains(name, "yes"):
				score = 1
			}
			if score > bestScore {
				best, bestScore = opt.OptionID, score
			}
		}
		if bestScore < 0 {
			_ = w.respond(id, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}, nil)
			s.setErr("ACP agent requested permission without an allow option")
			return
		}
		_ = w.respond(id, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": best}}, nil)
	case "elicitation/create":
		_ = w.respond(id, map[string]any{"action": "decline"}, nil)
		s.setErr("ACP agent requested input that an unattended task cannot answer")
	default:
		_ = w.respond(id, nil, &acpRPCError{Code: -32601, Message: "client method unavailable"})
	}
}

func (m *Module) runACPAgent(ctx context.Context, run *Run, task Task, sp Space, kind, model, args, prompt, delta, resumeID string) (string, string, *TokenUsage, error) {
	tr, err := openACPTransport(ctx, kind, args, run.Workspace.Path)
	if err != nil {
		return "", "", nil, err
	}
	defer tr.Close()
	w := newACPWire(tr)
	state := &acpRunState{}
	w.onNotify = state.notification
	w.onRequest = func(id json.RawMessage, method string, params json.RawMessage) {
		state.request(w, id, method, params)
	}
	go w.readLoop()

	var init struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities struct {
			LoadSession         bool `json:"loadSession"`
			SessionCapabilities struct {
				Resume json.RawMessage `json:"resume"`
				Close  json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
		AgentInfo struct {
			Name string `json:"name"`
		} `json:"agentInfo"`
	}
	if err := w.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "roost", "version": "0.3.0"},
		"clientCapabilities": map[string]any{},
	}, &init); err != nil {
		return "", "", nil, err
	}
	if init.ProtocolVersion != 1 {
		return "", "", nil, fmt.Errorf("ACP protocol version %d is incompatible with version 1", init.ProtocolVersion)
	}

	sessionID := ""
	var configOptions []acpConfigOption
	if resumeID != "" {
		params := map[string]any{"sessionId": resumeID, "cwd": run.Workspace.Path, "mcpServers": []any{}}
		var reply struct {
			Config []acpConfigOption `json:"configOptions"`
		}
		resume := len(init.AgentCapabilities.SessionCapabilities.Resume) > 0 && string(init.AgentCapabilities.SessionCapabilities.Resume) != "null"
		if resume {
			if err := w.call(ctx, "session/resume", params, &reply); err == nil {
				sessionID, configOptions = resumeID, reply.Config
			}
		} else if init.AgentCapabilities.LoadSession {
			if err := w.call(ctx, "session/load", params, &reply); err == nil {
				sessionID, configOptions = resumeID, reply.Config
			}
		}
	}
	if sessionID == "" {
		var reply struct {
			SessionID string            `json:"sessionId"`
			Config    []acpConfigOption `json:"configOptions"`
		}
		if err := w.call(ctx, "session/new", map[string]any{
			"cwd": run.Workspace.Path, "mcpServers": []any{},
		}, &reply); err != nil {
			return "", "", nil, err
		}
		if reply.SessionID == "" {
			return "", "", nil, errors.New("ACP returned no session ID")
		}
		sessionID, configOptions = reply.SessionID, reply.Config
	}
	if err := applyACPModel(ctx, w, sessionID, model, configOptions); err != nil {
		return sessionID, "", state.tokenUsage(), err
	}

	if resumeID != "" && sessionID == resumeID && strings.TrimSpace(delta) != "" {
		prompt = delta
	}
	state.begin(sessionID)
	params := map[string]any{
		"sessionId": sessionID,
		"prompt":    []map[string]any{{"type": "text", "text": prompt}},
	}
	var result acpPromptResult
	errCh := make(chan error, 1)
	go func() {
		errCh <- w.call(ctx, "session/prompt", params, &result)
	}()
	select {
	case err = <-errCh:
	case <-ctx.Done():
		_ = w.notify("session/cancel", map[string]any{"sessionId": sessionID})
		return sessionID, "", state.tokenUsage(), ctx.Err()
	}
	if err != nil {
		if ctx.Err() != nil {
			return sessionID, "", state.tokenUsage(), ctx.Err()
		}
		return sessionID, "", state.tokenUsage(), err
	}
	state.recordPromptResult(&result)
	if text := state.error(); text != "" {
		return sessionID, "", state.tokenUsage(), errors.New(text)
	}
	switch strings.ToLower(strings.TrimSpace(result.StopReason)) {
	case "refusal":
		if state.reply() == "" {
			return sessionID, "", state.tokenUsage(), errors.New("ACP agent refused the task")
		}
	case "cancelled":
		return sessionID, "", state.tokenUsage(), errors.New("ACP agent cancelled the task")
	case "error", "failed":
		if text := strings.TrimSpace(state.error()); text != "" {
			return sessionID, "", state.tokenUsage(), errors.New(text)
		}
		return sessionID, "", state.tokenUsage(), errors.New("ACP agent reported an error and stopped")
	}
	// Best-effort close so persisted sessions flush; peers without the method
	// simply ignore it.
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = w.call(closeCtx, "session/close", map[string]any{"sessionId": sessionID}, nil)
	cancel()
	return sessionID, state.reply(), state.tokenUsage(), nil
}

// executeACPRun runs one DSH or generic ACP task run to completion and feeds
// the result through the same delivery pipeline as herdr runs.
func (m *Module) executeACPRun(ctx context.Context, run *Run, task Task, sp Space, kind, model, args, instructions string, prev *Run) {
	run.Session.Source = "acp"
	run.Session.Agent = kind
	resumeID := ""
	if prev != nil && prev.Session.Source == "acp" && prev.Session.Agent == kind && prev.Workspace.Path == run.Workspace.Path {
		resumeID = prev.Session.Session
	}
	prompt, fullPrompt, deliveredComments := m.promptForRunFull(ctx, task, sp, run.Workspace, instructions, resumeID != "")
	if _, err := m.st.TransitionRun(ctx, run.ID, RunRunning, "prompting"); err != nil {
		return
	}
	run.State = RunRunning
	run.Phase = "prompting"
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	runCtx := ctx
	if sp.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(sp.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	runCtx, stop := context.WithCancel(runCtx)
	defer stop()
	entry := m.registerRunCancel(task.ID, run.ID, stop)
	defer m.unregisterRunCancel(entry)

	delta := ""
	if resumeID != "" && prompt != fullPrompt {
		delta = prompt
	}
	sessionID, reply, usage, err := m.runACPAgent(runCtx, run, task, sp, kind, model, args, fullPrompt, delta, resumeID)
	if usage != nil {
		run.Usage = usage
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			_, _ = m.st.AddEvent(ctx, Event{Kind: "run.timeout", SpaceID: sp.ID, TaskID: task.ID, RunID: run.ID,
				Payload: map[string]any{"seconds": sp.TimeoutSeconds}})
			reason := fmt.Sprintf("timeout after %ds", sp.TimeoutSeconds)
			if m.autoRetry(ctx, run, task, reason, "", true) {
				return
			}
			m.failRun(ctx, run, reason)
			return
		}
		if errors.Is(runCtx.Err(), context.Canceled) {
			if cur, e := m.st.GetTask(ctx, task.ID); e == nil && cur.State == StateCanceled {
				return
			}
		}
		if m.autoRetryInfra(ctx, run, err) {
			return
		}
		m.failRun(ctx, run, err.Error())
		return
	}
	m.markCommentsDelivered(ctx, task, run, deliveredComments)
	if sessionID != "" {
		run.Session.Session = sessionID
	}
	run.Phase = "running"
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	m.recordReplyText(ctx, run, task, reply)
	m.finishRun(ctx, run)
}

// acpCostUSD reads an ACP Cost object ({amount, currency}). A cost in another
// currency is not converted: roost has no exchange rate.
func acpCostUSD(amount float64, currency string) float64 {
	if amount <= 0 {
		return 0
	}
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "", "USD":
		return amount
	default:
		return 0
	}
}
