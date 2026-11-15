package cli

// `--hub` on the commands that used to be local-only (M39-C6).
//
// The claim these tests make is narrow and checkable: the same commands answer
// the same way from a hub as from this machine's adapters, and the flags that
// only mean something locally are refused rather than silently dropped. Every
// assertion runs against a real `internal/hub` in-process, so the paths, the
// query parameters and the envelope are the ones a person's hub would see.

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// captureStderr is captureStdout's other half: the channel line and the
// session_id note go to stderr on purpose (D0 rule 8 keeps stdout pure data).
func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	w.Close()
	return <-done, runErr
}

// readBackend is a hub.Backend that answers the reads and records exactly what
// it was asked: "the cursor reached the adapter" is the only interesting part
// of a `transcript --hub`.
type readBackend struct {
	mu        sync.Mutex
	sessions  []proto.Session
	events    []proto.Event
	gotID     string
	gotCursor agent.Cursor
	gotLimit  int
	gotList   agent.ListOptions
	sendReq   agent.SendRequest
	sendRes   *agent.SendResult
	sends     int
	requests  int
}

func (b *readBackend) List(_ context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requests++
	b.gotList = opt
	out := b.sessions
	if opt.Limit > 0 && opt.Limit < len(out) {
		out = out[:opt.Limit]
	}
	if out == nil {
		out = []proto.Session{}
	}
	return out, nil
}

func (b *readBackend) Transcript(_ context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requests++
	b.gotID, b.gotCursor, b.gotLimit = id, cur, limit
	return b.events, agent.Cursor{SinceID: 42}, nil
}

func (b *readBackend) Send(_ context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requests++
	b.sends++
	b.sendReq = req
	return b.sendRes, nil
}

// newTestServer puts a real hub on a real socket: the CLI builds its own HTTP
// client, so an in-process handler call would prove less than this does.
func newTestServer(t *testing.T, h http.Handler) string {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts.URL
}

func oneHub(t *testing.T, b *readBackend) string {
	t.Helper()
	srv, err := hub.New(hub.Backend{Sessions: b, Transcript: b, Sender: b}, hub.Options{Token: "tok"})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	ts := newTestServer(t, srv)
	return ts
}

// TestSessionsViaHubIsTheLocalShape: the point of unwrapping the hub's envelope
// is that a script written against `roostd sessions` keeps working when it is
// pointed at a hub. stdout must therefore be the session array and nothing else.
func TestSessionsViaHubIsTheLocalShape(t *testing.T) {
	b := &readBackend{sessions: []proto.Session{
		{ID: "s1", Agent: "codex", Title: "one", Status: proto.StatusIdle},
		{ID: "s2", Agent: "codex", Title: "two", Status: proto.StatusWorking},
	}}
	url := oneHub(t, b)

	out, err := captureStdout(t, func() error {
		_, err := captureStderr(t, func() error {
			return Run([]string{"sessions", "--hub", url, "--token", "tok", "--limit", "1", "--include-background"})
		})
		return err
	})
	if err != nil {
		t.Fatalf("sessions --hub: %v", err)
	}
	if !strings.HasPrefix(out, "[") {
		t.Fatalf("stdout is not a bare array: %s", out)
	}
	var got []proto.Session
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(got) != 1 || got[0].ID != "s1" {
		t.Fatalf("sessions = %v, want just s1 (limit was not sent?)", got)
	}
	b.mu.Lock()
	list := b.gotList
	b.mu.Unlock()
	if list.Limit != 1 || !list.IncludeBackground {
		t.Fatalf("adapter options = %+v, want limit 1 with background", list)
	}
}

