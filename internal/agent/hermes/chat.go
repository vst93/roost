package hermes

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// Write-side (M1-H) constants. All of them were measured against Hermes
// 0.23.1 — see docs/M1-H.md §1 for the raw commands and frames.
const (
	// DefaultTimeout bounds one headless turn when the caller gives none. A
	// Hermes turn with tool calls is slow (observed: 3–15 s for a one-word
	// answer); 5 minutes is the same order as a human waiting.
	DefaultTimeout = 5 * time.Minute

	// DefaultSource is the creation label roost asks for first. On this gateway
	// it is *rejected* ("Gateway does not support source 'roost'") because the
	// create contract only lists cli/tui/gui/acp/tool/oneshot; the run then
	// falls back to SourceFallback. Verified in docs/M1-H.md §1.3.
	DefaultSource = "roost"

	// SourceFallback is the gateway's own label for third-party integrations and
	// the first label that actually worked here.
	SourceFallback = "tool"

	// hermesBin is looked up on PATH when Adapter.BinPath is empty.
	hermesBin = "hermes"

	// stderrTailLimit bounds the diagnostics kept for error messages.
	stderrTailLimit = 8 << 10

	// maxFrameBytes bounds one JSONL frame. Hermes caps tool output at 5000
	// characters, so this is slack, not a real limit.
	maxFrameBytes = 4 << 20
)

// errUnsupportedSource marks the gateway's pre-model refusal of a creation
// label, the only failure that is safe to retry (no model call happened yet).
var errUnsupportedSource = errors.New("hermes: gateway rejected the session source")

// ChatError is a failed headless turn: what the process did, why, and the tail
// of its stderr. Callers show it as one honest line instead of "exit status 1".
type ChatError struct {
	ExitCode int
	Reason   string
	Stderr   string
	TimedOut bool
}

func (e *ChatError) Error() string {
	var b strings.Builder
	b.WriteString("hermes: chat ")
	if e.TimedOut {
		b.WriteString("timed out")
	} else {
		fmt.Fprintf(&b, "exited %d", e.ExitCode)
	}
	if e.Reason != "" {
		b.WriteString(": " + truncate(e.Reason, 400))
	}
	// stderr is redundant when it already carries the reason (Hermes prints the
	// same sentence on both streams); an empty `session_id:` marker is noise.
	tail := cleanStderr(e.Stderr)
	if tail != "" && !(e.Reason != "" && strings.Contains(tail, e.Reason)) {
		b.WriteString(" (stderr: " + truncate(tail, 400) + ")")
	}
	return b.String()
}

// cleanStderr flattens Hermes' stderr diagnostics to one line, dropping blank
// lines and the empty `session_id:` marker it always prints on exit.
func cleanStderr(s string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "session_id:" {
			continue
		}
		out = append(out, trimmed)
	}
	return strings.Join(out, "; ")
}

// Send implements agent.Adapter: it drives one `hermes chat` child process.
//
// The command shape is fixed by what actually works (docs/M1-H.md §1.3):
//
//	new:     hermes chat --query=TEXT --format stream-json [--source LABEL] [--in DIR]
//	resume:  hermes chat --query=TEXT --format stream-json --resume ID
//
// `--source` is never passed on resume: Hermes refuses any creation override
// there ("Resume retains gateway session policy", exit 2). `--oneshot` is not
// passed either: it is implied whenever stdio is not a TTY, and roost always
// runs the child with a pipe and /dev/null stdin.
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

	var lastErr error
	for _, source := range sourceCandidates(req) {
		res, err := a.runTurn(ctx, req, source, timeout, req.OnEvent != nil)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if !errors.Is(err, errUnsupportedSource) {
			return res, err
		}
		// The label was refused before any model call, so retrying cannot
		// double-run the turn; the refused attempt's frames were buffered and
		// never handed to OnEvent.
	}
	return nil, lastErr
}

// validateSendRequest enforces the CLI contract at the adapter boundary so no
// caller can smuggle in an ambiguous turn (spec: --id and --new are mutually
// exclusive, --cwd only applies to --new).
func validateSendRequest(req agent.SendRequest) error {
	switch {
	case req.New && req.SessionID != "":
		return errors.New("hermes: --id and --new are mutually exclusive")
	case !req.New && req.SessionID == "":
		return errors.New("hermes: one of --id or --new is required")
	case !req.New && req.Cwd != "":
		return errors.New("hermes: --cwd only applies to --new")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("hermes: --text is required")
	}
	return nil
}

