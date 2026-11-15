package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// fakeBin points CODEX_BIN at testdata/fake-codex.sh. The adapter must honor
// the env var, because that is how these tests (and any probe) replace the real
// CLI without touching the real one.
func fakeBin(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("testdata", "fake-codex.sh"))
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("fake codex missing: %v", err)
	}
	t.Setenv("CODEX_BIN", abs)
	return abs
}

func newSendAdapter(t *testing.T) *Adapter {
	t.Helper()
	a, _ := newTestAdapter(t)
	return a
}

func TestSendNewSession(t *testing.T) {
	argvFile := filepath.Join(t.TempDir(), "argv")
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "new")
	t.Setenv("FAKE_CODEX_ARGV_FILE", argvFile)

	a := newSendAdapter(t)
	// A directory that exists on *this* machine only: /tmp/roost-probe used to
	// be hardcoded here, and because it happens to exist on the developer's box
	// the test passed there while failing on a clean checkout (CI: `codex: start
	// …/fake-codex.sh: fork/exec …: no such file or directory` — exec reports a
	// missing cmd.Dir exactly like a missing binary). t.TempDir() is the
	// directory the test itself owns, so the turn can be started anywhere.
	cwd := t.TempDir()
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:  true,
		Cwd:  cwd,
		Text: "reply with exactly: CODEX-OK",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("session id = %q", res.SessionID)
	}
	if res.SessionFrom != "frame" {
		t.Fatalf("session_from = %q, want frame", res.SessionFrom)
	}
	if res.Text != "CODEX-OK" {
		t.Fatalf("text = %q, want CODEX-OK", res.Text)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d", res.ExitCode)
	}

	// The event stream carries the answer and the terminal envelope.
	var sawText, sawResult bool
	for _, ev := range res.Events {
		switch ev.Type {
		case proto.EventAssistantText:
			sawText = ev.Text == "CODEX-OK"
		case proto.EventTurnResult:
			sawResult = true
			if ev.Tokens == nil || ev.Tokens.Input != 10 || ev.Tokens.Output != 2 || ev.Tokens.Total != 12 {
				t.Fatalf("tokens = %+v", ev.Tokens)
			}
			if ev.Tokens.CacheRead != 4 {
				t.Fatalf("cache read = %d, want 4", ev.Tokens.CacheRead)
			}
		}
	}
	if !sawText || !sawResult {
		t.Fatalf("events = %+v, want an assistant_text and a result", res.Events)
	}

	argv, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatalf("read argv: %v", err)
	}
	// No --skip-git-repo-check: it relaxes codex' own safety rule, and roost
	// does not add it unless the request asks for it (docs/M2-D0.md §1).
	want := []string{"exec", "--json", "-C", cwd, "--", "reply with exactly: CODEX-OK"}
	if got := strings.Split(strings.TrimSpace(string(argv)), "\n"); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