// TestTranscriptViaHubCarriesTheCursor: --since-id, --limit and --expand have to
// reach the adapter, not just the hub. A hub that dropped them would answer the
// beginning of the transcript forever and the caller would never notice.
func TestTranscriptViaHubCarriesTheCursor(t *testing.T) {
	b := &readBackend{events: []proto.Event{
		{ID: 7, Role: "assistant", Type: proto.EventAssistantText, Text: "hello"},
	}}
	url := oneHub(t, b)

	out, err := captureStdout(t, func() error {
		return Run([]string{"transcript", "--hub", url, "--token", "tok",
			"--id", "s1", "--since-id", "7", "--limit", "3", "--expand"})
	})
	if err != nil {
		t.Fatalf("transcript --hub: %v", err)
	}
	b.mu.Lock()
	gotID, cur, limit := b.gotID, b.gotCursor, b.gotLimit
	b.mu.Unlock()
	if gotID != "s1" || cur.SinceID != 7 || !cur.Expand || limit != 3 {
		t.Fatalf("adapter saw id=%q cursor=%+v limit=%d, want s1/7+expand/3", gotID, cur, limit)
	}
	if !strings.HasPrefix(out, "[") {
		t.Fatalf("stdout is not a bare event array: %s", out)
	}
}

// TestSendViaHubRunsTheTurnOnTheHub: the request reaches the hub's agent with
// the text, the session id comes back on stderr, and the answer is what the
// frames say. Nothing local is built — a machine with no agent installed can
// send into a session that lives on the hub's machine.
func TestSendViaHubRunsTheTurnOnTheHub(t *testing.T) {
	b := &readBackend{sendRes: &agent.SendResult{
		SessionID: "s9",
		Events: []proto.SendEvent{
			{Type: proto.EventAssistantText, Text: "partial "},
			{Type: proto.EventAssistantText, Text: "answer"},
			{Type: proto.EventTurnResult, Text: "final answer"},
		},
	}}
	url := oneHub(t, b)

	var out, errOut string
	out, err := captureStdout(t, func() error {
		var inner error
		errOut, inner = captureStderr(t, func() error {
			return Run([]string{"send", "--hub", url, "--token", "tok", "--id", "s1", "--text", "hi"})
		})
		return inner
	})
	if err != nil {
		t.Fatalf("send --hub: %v", err)
	}
	b.mu.Lock()
	req, sends := b.sendReq, b.sends
	b.mu.Unlock()
	if sends != 1 || req.SessionID != "s1" || req.Text != "hi" || req.New {
		t.Fatalf("adapter saw %+v (%d sends), want one resumed turn with text hi", req, sends)
	}
	if strings.TrimSpace(out) != "final answer" {
		t.Fatalf("stdout = %q, want the turn result's answer", out)
	}
	if !strings.Contains(errOut, "session_id: s9") || !strings.Contains(errOut, "(via hub)") {
		t.Fatalf("stderr = %q, want the session id and where it came from", errOut)
	}
}

// TestSendViaHubJSONIsTheFrameArray: --json prints the frames the hub returned,
// as an array, exactly like the local path prints the adapter's events.
func TestSendViaHubJSONIsTheFrameArray(t *testing.T) {
	b := &readBackend{sendRes: &agent.SendResult{
		SessionID: "s9",
		Events:    []proto.SendEvent{{Type: proto.EventAssistantText, Text: "answer"}},
	}}
	url := oneHub(t, b)

	out, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"send", "--hub", url, "--token", "tok", "--new", "--text", "hi", "--json"})
		})
		return inner
	})
	if err != nil {
		t.Fatalf("send --hub --json: %v", err)
	}
	var got []proto.SendEvent
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not a frame array: %v %s", err, out)
	}
	if len(got) != 1 || got[0].Text != "answer" {
		t.Fatalf("frames = %+v", got)
	}
	b.mu.Lock()
	newTurn := b.sendReq.New
	b.mu.Unlock()
	if !newTurn {
		t.Fatalf("--new did not reach the adapter")
	}
}

