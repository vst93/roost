package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

const (
	// DefaultTimeout bounds one headless turn when the caller gives none. A
	// `codex exec` turn that calls tools is slow; 5 minutes is the same bound
	// the Hermes adapter uses and the same order as a human waiting.
	DefaultTimeout = 5 * time.Minute

	// stderrTailLimit bounds the diagnostics kept for error messages.
	stderrTailLimit = 8 << 10

	// maxFrameBytes bounds one JSONL frame on stdout. A custom_tool_call_output
	// carries the whole tool output (24 KB observed); 4 MB is slack.
	maxFrameBytes = 4 << 20
)

// ExecError is a failed headless turn: what the process did, why, and the head
// of its stderr. Callers show it as one honest line instead of "exit status 1".
type ExecError struct {
	ExitCode int
	Reason   string
	Stderr   string
	TimedOut bool
}

func (e *ExecError) Error() string {
	var b strings.Builder
	b.WriteString("codex: exec ")
	if e.TimedOut {
		b.WriteString("timed out")
	} else {
		fmt.Fprintf(&b, "exited %d", e.ExitCode)
	}
	if e.Reason != "" {
		b.WriteString(": " + truncateRunes(e.Reason, 400))
	}
	if tail := cleanStderr(e.Stderr); tail != "" {
		// The spec asks for the first 300 characters of stderr: enough to see
		// the provider/auth error, short enough for one log line.
		b.WriteString(" (stderr: " + truncateRunes(tail, 300) + ")")
	}
	return b.String()
}

// cleanStderr flattens codex' stderr to one line. codex always prints
// "Reading additional input from stdin..." when stdin is not a TTY (roost
// always gives it /dev/null), which is noise, not a diagnostic.
func cleanStderr(s string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "Reading additional input from stdin..." {
			continue
		}
		out = append(out, trimmed)
	}
	return strings.Join(out, "; ")
}

