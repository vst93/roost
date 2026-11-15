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
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/hermes"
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

	// search (M40-C1): what the hub was asked to search for, and what it answers.
	hits     []proto.SearchHit
	searches []cliSearchCall
}

// cliSearchCall is one Search invocation as the adapter behind the hub saw it.
type cliSearchCall struct {
	Query string
	Opt   agent.SearchOptions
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

// Search is the Backend.Searcher half. A readBackend that is put in a hub
// without this field being wired still 501s, which is what the no-index test
// relies on: a type that can search is not the same as an endpoint that can.
func (b *readBackend) Search(_ context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requests++
	b.searches = append(b.searches, cliSearchCall{Query: query, Opt: opt})
	return b.hits, nil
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
	return hubWith(t, hub.Backend{Sessions: b, Transcript: b, Sender: b})
}

// hubWith is oneHub with an arbitrary backend, so a test can decide which
// optional capabilities the hub's agent has (search, and the absence of it).
func hubWith(t *testing.T, bk hub.Backend) string {
	t.Helper()
	srv, err := hub.New(bk, hub.Options{Token: "tok"})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return newTestServer(t, srv)
}

// oneSearchHub wires the same backend as read/write and search.
func oneSearchHub(t *testing.T, b *readBackend) string {
	t.Helper()
	return hubWith(t, hub.Backend{Sessions: b, Transcript: b, Sender: b, Searcher: b})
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

// --- search --hub (M40-C1) ------------------------------------------------

// TestSearchViaHubIsTheLocalShape: `roostd search --hub` must print the same
// bare hit array the local path prints, and the query, the limit and --source
// must all reach the adapter behind the hub. --source in particular is *not*
// filtered twice: the hub hands it to the adapter, which is where M13-C4 puts
// the filter (the service has no source parameter).
func TestSearchViaHubIsTheLocalShape(t *testing.T) {
	b := &readBackend{hits: []proto.SearchHit{
		{SessionID: "s1", MessageID: 4, Role: "user", Source: "feishu", Snippet: "hello world"},
	}}
	url := oneSearchHub(t, b)

	out, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"search", "--hub", url, "--token", "tok",
				"--q", "hello", "--limit", "3", "--source", "feishu"})
		})
		return inner
	})
	if err != nil {
		t.Fatalf("search --hub: %v", err)
	}
	if !strings.HasPrefix(out, "[") {
		t.Fatalf("stdout is not a bare hit array: %s", out)
	}
	var got []proto.SearchHit
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(got) != 1 || got[0].SessionID != "s1" || got[0].Source != "feishu" {
		t.Fatalf("hits = %+v, want the hub's one hit", got)
	}
	b.mu.Lock()
	calls := append([]cliSearchCall(nil), b.searches...)
	b.mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("the adapter was searched %d times, want 1", len(calls))
	}
	if calls[0].Query != "hello" || calls[0].Opt.Limit != 3 || calls[0].Opt.Source != "feishu" {
		t.Fatalf("adapter saw %+v, want hello/3/feishu", calls[0])
	}
}

// TestSearchViaHubDefaultLimitMatchesTheLocalDefault: the CLI's default limit
// (20) is what the hub would default to anyway, and it is sent explicitly so
// that `--limit 0` keeps meaning "the adapter's own default" on both sides
// instead of silently becoming 20.
func TestSearchViaHubDefaultLimitMatchesTheLocalDefault(t *testing.T) {
	b := &readBackend{}
	url := oneSearchHub(t, b)

	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"default", nil, hermes.DefaultSearchLimit},
		{"zero stays zero", []string{"--limit", "0"}, 0},
	} {
		args := append([]string{"search", "--hub", url, "--token", "tok", "--q", "x"}, tc.args...)
		if _, err := captureStdout(t, func() error {
			_, inner := captureStderr(t, func() error { return Run(args) })
			return inner
		}); err != nil {
			t.Fatalf("%s: search --hub: %v", tc.name, err)
		}
	}
	b.mu.Lock()
	calls := append([]cliSearchCall(nil), b.searches...)
	b.mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("the adapter was searched %d times, want 2", len(calls))
	}
	if calls[0].Opt.Limit != hermes.DefaultSearchLimit {
		t.Fatalf("default limit reached the adapter as %d, want %d", calls[0].Opt.Limit, hermes.DefaultSearchLimit)
	}
	if calls[1].Opt.Limit != 0 {
		t.Fatalf("--limit 0 reached the adapter as %d, want 0 (the adapter's own default)", calls[1].Opt.Limit)
	}
}

