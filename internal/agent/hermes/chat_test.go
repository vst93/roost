package hermes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// fakeHermes is a shell script that speaks the real JSONL protocol; the query
// text selects the scenario. No test in this file reaches a model.
const fakeHermes = "testdata/fake-hermes"

// newChatAdapter opens a temp state store (minimal isomorphic schema) with the
// fake hermes wired in as BinPath.
func newChatAdapter(t *testing.T) (*Adapter, string) {
	t.Helper()
	path := newTestStore(t)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("open temp store: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	abs, err := filepath.Abs(fakeHermes)
	if err != nil {
		t.Fatalf("abs fake hermes: %v", err)
	}
	a.BinPath = abs
	return a, path
}

func eventTypes(evs []proto.SendEvent) []proto.EventType {
	out := make([]proto.EventType, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Type)
	}
	return out
}

func TestParseFrame(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		ok     bool
		typ    string
		event  bool
		evType proto.EventType
	}{
		{"init", `{"type": "system", "subtype": "init", "model": "m", "session_id": "", "timestamp": 1}`, true, "system", true, proto.EventSessionMeta},
		{"text", `{"type":"text","text":"OK","timestamp":2}`, true, "text", true, proto.EventAssistantText},
		{"tool_use", `{"type":"tool_use","name":"shell","input":{"cmd":"ls"}}`, true, "tool_use", true, proto.EventToolCall},
		{"tool_result", `{"type":"tool_result","name":"shell","output":"hi"}`, true, "tool_result", true, proto.EventToolResult},
		{"result", `{"type":"result","session_id":"s1","exit_code":0,"text":"OK","tokens":{"input":1}}`, true, "result", true, proto.EventTurnResult},
		{"unknown frame", `{"type":"telemetry","whatever":1}`, true, "telemetry", false, ""},
		{"blank", "   ", false, "", false, ""},
		{"plain text diagnostic", "Error: No session found matching 'x'.", false, "", false, ""},
		{"truncated json", `{"type":"text","text":"O`, false, "", false, ""},
		{"json without type", `{"text":"OK"}`, false, "", false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := ParseFrame([]byte(tc.line))
			if ok != tc.ok {
				t.Fatalf("ParseFrame ok = %v, want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			if f.Type != tc.typ {
				t.Fatalf("frame type = %q, want %q", f.Type, tc.typ)
			}
			ev, gotEvent := f.Event(0)
			if gotEvent != tc.event {
				t.Fatalf("Event ok = %v, want %v", gotEvent, tc.event)
			}
			if gotEvent && ev.Type != tc.evType {
				t.Fatalf("event type = %q, want %q", ev.Type, tc.evType)
			}
		})
	}
}

func TestSendFrameStreamBecomesEvents(t *testing.T) {
	a, _ := newChatAdapter(t)
	cwd := t.TempDir()

	var streamed []proto.SendEvent
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:     true,
		Cwd:     cwd,
		Text:    "ok",
		Timeout: 10 * time.Second,
		OnEvent: func(ev proto.SendEvent) error {
			streamed = append(streamed, ev)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	want := []proto.EventType{
		proto.EventSessionMeta, proto.EventAssistantText, proto.EventAssistantText,
		proto.EventToolCall, proto.EventToolResult, proto.EventTurnResult,
	}
	got := eventTypes(res.Events)
	if len(got) != len(want) {
		t.Fatalf("event count = %d (%v), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %q, want %q (all: %v)", i, got[i], want[i], got)
		}
	}
	if len(streamed) != len(res.Events) {
		t.Fatalf("streamed %d events, collected %d", len(streamed), len(res.Events))
	}
	// text deltas concatenate to the answer; the terminal frame carries it too.
	if res.Text != "OK" {
		t.Fatalf("Text = %q, want OK", res.Text)
	}
	if res.SessionID != "fake-session-1" || res.SessionFrom != "frame" {
		t.Fatalf("session = %q via %q, want fake-session-1 via frame", res.SessionID, res.SessionFrom)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", res.ExitCode)
	}
	last := res.Events[len(res.Events)-1]
	if last.Tokens == nil || last.Tokens.Total != 12 {
		t.Fatalf("result tokens = %+v, want total 12", last.Tokens)
	}
	if res.Events[3].ToolName != "shell" || !strings.Contains(res.Events[3].Text, "echo hi") {
		t.Fatalf("tool_call event = %+v", res.Events[3])
	}
}