// Send implements agent.Adapter: one `codex exec --json` child process.
//
// The command shape (verified on codex-cli 0.167.1, docs/M5-C1.md §2):
//
//	new:    codex exec --json --skip-git-repo-check [-C DIR] -- TEXT
//	resume: codex exec resume ID --json --skip-git-repo-check -- TEXT
//
// --skip-git-repo-check is always passed: roost runs turns in directories that
// are not git repositories (the probe is /tmp/roost-probe) and codex refuses to
// start there otherwise.
func (a *Adapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	if err := validateSendRequest(req); err != nil {
		return nil, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return a.runTurn(ctx, req, timeout)
}

// validateSendRequest enforces the CLI contract at the adapter boundary: --id
// and --new are mutually exclusive, --cwd only applies to --new.
func validateSendRequest(req agent.SendRequest) error {
	switch {
	case req.New && req.SessionID != "":
		return errors.New("codex: --id and --new are mutually exclusive")
	case !req.New && req.SessionID == "":
		return errors.New("codex: one of --id or --new is required")
	case !req.New && req.Cwd != "":
		return errors.New("codex: --cwd only applies to --new")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("codex: --text is required")
	}
	return nil
}

// execFrame is one JSONL line from `codex exec --json` stdout.
//
// ThreadEvent variants (from the codex binary's enum, all observed shapes):
// thread.started, turn.started, item.started, item.updated, item.completed,
// turn.completed, turn.failed, error.
type execFrame struct {
	Type     string          `json:"type"`
	ThreadID string          `json:"thread_id"`
	Message  string          `json:"message"`
	Item     *rawItem        `json:"item"`
	Usage    *execUsage      `json:"usage"`
	Error    json.RawMessage `json:"error"`
}

// execUsage is turn.completed.usage.
type execUsage struct {
	InputTokens  int `json:"input_tokens"`
	CachedInput  int `json:"cached_input_tokens"`
	CacheWrite   int `json:"cache_write_input_tokens"`
	OutputTokens int `json:"output_tokens"`
	Reasoning    int `json:"reasoning_output_tokens"`
}

// runTurn executes one child process and folds its frames into a SendResult.
func (a *Adapter) runTurn(ctx context.Context, req agent.SendRequest, timeout time.Duration) (*agent.SendResult, error) {
	bin := a.BinPath
	if bin == "" {
		bin = strings.TrimSpace(os.Getenv("CODEX_BIN"))
	}
	if bin == "" {
		bin = codexBin
	}
	args := execArgs(req)

	started := time.Now()
	cmd := exec.CommandContext(ctx, bin, args...)
	// Stdin stays /dev/null (exec's default for a nil Stdin). codex exec reads
	// stdin when it is not a TTY and would otherwise block on a pipe.
	cmd.Dir = runDir(req)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the whole group: codex spawns the sandboxed command as a child,
		// and an orphan would keep running (and keep writing to the rollout)
		// after roost gave up.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex: exec: %w", err)
	}
	var stderr tailBuffer
	stderr.limit = stderrTailLimit
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("codex: start %s: %w", bin, err)
	}

	var (
		res       = &agent.SendResult{}
		seq       int
		lastText  string
		sessionID string
		turnDone  bool
		turnFail  string
		emitErr   error
		noise     []string
		emitted   = make(map[string]bool) // item id -> an event already went out
	)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64<<10), maxFrameBytes)
	for scanner.Scan() {
		line := scanner.Bytes()
		var frame execFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			// Not JSONL: keep a bounded sample for the error message, never
			// fail the turn on it.
			if trimmed := strings.TrimSpace(string(line)); trimmed != "" && len(noise) < 8 {
				noise = append(noise, truncateRunes(trimmed, 200))
			}
			continue
		}
		if frame.ThreadID != "" {
			sessionID = frame.ThreadID
		}
		switch frame.Type {
		case "turn.completed":
			turnDone = true
		case "turn.failed":
			turnFail = errorMessage(frame.Error)
			if turnFail == "" {
				turnFail = frame.Message
			}
		}
		ev, ok := execEvent(seq, frame)
		if !ok {
			continue // reasoning / unknown frame: skipped, never fatal
		}
		// codex may announce an item (item.started) and finish it later
		// (item.completed). Emit the call once and turn the completion into the
		// result instead of printing the same tool row twice.
		if id := itemID(frame); id != "" {
			if frame.Type == "item.updated" && emitted[id] {
				continue
			}
			if emitted[id] && frame.Type == "item.completed" && ev.Type == proto.EventToolCall {
				ev.Type = proto.EventToolResult
			}
			emitted[id] = true
		}
		seq++
		if ev.Type == proto.EventAssistantText && ev.Text != "" {
			lastText = ev.Text
		}
		res.Events = append(res.Events, ev)
		if req.OnEvent != nil {
			if err := req.OnEvent(ev); err != nil {
				emitErr = err
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				break
			}
		}
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	res.Duration = time.Since(started)

	exitCode := 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	res.ExitCode = exitCode
	res.Text = lastText

	// Resolve the session id even on failure: a turn that died after codex
	// created its thread still leaves a resumable session behind.
	res.SessionID, res.SessionFrom = a.resolveSessionID(ctx, req, sessionID, started)

	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return res, &ExecError{
			ExitCode: exitCode,
			TimedOut: true,
			Reason:   fmt.Sprintf("no answer within %s; the process group was killed", timeout),
			Stderr:   stderr.String(),
		}
	case emitErr != nil:
		return res, emitErr
	case scanErr != nil:
		return res, fmt.Errorf("codex: exec: read stdout: %w", scanErr)
	case turnFail != "":
		return res, &ExecError{ExitCode: max(exitCode, 1), Reason: turnFail, Stderr: stderr.String()}
	case exitCode != 0:
		reason := strings.Join(noise, " | ")
		return res, &ExecError{ExitCode: exitCode, Reason: reason, Stderr: stderr.String()}
	case !turnDone:
		// codex guarantees one terminal turn event; without it we cannot say
		// what happened, so do not report success.
		return res, fmt.Errorf("codex: exec: no terminal turn event (process exit %d)", exitCode)
	case waitErr != nil:
		return res, fmt.Errorf("codex: exec: %w", waitErr)
	}
	return res, nil
}

