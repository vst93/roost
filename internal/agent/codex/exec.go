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

// ExecError is a failed headless turn: what the process did, why, and its
// stderr. Callers show it as one honest block instead of "exit status 1".
type ExecError struct {
	ExitCode int
	Reason   string
	Stderr   string
	TimedOut bool
	// Note is roost's own line, printed after the agent's stderr. It says what
	// roost did or did not do; it never paraphrases, shortens or replaces what
	// the agent said (docs/PRINCIPLES.md rule 4).
	Note string
}

// Error renders the failure. The child's stderr is appended verbatim — a
// refusal codex wrote itself is the user's to read, and rewriting it into
// roost's advice would be roost deciding for them (D0). It is bounded already
// (stderrTailLimit), so nothing here has to truncate it.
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
	if raw := strings.TrimRight(e.Stderr, "\r\n"); strings.TrimSpace(raw) != "" {
		b.WriteString("\nstderr:\n" + raw)
	}
	if e.Note != "" {
		b.WriteString("\n" + e.Note)
	}
	return b.String()
}

// stdinNoise is what codex prints when stdin is not a TTY. roost always gives
// the child /dev/null, so this line is roost's own artifact, not a diagnostic:
// it must not turn a clean turn into a failed one.
const stdinNoise = "Reading additional input from stdin..."

// stderrHasDiagnostic reports whether the child said anything on stderr other
// than that noise line.
func stderrHasDiagnostic(s string) bool {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == stdinNoise {
			continue
		}
		return true
	}
	return false
}

// nonGitNote is roost's own line under codex' refusal to run in a directory it
// does not consider a git repository. It states what roost does not do; it does
// not tell the user how to get around codex' rule, because that is codex' call
// and the user's, not roost's.
func nonGitNote(stderr string) string {
	lower := strings.ToLower(stderr)
	if !strings.Contains(lower, "skip-git-repo-check") &&
		!strings.Contains(lower, "not inside a trusted directory") &&
		!strings.Contains(lower, "not a git repository") {
		return ""
	}
	return "roost: the refusal above is codex' own and is shown unchanged. " +
		"roost never adds --skip-git-repo-check on its own; it passes it only when you ask for it explicitly."
}