func TestSendIgnoresUnknownFrames(t *testing.T) {
	a, _ := newChatAdapter(t)

	res, err := a.Send(context.Background(), agent.SendRequest{
		New:  true,
		Text: "unknown",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := eventTypes(res.Events)
	want := []proto.EventType{proto.EventSessionMeta, proto.EventAssistantText, proto.EventTurnResult}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v (unknown frame + non-JSON line must be dropped)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
	if res.Text != "OK" {
		t.Fatalf("Text = %q, want OK", res.Text)
	}
}

func TestSendNonZeroExitIsExplicit(t *testing.T) {
	a, _ := newChatAdapter(t)

	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "fail"})
	if err == nil {
		t.Fatal("Send succeeded, want a failure")
	}
	var ce *ChatError
	if !errors.As(err, &ce) {
		t.Fatalf("error type = %T (%v), want *ChatError", err, err)
	}
	if ce.ExitCode != 1 {
		t.Fatalf("ExitCode = %d, want 1", ce.ExitCode)
	}
	if !strings.Contains(ce.Reason, "boom") {
		t.Fatalf("Reason = %q, want the terminal frame's error", ce.Reason)
	}
	if res == nil || res.ExitCode != 1 {
		t.Fatalf("result = %+v, want ExitCode 1", res)
	}
	if !strings.Contains(err.Error(), "exited 1") {
		t.Fatalf("message = %q, want it to name the exit code", err.Error())
	}
}