// TestSearchViaHubNoIndexIsAnErrorNotAnEmptyList: an agent with no index (codex,
// claude) makes the hub answer 501 unsupported. Printing `[]` there would say
// "nothing matched" about a question that was never asked.
func TestSearchViaHubNoIndexIsAnErrorNotAnEmptyList(t *testing.T) {
	b := &readBackend{}
	url := oneHub(t, b) // no Searcher wired

	out, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"search", "--hub", url, "--token", "tok", "--q", "hello"})
		})
		return inner
	})
	if err == nil {
		t.Fatalf("search against a hub with no index succeeded; want the hub's 501")
	}
	if !strings.Contains(err.Error(), "unsupported") || !strings.Contains(err.Error(), "does not support search") {
		t.Fatalf("err = %v, want the hub's unsupported message", err)
	}
	if out != "" {
		t.Fatalf("refused search printed %q; an unsupported channel is not an empty result", out)
	}
	b.mu.Lock()
	requests := b.requests
	b.mu.Unlock()
	if requests != 0 {
		t.Fatalf("a 501 reached the adapter anyway (%d requests)", requests)
	}
}

// TestSearchViaHubRefusesTheHermesEndpointFlags: --hermes-url names a service
// this process would talk to, which is exactly what --hub replaces.
func TestSearchViaHubRefusesTheHermesEndpointFlags(t *testing.T) {
	b := &readBackend{}
	url := oneSearchHub(t, b)

	out, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"search", "--hub", url, "--q", "hello",
				"--hermes-url", "http://127.0.0.1:9411"})
		})
		return inner
	})
	if err == nil || !strings.Contains(err.Error(), "--hermes-url") {
		t.Fatalf("err = %v, want a refusal naming --hermes-url", err)
	}
	if out != "" {
		t.Fatalf("refused search printed %q", out)
	}
	b.mu.Lock()
	requests := b.requests
	b.mu.Unlock()
	if requests != 0 {
		t.Fatalf("a refused command reached the hub (%d requests)", requests)
	}
}

// TestSearchViaHubNeedsAQuery: --q is required before anything is opened, so a
// missing keyword never turns into "search everything".
func TestSearchViaHubNeedsAQuery(t *testing.T) {
	b := &readBackend{}
	url := oneSearchHub(t, b)

	_, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"search", "--hub", url, "--token", "tok"})
		})
		return inner
	})
	if err == nil || !strings.Contains(err.Error(), "--q is required") {
		t.Fatalf("err = %v, want the --q required error", err)
	}
	b.mu.Lock()
	requests := b.requests
	b.mu.Unlock()
	if requests != 0 {
		t.Fatalf("a query-less search reached the hub (%d requests)", requests)
	}
}

// stopBackend is a hub.Backend whose agent can stop a turn (hermes is the only
// adapter that can). It records the id the hub's agent was asked to stop, so the
// test can tell "the CLI reached the hub" from "the hub reached its agent".
type stopBackend struct {
	readBackend
	mu      sync.Mutex
	stopped []string
	stopErr error
}

func (b *stopBackend) Interrupt(_ context.Context, sessionID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopErr != nil {
		return b.stopErr
	}
	b.stopped = append(b.stopped, sessionID)
	return nil
}

// interruptHub wires the reads (which every hub requires) plus a backend whose
// agent can stop a turn.
func interruptHub(t *testing.T, b *stopBackend) string {
	t.Helper()
	return hubWith(t, hub.Backend{
		Sessions: &b.readBackend, Transcript: &b.readBackend, Sender: &b.readBackend,
		Interrupter: b,
	})
}

// TestInterruptViaHubReachesTheHubsAgent: the stop is delivered to the hub's
// agent, and stdout is the same object the local path prints — a script that
// parses `{"ok":true,"session_id":…}` keeps working when pointed at a hub.
func TestInterruptViaHubReachesTheHubsAgent(t *testing.T) {
	b := &stopBackend{}
	url := interruptHub(t, b)

	out, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"interrupt", "--hub", url, "--token", "tok", "--id", "s-live"})
		})
		return inner
	})
	if err != nil {
		t.Fatalf("interrupt --hub: %v", err)
	}
	if want := "{\"ok\":true,\"session_id\":\"s-live\"}\n"; out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
	b.mu.Lock()
	stopped := append([]string(nil), b.stopped...)
	b.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "s-live" {
		t.Fatalf("the hub's agent was asked to stop %v, want [s-live]", stopped)
	}
}