// sourceCandidates is the label ladder for a new session, most specific first.
// A resume has exactly one candidate: no label at all.
func sourceCandidates(req agent.SendRequest) []string {
	if !req.New {
		return []string{""}
	}
	first := strings.TrimSpace(req.Source)
	if first == "" {
		first = DefaultSource
	}
	out := []string{first}
	for _, s := range []string{SourceFallback, ""} {
		dup := false
		for _, seen := range out {
			if seen == s {
				dup = true
			}
		}
		if !dup {
			out = append(out, s)
		}
	}
	return out
}

// runTurn executes one child process and folds its frames into a SendResult.
// live=true means the caller wants events as they arrive; the pre-model frames
// are still held back until the attempt is known not to be a source-label
// refusal (see deliver below), so a retried attempt never leaks output.
func (a *Adapter) runTurn(ctx context.Context, req agent.SendRequest, source string, timeout time.Duration, live bool) (*agent.SendResult, error) {
	args := []string{"chat", "--query=" + req.Text, "--format", "stream-json"}
	if req.New {
		if source != "" {
			args = append(args, "--source", source)
		}
		if req.Cwd != "" {
			args = append(args, "--in", req.Cwd)
		}
	} else {
		args = append(args, "--resume", req.SessionID)
	}

	bin := a.BinPath
	if bin == "" {
		bin = hermesBin
	}
	started := time.Now()
	cmd := exec.CommandContext(ctx, bin, args...)
	// Stdin stays /dev/null (exec's default for a nil Stdin): Hermes answers one
	// turn and exits when stdio is not a TTY, which is exactly roost's mode.
	cmd.Dir = runDir(req)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the whole process group, not just the leader: Hermes spawns a
		// worker child, and an orphaned worker would keep the session turn lease
		// and its gateway connection alive after roost gave up.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("hermes: chat: %w", err)
	}
	var stderr tailBuffer
	stderr.limit = stderrTailLimit
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("hermes: start %s: %w", bin, err)
	}

	var (
		res        = &agent.SendResult{}
		seq        int
		texts      strings.Builder
		resultText string
		resultErr  string
		frameExit  *int
		sessionID  string
		productive bool
		noise      []string
		emitErr    error
	)
	// deliver hands an event to the caller. With live streaming the pre-model
	// frames are held back until we know this attempt was not refused for its
	// source label: a refused attempt must leave no output behind, since Send
	// retries it with another label.
	flushing := !live
	rejected := false
	var held []proto.SendEvent
	deliver := func(ev proto.SendEvent, frame Frame) error {
		if !live || req.OnEvent == nil || rejected {
			return nil
		}
		if !flushing {
			if frame.Type == "system" {
				held = append(held, ev)
				return nil
			}
			if !productive && isUnsupportedSource(frame.Error) {
				rejected = true
				held = nil
				return nil
			}
			flushing = true
			for _, h := range held {
				if err := req.OnEvent(h); err != nil {
					return err
				}
			}
			held = nil
		}
		return req.OnEvent(ev)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64<<10), maxFrameBytes)
	for scanner.Scan() {
		line := scanner.Bytes()
		frame, ok := ParseFrame(line)
		if !ok {
			// stdout is not pure JSONL: Hermes writes some diagnostics there too.
			// Keep a bounded sample for the error message, never fail on it.
			if trimmed := strings.TrimSpace(string(line)); trimmed != "" && len(noise) < 8 {
				noise = append(noise, truncate(trimmed, 200))
			}
			continue
		}
		if frame.SessionID != "" {
			sessionID = frame.SessionID
		}
		switch frame.Type {
		case "text":
			texts.WriteString(frame.Text)
			productive = true
		case "tool_use", "tool_result":
			productive = true
		case "result":
			resultText = frame.Text
			resultErr = frame.Error
			frameExit = frame.ExitCode
		}
		ev, ok := frame.Event(seq)
		if !ok {
			continue // unknown frame type: ignored on purpose, never fatal
		}
		seq++
		res.Events = append(res.Events, ev)
		if err := deliver(ev, frame); err != nil {
			emitErr = err
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			break
		}
	}
	// A turn that produced no modelled frame past init still owes the caller its
	// held frames (only reachable for a failed turn).
	if live && !rejected && !flushing && len(held) > 0 && req.OnEvent != nil {
		for _, h := range held {
			if err := req.OnEvent(h); err != nil {
				emitErr = err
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
	// The terminal frame's exit_code is authoritative when the process died on a
	// signal (ExitCode() == -1) or exited 0 after reporting a failure.
	if (exitCode == 0 || exitCode < 0) && frameExit != nil && *frameExit != 0 {
		exitCode = *frameExit
	}

	res.Text = resultText
	if res.Text == "" {
		res.Text = texts.String()
	}

	reason := resultErr
	if reason == "" && len(noise) > 0 {
		reason = strings.Join(noise, " | ")
	}

	// Report the session and exit code even when the turn failed: a turn that
	// dies after Hermes created the session still leaves that session behind.
	res.ExitCode = exitCode
	res.SessionID, res.SessionFrom = a.resolveSessionID(ctx, req, sessionID, stderr.String(), started)

	// A refused creation label is retryable, but only when the attempt produced
	// no model output (Hermes validates the label before building the agent).
	if !productive && isUnsupportedSource(reason) {
		return res, fmt.Errorf("%w: %s", errUnsupportedSource, reason)
	}
	if ctx.Err() == context.DeadlineExceeded {
		return res, &ChatError{
			ExitCode: exitCode,
			TimedOut: true,
			Reason:   fmt.Sprintf("no answer within %s; the process group was killed", timeout),
			Stderr:   stderr.String(),
		}
	}
	if emitErr != nil {
		return res, emitErr
	}
	if scanErr != nil {
		return res, fmt.Errorf("hermes: chat: read stdout: %w", scanErr)
	}
	if exitCode != 0 || resultErr != "" {
		return res, &ChatError{ExitCode: exitCode, Reason: reason, Stderr: stderr.String()}
	}
	if frameExit == nil {
		// Hermes guarantees one terminal `result` envelope; its absence means we
		// cannot say what happened, so do not report success.
		return res, fmt.Errorf("hermes: chat: no terminal result frame (process exit %d)", exitCode)
	}
	if waitErr != nil && exitCode == 0 {
		return res, fmt.Errorf("hermes: chat: %w", waitErr)
	}

	return res, nil
}

// resolveSessionID picks the new session's id and says which path produced it,
// because the frame protocol is not guaranteed to carry it: `system/init` is
// written before the gateway assigns the id, so a turn that dies early has an
// empty id in every frame. Precedence: result frame → stderr `session_id:` line
// → state.db lookup by cwd + activity → the requested id.
func (a *Adapter) resolveSessionID(ctx context.Context, req agent.SendRequest, fromFrame, stderrText string, started time.Time) (string, string) {
	if fromFrame != "" {
		return fromFrame, "frame"
	}
	if id := stderrSessionID(stderrText); id != "" {
		return id, "stderr"
	}
	if req.New {
		// The turn's own context may already be expired; a lookup is cheap and
		// read-only, so do not inherit the cancel.
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if id, err := a.findSessionAfter(lookupCtx, runDir(req), started); err == nil && id != "" {
			return id, "state.db"
		}
		return "", ""
	}
	return req.SessionID, "request"
}

// findSessionAfter finds the session a just-finished run created: same cwd, and
// started no earlier than the run. Read-only, bounded, newest activity first.
func (a *Adapter) findSessionAfter(ctx context.Context, cwd string, since time.Time) (string, error) {
	if a.db == nil {
		return "", errors.New("hermes: no state.db handle")
	}
	var id string
	err := a.db.QueryRowContext(ctx, `
SELECT id FROM sessions
WHERE COALESCE(cwd, '') = ? AND started_at >= ?
ORDER BY COALESCE(last_activity_at, started_at) DESC, started_at DESC
LIMIT 1`, cwd, float64(since.Unix())-2).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("hermes: look up the new session: %w", err)
	}
	return id, nil
}

// runDir is the child's working directory: --cwd for a new session, inherited
// otherwise (a resumed session restores its own recorded cwd).
func runDir(req agent.SendRequest) string {
	if req.New {
		return req.Cwd
	}
	return ""
}

func isUnsupportedSource(reason string) bool {
	return strings.Contains(reason, "does not support source")
}

// stderrSessionID reads Hermes' `session_id: <id>` stderr contract (printed by
// the stream-json emitter and by -Q), last non-empty occurrence winning.
func stderrSessionID(s string) string {
	id := ""
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "session_id:")
		if !ok {
			continue
		}
		if v := strings.TrimSpace(rest); v != "" {
			id = v
		}
	}
	return id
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

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