// TestSendAllowNonGitAddsTheFlag is the opt-in half of §1: the flag is there when
// the user asked for it, and only then.
func TestSendAllowNonGitAddsTheFlag(t *testing.T) {
	argvFile := filepath.Join(t.TempDir(), "argv")
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "new")
	t.Setenv("FAKE_CODEX_ARGV_FILE", argvFile)

	a := newSendAdapter(t)
	cwd := t.TempDir()
	if _, err := a.Send(context.Background(), agent.SendRequest{
		New:         true,
		Cwd:         cwd,
		Text:        "hi",
		AllowNonGit: true,
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	argv, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatalf("read argv: %v", err)
	}
	want := []string{"exec", "--json", "--skip-git-repo-check", "-C", cwd, "--", "hi"}
	if got := strings.Split(strings.TrimSpace(string(argv)), "\n"); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

// TestCommandMatchesExecArgs is the --dry-run surface: what roost prints is what
// it would run, and the default has no safety-relaxing flag in it.
func TestCommandMatchesExecArgs(t *testing.T) {
	a := &Adapter{BinPath: "/usr/bin/codex"}
	got := strings.Join(a.Command(agent.SendRequest{New: true, Cwd: "/tmp/x", Text: "hi"}), " ")
	want := "/usr/bin/codex exec --json -C /tmp/x -- hi"
	if got != want {
		t.Fatalf("Command = %q, want %q", got, want)
	}
	got = strings.Join(a.Command(agent.SendRequest{New: true, Text: "hi", AllowNonGit: true}), " ")
	if !strings.Contains(got, "--skip-git-repo-check") {
		t.Fatalf("Command with AllowNonGit = %q, want --skip-git-repo-check in it", got)
	}
}

func TestSendResume(t *testing.T) {
	argvFile := filepath.Join(t.TempDir(), "argv")
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "resume")
	t.Setenv("FAKE_CODEX_ARGV_FILE", argvFile)

	a := newSendAdapter(t)
	const id = "22222222-3333-4444-5555-666666666666"
	res, err := a.Send(context.Background(), agent.SendRequest{SessionID: id, Text: "again"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != id {
		t.Fatalf("session id = %q, want %q", res.SessionID, id)
	}
	if res.Text != "RESUMED-OK" {
		t.Fatalf("text = %q", res.Text)
	}
	argv, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatalf("read argv: %v", err)
	}
	want := []string{"exec", "resume", id, "--json", "--", "again"}
	if got := strings.Split(strings.TrimSpace(string(argv)), "\n"); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestSendRejectsAmbiguousRequests(t *testing.T) {
	fakeBin(t)
	a := newSendAdapter(t)
	cases := []agent.SendRequest{
		{New: true, SessionID: "x", Text: "hi"},
		{Text: "hi"},
		{SessionID: "x", Cwd: "/tmp", Text: "hi"},
		{New: true, Text: "   "},
	}
	for _, req := range cases {
		if _, err := a.Send(context.Background(), req); err == nil {
			t.Fatalf("Send(%+v) succeeded, want a validation error", req)
		}
	}
}

func TestSendTimeoutKillsProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "timeout")
	t.Setenv("FAKE_CODEX_CHILD_PID_FILE", pidFile)

	a := newSendAdapter(t)
	started := time.Now()
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:     true,
		Text:    "hang",
		Timeout: 700 * time.Millisecond,
	})
	elapsed := time.Since(started)

	var execErr *ExecError
	if !errors.As(err, &execErr) || !execErr.TimedOut {
		t.Fatalf("err = %v, want a timed-out ExecError", err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("Send took %s, want the child killed promptly", elapsed)
	}
	if res == nil || res.SessionID != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" {
		t.Fatalf("result = %+v, want the thread id reported before the timeout", res)
	}

	// The grandchild (the `sleep 300` the fake script started) must be gone:
	// killing only the leader would leave it running.
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("child pid file: %v", err)
	}
	pid := 0
	for _, r := range strings.TrimSpace(string(raw)) {
		if r < '0' || r > '9' {
			t.Fatalf("child pid file = %q", string(raw))
		}
		pid = pid*10 + int(r-'0')
	}
	if pid <= 0 {
		t.Fatalf("child pid = %d", pid)
	}
	deadline := time.Now().Add(5 * time.Second)
	for procAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child pid %d is still alive after the timeout; the process group was not killed", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSendStderrInError(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "stderr")

	a := newSendAdapter(t)
	_, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "boom"})
	if err == nil {
		t.Fatalf("Send succeeded, want an error")
	}
	var execErr *ExecError
	if !errors.As(err, &execErr) {
		t.Fatalf("err = %v, want *ExecError", err)
	}
	if execErr.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3", execErr.ExitCode)
	}
	if !strings.Contains(err.Error(), "provider rejected the request") {
		t.Fatalf("error = %q, want the stderr text", err.Error())
	}
	if !strings.Contains(err.Error(), "stderr:") {
		t.Fatalf("error = %q, want a stderr section", err.Error())
	}
	// Verbatim: the child's own line, exactly as it wrote it (docs/M2-D0.md §1).
	if raw := strings.TrimRight(execErr.Stderr, "\r\n"); !strings.Contains(err.Error(), raw) {
		t.Fatalf("error = %q, want %q unchanged", err.Error(), raw)
	}
}

// TestSendNonGitRefusalIsVerbatim is §1's other half: codex' refusal to run
// outside a git repository reaches the user word for word, with roost's own line
// after it — not a paraphrase, and not a hint at how to get around it.
func TestSendNonGitRefusalIsVerbatim(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "nonGit")

	a := newSendAdapter(t)
	_, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "hi"})
	if err == nil {
		t.Fatalf("Send succeeded, want codex' refusal")
	}
	const refusal = "Not inside a trusted directory and --skip-git-repo-check was not specified."
	if !strings.Contains(err.Error(), refusal) {
		t.Fatalf("error = %q, want codex' own refusal text", err.Error())
	}
	var execErr *ExecError
	if !errors.As(err, &execErr) {
		t.Fatalf("err = %v, want *ExecError", err)
	}
	if execErr.Note == "" {
		t.Fatalf("error = %q, want roost's own note after the refusal", err.Error())
	}
	if strings.Contains(execErr.Note, "--allow-non-git") {
		t.Fatalf("note = %q, want no instruction to work around codex' rule", execErr.Note)
	}
}