// TestSendViaHubRefusesLocalOnlyFlags: --dry-run / --stream / --allow-non-git
// describe a child process on this machine. With --hub there is none, so a
// silent no-op would be the worst possible answer.
func TestSendViaHubRefusesLocalOnlyFlags(t *testing.T) {
	b := &readBackend{sendRes: &agent.SendResult{SessionID: "s9"}}
	url := oneHub(t, b)

	for _, extra := range [][]string{
		{"--dry-run"},
		{"--stream"},
		{"--allow-non-git"},
		{"--probe-workspace", "w3E"},
		{"--codex-bin", "/bin/false"},
		{"--source", "feishu"},
		{"--hermes-url", "http://127.0.0.1:9411"},
	} {
		args := append([]string{"send", "--hub", url, "--token", "tok", "--id", "s1", "--text", "hi"}, extra...)
		out, err := captureStdout(t, func() error {
			_, inner := captureStderr(t, func() error { return Run(args) })
			return inner
		})
		if err == nil {
			t.Fatalf("%v was accepted with --hub; it has no meaning there", extra)
		}
		if !strings.Contains(err.Error(), extra[0]) {
			t.Fatalf("%v: error does not name the flag: %v", extra, err)
		}
		if out != "" {
			t.Fatalf("%v: refused but printed %q", extra, out)
		}
	}
	b.mu.Lock()
	requests := b.requests
	b.mu.Unlock()
	if requests != 0 {
		t.Fatalf("a refused command reached the hub (%d requests)", requests)
	}
}

// TestHubFlagRefusesTheHermesEndpointFlags: --hermes-url names a service this
// process would talk to. With --hub the hub does that, so the pair is refused
// rather than half-applied.
func TestHubFlagRefusesTheHermesEndpointFlags(t *testing.T) {
	b := &readBackend{}
	url := oneHub(t, b)
	_, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"sessions", "--hub", url, "--hermes-url", "http://127.0.0.1:9411"})
		})
		return inner
	})
	if err == nil || !strings.Contains(err.Error(), "--hermes-url") {
		t.Fatalf("err = %v, want a refusal naming --hermes-url", err)
	}
}

// TestHubAgentFlagIsOnlyTheHubAgentsName: --agent defaults to the local adapter
// name (hermes). With --hub that default must not become "the hub agent called
// hermes" — an unset --agent means the hub's primary, which is the bare path.
func TestHubAgentFlagIsOnlyTheHubAgentsName(t *testing.T) {
	b := &readBackend{}

	srv, err := hub.New(hub.Backend{Sessions: b, Transcript: b, Sender: b}, hub.Options{
		Token:       "tok",
		PrimaryName: "codex",
	})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	url := newTestServer(t, srv)

	if _, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"sessions", "--hub", url, "--token", "tok"})
		})
		return inner
	}); err != nil {
		t.Fatalf("no --agent should read the primary: %v", err)
	}
	// And an explicit name is taken as written: the primary is also reachable by
	// its own name (M19-H10 keeps both paths working).
	var out string
	out, err = captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"sessions", "--hub", url, "--token", "tok", "--agent", "codex"})
		})
		return inner
	})
	if err != nil {
		t.Fatalf("--agent codex should reach the primary by name: %v", err)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("stdout = %q", out)
	}
}

// TestAnswerTextMatchesTheHermesRule pins the one piece of interpretation the
// hub path does: a turn result's own text replaces what the deltas built up,
// because that is how the Hermes adapter fills SendResult.Text. Without this
// the CLI's summary line and the app's would disagree about the same turn.
func TestAnswerTextMatchesTheHermesRule(t *testing.T) {
	got := answerText([]proto.SendEvent{
		{Type: proto.EventAssistantText, Text: "a"},
		{Type: proto.EventAssistantText, Text: "b"},
	})
	if got != "ab" {
		t.Fatalf("deltas = %q, want ab", got)
	}
	got = answerText([]proto.SendEvent{
		{Type: proto.EventAssistantText, Text: "a"},
		{Type: proto.EventTurnResult, Text: "whole"},
	})
	if got != "whole" {
		t.Fatalf("turn result = %q, want whole", got)
	}
	if got := answerText(nil); got != "" {
		t.Fatalf("no frames = %q, want empty", got)
	}
}