// Send implements agent.Adapter: one `codex exec --json` child process.
//
// The command shape (verified on codex-cli 0.167.1, docs/M5-C1.md §2, revised by
// docs/M2-D0.md §1):
//
//	new:    codex exec --json [--skip-git-repo-check] [-C DIR] -- TEXT
//	resume: codex exec resume ID --json [--skip-git-repo-check] -- TEXT
//
// --json only changes the output format, so it is always passed. The bracketed
// flag relaxes codex' own safety rule about running outside a git repository, so
// it is passed only when the request asks for it (roostd send --allow-non-git):
// roost does not widen an agent's safety boundary by itself. Without it codex
// refuses in a non-git directory, and its refusal is shown to the user verbatim
// (docs/PRINCIPLES.md rule 4).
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
	bin := a.bin()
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
		answered  bool                    // the turn produced assistant text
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
			answered = true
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
	stderrText := stderr.String()
	res.ExitCode = exitCode
	res.Text = lastText

	// Resolve the session id even on failure: a turn that died after codex
	// created its thread still leaves a resumable session behind.
	res.SessionID, res.SessionFrom = a.resolveSessionID(ctx, req, sessionID, started)

	// One error event per failed turn, and none for a turn that exited 0: codex
	// reports non-fatal notices ("Model metadata for … not found") as error
	// items while still exiting 0, and those are warnings — execItemEvent maps
	// them to meta. What is left is a real failure: a non-zero exit, or a child
	// that left a diagnostic on stderr and answered nothing
	// (docs/M2-D0.md §2).
	if emitErr == nil && turnFail == "" && (exitCode != 0 || (!answered && stderrHasDiagnostic(stderrText))) {
		text := strings.TrimSpace(stderrText)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			text = fmt.Sprintf("codex: no answer within %s; the process group was killed", timeout)
		case !stderrHasDiagnostic(text):
			text = fmt.Sprintf("codex: exec exited %d", exitCode)
		}
		code := exitCode
		ev := proto.SendEvent{
			Seq:       seq,
			Type:      proto.EventError,
			Frame:     "exec.exit",
			IsError:   true,
			Text:      text,
			ExitCode:  &code,
			Timestamp: time.Now().UTC(),
		}
		seq++
		res.Events = append(res.Events, ev)
		if req.OnEvent != nil {
			emitErr = req.OnEvent(ev)
		}
	}

	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return res, &ExecError{
			ExitCode: exitCode,
			TimedOut: true,
			Reason:   fmt.Sprintf("no answer within %s; the process group was killed", timeout),
			Stderr:   stderrText,
		}
	case emitErr != nil:
		return res, emitErr
	case scanErr != nil:
		return res, fmt.Errorf("codex: exec: read stdout: %w", scanErr)
	case turnFail != "":
		return res, &ExecError{
			ExitCode: max(exitCode, 1),
			Reason:   turnFail,
			Stderr:   stderrText,
			Note:     nonGitNote(stderrText),
		}
	case exitCode != 0:
		reason := strings.Join(noise, " | ")
		return res, &ExecError{
			ExitCode: exitCode,
			Reason:   reason,
			Stderr:   stderrText,
			Note:     nonGitNote(stderrText),
		}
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
//
// --json only changes the output format and is always passed.
// --skip-git-repo-check relaxes codex' own safety rule about running outside a
// git repository, so it is passed only when req.AllowNonGit says the user asked
// for it: roost does not widen an agent's safety boundary by itself
// (docs/PRINCIPLES.md rule 4).
func execArgs(req agent.SendRequest) []string {
	args := []string{"exec"}
	if !req.New {
		args = append(args, "resume", req.SessionID)
	}
	args = append(args, "--json")
	if req.AllowNonGit {
		args = append(args, "--skip-git-repo-check")
	}
	if req.New && req.Cwd != "" {
		args = append(args, "-C", req.Cwd)
	}
	return append(args, "--", req.Text)
}

// Command is the child command line a request would run, without running it
// (roostd send --dry-run). It is the audit surface for D0 rule 4: a person can
// see exactly what roost would add to their agent's own command line.
func (a *Adapter) Command(req agent.SendRequest) []string {
	return append([]string{a.bin()}, execArgs(req)...)
}

// bin is the codex executable: Adapter.BinPath, then $CODEX_BIN, then PATH.
func (a *Adapter) bin() string {
	if a.BinPath != "" {
		return a.BinPath
	}
	if env := strings.TrimSpace(os.Getenv("CODEX_BIN")); env != "" {
		return env
	}
	return codexBin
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
		// The agent's own terminal failure: this one is an error, and the exit
		// code will agree with it.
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
		// Transport-level notices ("Reconnecting... 1/5"). They are not the
		// turn's outcome — turn.failed and the exit code decide that — so they
		// are a warning, never an error (docs/M2-D0.md §2).
		ev.Type = proto.EventMeta
		ev.Text = warningText(frame.Message)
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
		// An item carrying error text is not necessarily a failed turn: codex
		// reports non-fatal notices this way ("Model metadata for … not found")
		// and still exits 0. The exit code decides what the turn was
		// (docs/M2-D0.md §2), so the notice is a warning — a meta event, its text
		// kept — and the one error event of a failed turn is added by runTurn.
		ev.Type = proto.EventMeta
		ev.IsError = false
		ev.Text = warningText(item.Message)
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

// warningText is a non-fatal notice's text, marked as one so a client can tell
// it from the agent's answer without looking at the frame it came from.
func warningText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "warning: codex reported a problem with no text"
	}
	return "warning: " + s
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