// execArgs builds the child's argument vector. Everything after "--" is the
// prompt, so a message that starts with "-" is never mistaken for a flag.
func execArgs(req agent.SendRequest) []string {
	args := []string{"exec"}
	if !req.New {
		args = append(args, "resume", req.SessionID)
	}
	args = append(args, "--json", "--skip-git-repo-check")
	if req.New && req.Cwd != "" {
		args = append(args, "-C", req.Cwd)
	}
	return append(args, "--", req.Text)
}

// runDir is the child's working directory: --cwd for a new session, inherited
// otherwise (a resumed session restores its own recorded cwd).
func runDir(req agent.SendRequest) string {
	if req.New {
		return req.Cwd
	}
	return ""
}

// execEvent maps one exec frame to one SendEvent. ok=false means "skip this
// frame" (reasoning is dropped on purpose).
func execEvent(seq int, frame execFrame) (proto.SendEvent, bool) {
	ev := proto.SendEvent{Seq: seq, Frame: frame.Type, Timestamp: time.Now().UTC()}
	switch frame.Type {
	case "thread.started":
		ev.Type = proto.EventSessionMeta
		ev.SessionID = frame.ThreadID
		ev.Text = "thread started"
		return ev, true
	case "turn.started":
		ev.Type = proto.EventStatus
		ev.Text = "turn started"
		return ev, true
	case "turn.completed":
		ev.Type = proto.EventTurnResult
		ev.Text = "turn complete"
		zero := 0
		ev.ExitCode = &zero
		if frame.Usage != nil {
			ev.Tokens = &proto.Tokens{
				Input:      frame.Usage.InputTokens,
				Output:     frame.Usage.OutputTokens,
				Total:      frame.Usage.InputTokens + frame.Usage.OutputTokens,
				CacheRead:  frame.Usage.CachedInput,
				CacheWrite: frame.Usage.CacheWrite,
			}
		}
		return ev, true
	case "turn.failed":
		ev.Type = proto.EventError
		ev.IsError = true
		ev.Error = errorMessage(frame.Error)
		if ev.Error == "" {
			ev.Error = frame.Message
		}
		ev.Text = ev.Error
		one := 1
		ev.ExitCode = &one
		return ev, true
	case "error":
		// Transport-level notices ("Reconnecting... 1/5"). They are surfaced
		// but never terminal: turn.failed / the exit code decide the outcome.
		ev.Type = proto.EventError
		ev.IsError = true
		ev.Error = frame.Message
		ev.Text = frame.Message
		return ev, true
	case "item.started", "item.updated", "item.completed":
		if frame.Item == nil {
			return ev, false
		}
		return execItemEvent(ev, *frame.Item)
	}
	return ev, false
}

// itemID is the item's id, when the frame carries one.
func itemID(frame execFrame) string {
	if frame.Item == nil {
		return ""
	}
	return frame.Item.ID
}