func TestSendTimeoutKillsProcessGroup(t *testing.T) {
	a, _ := newChatAdapter(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("FAKE_PID_FILE", pidFile)

	start := time.Now()
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:     true,
		Text:    "slow",
		Timeout: 300 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("Send succeeded, want a timeout")
	}
	var ce *ChatError
	if !errors.As(err, &ce) || !ce.TimedOut {
		t.Fatalf("error = %v, want a timed-out *ChatError", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout took %s, want it to fire promptly", elapsed)
	}
	if res == nil || res.ExitCode == 0 {
		t.Fatalf("result = %+v, want a non-zero exit for a killed process", res)
	}

	pid := readPID(t, pidFile)
	if pid == 0 {
		t.Skip("fake hermes did not record its pid")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if !processAlive(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d survived the timeout: the process group was not killed", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSendValidation(t *testing.T) {
	a, _ := newChatAdapter(t)
	tests := []struct {
		name string
		req  agent.SendRequest
		want string
	}{
		{"id and new", agent.SendRequest{SessionID: "s1", New: true, Text: "hi"}, "mutually exclusive"},
		{"neither", agent.SendRequest{Text: "hi"}, "one of --id or --new"},
		{"cwd with resume", agent.SendRequest{SessionID: "s1", Cwd: "/tmp", Text: "hi"}, "--cwd only applies"},
		{"empty text", agent.SendRequest{New: true, Text: "  "}, "--text is required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := a.Send(context.Background(), tc.req)
			if err == nil {
				t.Fatalf("Send succeeded (%+v), want a validation error", res)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
			if res != nil {
				t.Fatalf("result = %+v, want nil on a validation error", res)
			}
		})
	}
}

func TestSendSourceFallback(t *testing.T) {
	a, _ := newChatAdapter(t)
	log := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_HERMES_ARGS", log)

	var streamed []proto.SendEvent
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:    true,
		Text:   "source-reject",
		Source: DefaultSource,
		OnEvent: func(ev proto.SendEvent) error {
			streamed = append(streamed, ev)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "fake-session-tool" {
		t.Fatalf("SessionID = %q, want the id from the retried run", res.SessionID)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("invocations = %d (%q), want 2 (refused label, then fallback)", len(lines), lines)
	}
	if !strings.Contains(lines[0], "--source "+DefaultSource) {
		t.Fatalf("first invocation = %q, want --source %s", lines[0], DefaultSource)
	}
	if !strings.Contains(lines[1], "--source "+SourceFallback) {
		t.Fatalf("second invocation = %q, want --source %s", lines[1], SourceFallback)
	}
	// The refused attempt must not leak frames into the live stream: everything
	// the caller saw has to be the accepted run's events, in order, once.
	if len(streamed) != len(res.Events) {
		t.Fatalf("streamed %d events, accepted run produced %d (refused frames leaked?)",
			len(streamed), len(res.Events))
	}
	for i := range streamed {
		if streamed[i].Seq != res.Events[i].Seq || streamed[i].Type != res.Events[i].Type {
			t.Fatalf("streamed[%d] = %+v, want %+v", i, streamed[i], res.Events[i])
		}
	}
}

func TestSendResumeNeverPassesSource(t *testing.T) {
	a, _ := newChatAdapter(t)
	log := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_HERMES_ARGS", log)

	res, err := a.Send(context.Background(), agent.SendRequest{
		SessionID: "local-abc",
		Text:      "ok",
		Source:    "roost", // ignored on resume: Hermes refuses creation overrides
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	got := strings.TrimSpace(string(raw))
	if strings.Contains(got, "--source") {
		t.Fatalf("resume invocation = %q, must not pass --source", got)
	}
	if !strings.Contains(got, "--resume local-abc") {
		t.Fatalf("resume invocation = %q, want --resume local-abc", got)
	}
	if strings.Contains(got, "--new") {
		t.Fatalf("invocation = %q, hermes has no --new flag", got)
	}
	if res.SessionFrom != "frame" {
		t.Fatalf("SessionFrom = %q", res.SessionFrom)
	}
}

func TestSendSessionIDFromStderr(t *testing.T) {
	a, _ := newChatAdapter(t)
	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "stderr-id"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "fake-stderr-id" || res.SessionFrom != "stderr" {
		t.Fatalf("session = %q via %q, want fake-stderr-id via stderr", res.SessionID, res.SessionFrom)
	}
}

func TestSendSessionIDFromStateDB(t *testing.T) {
	a, dbPath := newChatAdapter(t)
	cwd := t.TempDir()
	// A row the frames do not mention: the lookup must find it by cwd + activity.
	execSQL(t, dbPath, insertSession,
		"local-recovered", "tool", "recovered", cwd, "default",
		float64(time.Now().Unix())-1, float64(time.Now().Unix()), 2, 0, 0.0, "", 0, 0)

	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Cwd: cwd, Text: "no-id"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "local-recovered" || res.SessionFrom != "state.db" {
		t.Fatalf("session = %q via %q, want local-recovered via state.db", res.SessionID, res.SessionFrom)
	}
}

func TestSendFindsHermesOnPath(t *testing.T) {
	path := newTestStore(t)
	a, err := Open(path)
	if err != nil {
		t.Fatalf("open temp store: %v", err)
	}
	defer a.Close()

	// PATH prepend: the adapter must work with no BinPath at all.
	dir := t.TempDir()
	src, err := filepath.Abs(fakeHermes)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	link := filepath.Join(dir, "hermes")
	if err := os.Symlink(src, link); err != nil {
		t.Fatalf("symlink fake hermes: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	res, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "ok"})
	if err != nil {
		t.Fatalf("Send via PATH: %v", err)
	}
	if res.SessionID != "fake-session-1" {
		t.Fatalf("SessionID = %q", res.SessionID)
	}
}

func TestCapabilitiesDeclareWriteSurface(t *testing.T) {
	a, _ := newChatAdapter(t)
	caps := a.Capabilities()
	for _, want := range []agent.Cap{agent.CapSend, agent.CapResume, agent.CapNew} {
		if caps&want == 0 {
			t.Fatalf("capabilities %s missing %s", caps, want)
		}
	}
	for _, absent := range []agent.Cap{agent.CapWatch, agent.CapInterrupt, agent.CapApprove} {
		if caps&absent != 0 {
			t.Fatalf("capabilities %s declares unimplemented %s", caps, absent)
		}
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid := 0
	for _, r := range strings.TrimSpace(string(raw)) {
		if r < '0' || r > '9' {
			return 0
		}
		pid = pid*10 + int(r-'0')
	}
	return pid
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