// TestInterruptViaHubSaysWhenTheAgentCannotStop: codex/claude/herdr cannot stop
// a turn, and the hub answers 501 for them. A stop that did not happen must not
// print ok — the CLI prints the hub's own words and exits non-zero.
func TestInterruptViaHubSaysWhenTheAgentCannotStop(t *testing.T) {
	b := &readBackend{}
	// No Interrupter: the hub advertises interrupt=false and answers 501.
	url := oneHub(t, b)

	out, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"interrupt", "--hub", url, "--token", "tok", "--id", "s1"})
		})
		return inner
	})
	if err == nil {
		t.Fatal("a hub that cannot interrupt answered success")
	}
	if !strings.Contains(err.Error(), "cannot interrupt") {
		t.Fatalf("err = %v, want the hub's own reason", err)
	}
	if out != "" {
		t.Fatalf("refused but printed %q", out)
	}
}

// TestInterruptViaHubRefusesTheHermesEndpointFlags: --hermes-url names a service
// this process would talk to, so with --hub it is refused instead of ignored.
func TestInterruptViaHubRefusesTheHermesEndpointFlags(t *testing.T) {
	b := &stopBackend{}
	url := interruptHub(t, b)

	for _, extra := range [][]string{
		{"--hermes-url", "http://127.0.0.1:9411"},
		{"--hermes-token", "abc"},
	} {
		args := append([]string{"interrupt", "--hub", url, "--token", "tok", "--id", "s1"}, extra...)
		out, err := captureStdout(t, func() error {
			_, inner := captureStderr(t, func() error { return Run(args) })
			return inner
		})
		if err == nil || !strings.Contains(err.Error(), extra[0]) {
			t.Fatalf("%v: err = %v, want a refusal naming the flag", extra, err)
		}
		if out != "" {
			t.Fatalf("%v: refused but printed %q", extra, out)
		}
	}
	// The hub must not have been touched: the flag is refused before the call.
	b.mu.Lock()
	stopped := len(b.stopped)
	b.mu.Unlock()
	if stopped != 0 {
		t.Fatalf("a refused command reached the hub's agent (%d stops)", stopped)
	}
}

// TestInterruptViaHubNeedsAnID: --id is required before anything is sent, so a
// missing id never turns into "stop whatever is running".
func TestInterruptViaHubNeedsAnID(t *testing.T) {
	b := &stopBackend{}
	url := interruptHub(t, b)

	_, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"interrupt", "--hub", url, "--token", "tok"})
		})
		return inner
	})
	if err == nil || !strings.Contains(err.Error(), "--id is required") {
		t.Fatalf("err = %v, want the --id required error", err)
	}
	b.mu.Lock()
	stopped := len(b.stopped)
	b.mu.Unlock()
	if stopped != 0 {
		t.Fatalf("an id-less interrupt reached the hub's agent (%d stops)", stopped)
	}
}

// TestInterruptViaHubUsesTheHubAgentsName: only an explicit --agent names one of
// the hub's agents, and that name goes into the path — the id must be stopped on
// that agent, not on the hub's primary.
func TestInterruptViaHubUsesTheHubAgentsName(t *testing.T) {
	b := &stopBackend{}
	url := interruptHub(t, b)

	_, err := captureStdout(t, func() error {
		_, inner := captureStderr(t, func() error {
			return Run([]string{"interrupt", "--hub", url, "--token", "tok", "--agent", "other", "--id", "s1"})
		})
		return inner
	})
	// A single-agent hub has no mounted agent called "other", so the path was
	// built with the name (not dropped): the hub says there is no such agent.
	if err == nil || !strings.Contains(err.Error(), "no such agent") {
		t.Fatalf("err = %v, want the hub's no-such-agent answer", err)
	}
	b.mu.Lock()
	stopped := len(b.stopped)
	b.mu.Unlock()
	if stopped != 0 {
		t.Fatalf("--agent other interrupted the primary agent (%d stops)", stopped)
	}
}