// TestSendNonFatalNoticeIsMeta is §2: an error item on a turn that exited 0 is a
// warning (a meta event), and the batch has no error event at all.
func TestSendNonFatalNoticeIsMeta(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "notice")

	a := newSendAdapter(t)
	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "hi"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	var sawMeta bool
	for _, ev := range res.Events {
		if ev.Type == proto.EventError {
			t.Fatalf("events = %+v, want no error event for an exit-0 turn", res.Events)
		}
		if ev.Type == proto.EventMeta {
			sawMeta = true
			if !strings.HasPrefix(ev.Text, "warning: ") {
				t.Fatalf("meta text = %q, want the \"warning: \" prefix", ev.Text)
			}
			if !strings.Contains(ev.Text, "Model metadata for `gpt-5` not found") {
				t.Fatalf("meta text = %q, want codex' own words kept", ev.Text)
			}
		}
	}
	if !sawMeta {
		t.Fatalf("events = %+v, want the notice as a meta event", res.Events)
	}
	if res.Text != "NOTICED" {
		t.Fatalf("text = %q, want the turn's answer", res.Text)
	}
}

// TestSendFailureAddsOneErrorEvent: a turn that really failed (exit != 0) still
// ends its batch with exactly one error event, and that event carries the child's
// own stderr.
func TestSendFailureAddsOneErrorEvent(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "stderr")

	a := newSendAdapter(t)
	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "boom"})
	if err == nil {
		t.Fatalf("Send succeeded, want a failure")
	}
	errors := 0
	for _, ev := range res.Events {
		if ev.Type == proto.EventError {
			errors++
			if !strings.Contains(ev.Text, "provider rejected the request") {
				t.Fatalf("error event text = %q, want the stderr text", ev.Text)
			}
		}
	}
	if errors != 1 {
		t.Fatalf("events = %+v, want exactly one error event", res.Events)
	}
}

func TestSendResolvesSessionWithoutThreadFrame(t *testing.T) {
	a, root := newTestAdapter(t)
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "nothread")
	t.Setenv("FAKE_CODEX_SESSION_DIR", root)
	cwd := t.TempDir()

	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Cwd: cwd, Text: "hi"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "44444444-5555-6666-7777-888888888888" {
		t.Fatalf("session id = %q, want the rollout's id", res.SessionID)
	}
	if res.SessionFrom != "sessions" {
		t.Fatalf("session_from = %q, want sessions", res.SessionFrom)
	}
}

func TestSendToolFramesDoNotDuplicate(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "tools")

	a := newSendAdapter(t)
	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "ls"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	var got []proto.EventType
	for _, ev := range res.Events {
		got = append(got, ev.Type)
	}
	want := []proto.EventType{
		proto.EventSessionMeta, // thread.started
		proto.EventStatus,      // turn.started
		proto.EventToolCall,    // item.started
		proto.EventToolResult,  // item.completed for the same item id
		proto.EventAssistantText,
		proto.EventTurnResult,
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d = %q, want %q (all: %v)", i, got[i], want[i], got)
		}
	}
	if res.Text != "done" {
		t.Fatalf("text = %q", res.Text)
	}
}

func TestSendStreamsEvents(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "new")
	a := newSendAdapter(t)
	var streamed []proto.EventType
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:  true,
		Text: "hi",
		OnEvent: func(ev proto.SendEvent) error {
			streamed = append(streamed, ev.Type)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(streamed) != len(res.Events) {
		t.Fatalf("streamed %d events, result has %d", len(streamed), len(res.Events))
	}
}

func TestSendAbortsOnStreamError(t *testing.T) {
	fakeBin(t)
	t.Setenv("FAKE_CODEX_MODE", "timeout")
	a := newSendAdapter(t)
	stop := errors.New("client went away")
	started := time.Now()
	_, err := a.Send(context.Background(), agent.SendRequest{
		New:     true,
		Text:    "hang",
		Timeout: 30 * time.Second,
		OnEvent: func(ev proto.SendEvent) error { return stop },
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the OnEvent error", err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("Send did not kill the child after the stream error")
	}
}