// execItemEvent maps a ThreadItem. Unknown item types still surface as a
// tool_call named after the native type, so nothing silently disappears.
func execItemEvent(ev proto.SendEvent, item rawItem) (proto.SendEvent, bool) {
	switch item.Type {
	case "agent_message":
		ev.Type = proto.EventAssistantText
		ev.Text = item.Text
		return ev, true
	case "reasoning":
		return ev, false // dropped on purpose (docs/M5-C1.md §6)
	case "error":
		ev.Type = proto.EventError
		ev.IsError = true
		ev.Error = item.Message
		ev.Text = item.Message
		return ev, true
	case "command_execution":
		ev.Type = proto.EventToolCall
		ev.ToolName = "command_execution"
		ev.Text = truncateRunes(strings.Join(item.Command, " "), maxToolText)
		return ev, true
	case "file_change":
		ev.Type = proto.EventToolCall
		ev.ToolName = "file_change"
		ev.Text = truncateRunes(completedSummaryText(item), maxToolText)
		return ev, true
	case "mcp_tool_call":
		name := item.Tool
		if item.Server != "" {
			name = item.Server + "." + item.Tool
		}
		ev.Type = proto.EventToolCall
		ev.ToolName = name
		ev.Text = truncateRunes(rawOrString(item.Arguments), maxToolText)
		return ev, true
	case "web_search":
		ev.Type = proto.EventToolCall
		ev.ToolName = "web_search"
		ev.Text = truncateRunes(item.Query, maxToolText)
		return ev, true
	}
	ev.Type = proto.EventToolCall
	ev.ToolName = item.Type
	ev.Text = truncateRunes(completedSummaryText(item), maxToolText)
	return ev, true
}

// completedSummaryText is the text body of a non-command item.
func completedSummaryText(item rawItem) string {
	if s := strings.Join(item.Command, " "); s != "" {
		return s
	}
	if item.AggregatedOutput != "" {
		return item.AggregatedOutput
	}
	if item.Message != "" {
		return item.Message
	}
	if item.Path != "" {
		return item.Path
	}
	if len(item.Changes) > 0 {
		var b strings.Builder
		for p, c := range item.Changes {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(c.Type + " " + p)
		}
		return b.String()
	}
	return item.Kind
}

// resolveSessionID picks the turn's session id and says which path produced it.
// Precedence: thread.started frame → the requested id (resume) → the newest
// rollout for this cwd (a new session that died before printing its id).
func (a *Adapter) resolveSessionID(ctx context.Context, req agent.SendRequest, fromFrame string, started time.Time) (string, string) {
	if fromFrame != "" {
		return fromFrame, "frame"
	}
	if !req.New {
		return req.SessionID, "request"
	}
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// The child ran in --cwd, or in roostd's own directory when --cwd was
	// omitted; the rollout records the absolute cwd either way.
	cwd := req.Cwd
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}
	if id := a.findSessionAfter(lookupCtx, cwd, started); id != "" {
		return id, "sessions"
	}
	return "", ""
}

// findSessionAfter looks for the rollout a just-finished run created: same cwd,
// modified no earlier than the run. Only today's and yesterday's directories are
// globbed, and only the first line of each candidate is read.
func (a *Adapter) findSessionAfter(ctx context.Context, cwd string, since time.Time) string {
	now := time.Now()
	var best string
	var bestMod time.Time
	for i := 0; i < 2; i++ {
		day := now.AddDate(0, 0, -i)
		pattern := filepath.Join(a.dir, day.Format("2006"), day.Format("01"), day.Format("02"), "*.jsonl")
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return ""
		}
		for _, p := range matches {
			if err := ctx.Err(); err != nil {
				return best
			}
			st, err := os.Stat(p)
			if err != nil || st.ModTime().Before(since.Add(-2*time.Second)) {
				continue
			}
			meta, err := readMetaLine(p)
			if err != nil || meta.Cwd != cwd {
				continue
			}
			if best == "" || st.ModTime().After(bestMod) {
				best = meta.SessionID
				bestMod = st.ModTime()
			}
		}
	}
	return best
}

// readMetaLine reads only the first line of a rollout.
func readMetaLine(path string) (sessionMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return sessionMeta{}, err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return sessionMeta{}, err
	}
	var env envelope
	if err := json.Unmarshal(bytes.TrimSpace(line), &env); err != nil {
		return sessionMeta{}, err
	}
	if env.Type != "session_meta" {
		return sessionMeta{}, errors.New("codex: first line is not session_meta")
	}
	var meta sessionMeta
	if err := json.Unmarshal(env.Payload, &meta); err != nil {
		return sessionMeta{}, err
	}
	return meta, nil
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if b.limit > 0 && len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(bytes.ToValidUTF8(b.buf, []byte("?")))
}
