package herdrcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/herdrcore/hctest"
	"github.com/vst93/roost/internal/proto"
)

// listParams captures the params the adapter sent, so the tests can pin that
// `all` follows IncludeBackground instead of always being false.
type listParams struct {
	All *bool `json:"all"`
}

func newListCore(t *testing.T, terminals []map[string]any) (*Adapter, *[]listParams) {
	t.Helper()
	calls := &[]listParams{}
	f := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		switch method {
		case "hello":
			return map[string]any{
				"version": "0.1.21",
				"core":    map[string]any{"id": "core-1", "name": "box"},
				"features": []string{
					"framed", "events", "status",
				},
				"methods": []string{"hello", "terminal.list", "terminal.read", "terminal.send"},
				"framed":  false,
			}, nil
		case "terminal.list":
			var p listParams
			_ = json.Unmarshal(params, &p)
			*calls = append(*calls, p)
			return map[string]any{
				"terminals":       terminals,
				"hidden_finished": 0,
				"machines":        []any{},
			}, nil
		default:
			return nil, &hctest.Error{Code: -32601, Message: "unknown method", Kind: "unknown_method"}
		}
	})
	a, err := Open(f.Path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a, calls
}

// A terminal is a terminal, not a conversation: the id is the address every
// other core method takes, and nothing about the session is invented.
func TestListMapsTerminalsOntoSessions(t *testing.T) {
	name := "build"
	a, _ := newListCore(t, []map[string]any{{
		"address":    "t7",
		"name":       name,
		"cwd":        "/srv/app",
		"state":      "live",
		"created_ms": 1700000000000,
		"status_ms":  1700000005000,
		"turn":       3,
		"status":     map[string]any{"state": "working", "app": "claude", "title": "Building"},
	}})

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	s := sessions[0]
	if s.ID != "t7" || s.Agent != AgentName || s.Source != Source {
		t.Fatalf("session = %+v", s)
	}
	if s.Title != "build" || s.Cwd != "/srv/app" || s.Status != proto.StatusWorking {
		t.Fatalf("session = %+v", s)
	}
	if s.MessageCount != 3 {
		t.Fatalf("message_count = %d, want the core's turn count", s.MessageCount)
	}
	if s.UpdatedAt == nil || s.UpdatedAt.UnixMilli() != 1700000005000 {
		t.Fatalf("updated_at = %v, want the status_ms instant", s.UpdatedAt)
	}
}

// A terminal that never reported a status is `unknown`, not `idle`: "it did not
// say" and "it is doing nothing" are different facts and the UI shows them
// differently (spinner vs dot).
func TestListUnreportedStatusIsUnknown(t *testing.T) {
	a, _ := newListCore(t, []map[string]any{{
		"address": "t1", "name": "plain", "state": "live", "created_ms": 1700000000000,
	}})
	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := sessions[0].Status; got != proto.StatusUnknown {
		t.Fatalf("status = %q, want unknown", got)
	}
}

// A finished terminal is not "done": its status record is gone with the process,
// and drawing a live status on a dead terminal is the one thing the core
// explicitly refuses to do (no screen guessing).
func TestListFinishedTerminalIsUnknown(t *testing.T) {
	a, _ := newListCore(t, []map[string]any{{
		"address": "t2", "name": "old", "state": "finished", "created_ms": 1700000000000,
		"finished_ms": 1700000009000,
		"status":      map[string]any{"state": "done"},
	}})
	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := sessions[0].Status; got != proto.StatusUnknown {
		t.Fatalf("status = %q, want unknown for a finished terminal", got)
	}
	if sessions[0].UpdatedAt == nil || sessions[0].UpdatedAt.UnixMilli() != 1700000009000 {
		t.Fatalf("updated_at = %v, want finished_ms", sessions[0].UpdatedAt)
	}
}

// The five 7501 words map onto roost's five states, and `error` is blocked: a
// program that reported an error is waiting for a person.
func TestMapStatusVocabulary(t *testing.T) {
	cases := []struct {
		state, reported string
		want            proto.Status
	}{
		{"live", "idle", proto.StatusIdle},
		{"live", "working", proto.StatusWorking},
		{"live", "blocked", proto.StatusBlocked},
		{"live", "done", proto.StatusDone},
		{"live", "error", proto.StatusBlocked},
		{"live", "WORKING", proto.StatusWorking},
		{"live", "nonsense", proto.StatusUnknown},
		{"finished", "working", proto.StatusUnknown},
	}
	for _, c := range cases {
		tm := terminal{State: c.state, Status: &statusRecord{State: c.reported}}
		if got := mapStatus(tm); got != c.want {
			t.Fatalf("%s/%s = %q, want %q", c.state, c.reported, got, c.want)
		}
	}
	// No record at all is not a status.
	if got := mapStatus(terminal{State: "live"}); got != proto.StatusUnknown {
		t.Fatalf("no record = %q, want unknown", got)
	}
}

// An address is the only required handle; a terminal without one cannot be read
// later, so it is dropped rather than listed as unroutable.
func TestListDropsTerminalsWithoutAddress(t *testing.T) {
	a, _ := newListCore(t, []map[string]any{
		{"address": "", "name": "ghost", "state": "live"},
		{"address": "t9", "name": "real", "state": "live"},
	})
	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "t9" {
		t.Fatalf("sessions = %+v", sessions)
	}
}

// IncludeBackground is what `all` means here: finished terminals too.
func TestListIncludeBackgroundAsksForAll(t *testing.T) {
	a, calls := newListCore(t, nil)
	if _, err := a.List(context.Background(), agent.ListOptions{}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if _, err := a.List(context.Background(), agent.ListOptions{IncludeBackground: true}); err != nil {
		t.Fatalf("List all: %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %d", len(*calls))
	}
	if p := (*calls)[0].All; p != nil && *p {
		t.Fatalf("default list sent all=%v, want false/absent", *p)
	}
	if p := (*calls)[1].All; p == nil || !*p {
		t.Fatalf("include-background list did not send all=true: %v", p)
	}
}

func TestListLimitStopsAtLimit(t *testing.T) {
	a, _ := newListCore(t, []map[string]any{
		{"address": "t1", "state": "live"},
		{"address": "t2", "state": "live"},
		{"address": "t3", "state": "live"},
	})
	sessions, err := a.List(context.Background(), agent.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions = %d, want 2", len(sessions))
	}
}

// C6 declares list, read, watch, send, interrupt and terminal, and nothing
// else. An undeclared capability is the difference between "no button" and "a
// button that always fails"; send is declared because it exists (gated on the
// probe workspace, see send_test.go), watch because `events.subscribe` is wired
// (watch_test.go), interrupt because `terminal.interrupt` is wired and observed
// (interrupt_test.go), and terminal because `terminal.read` answers a screen a
// client can show as a terminal (read_test.go's Screen tests). Search stays out:
// the core keeps no index of a screen.
func TestCapabilitiesAreListReadWatchSendAndInterrupt(t *testing.T) {
	a, err := Open("/tmp/unused.sock")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := a.Capabilities(); got != agent.CapList|agent.CapRead|agent.CapWatch|agent.CapSend|agent.CapInterrupt|agent.CapTerminal {
		t.Fatalf("capabilities = %s, want list+read+watch+send+interrupt+terminal", got)
	}
	if got := a.Capabilities(); got&agent.CapSearch != 0 {
		t.Fatalf("capabilities = %s, want search undeclared", got)
	}
	// The core keeps no searchable history of a screen, so search stays refused
	// rather than answering an empty hit list that reads as "no matches".
	if _, err := a.Search(context.Background(), "x", agent.SearchOptions{}); err == nil {
		t.Fatal("Search: want a refusal, got nil")
	}
}

// The probe answers the core's own words, and Supports is how a caller decides
// what to offer without a version table.
func TestHelloReportsMethodsAndFeatures(t *testing.T) {
	a, _ := newListCore(t, nil)
	hello, err := a.Hello(context.Background())
	if err != nil {
		t.Fatalf("Hello: %v", err)
	}
	if hello.Version != "0.1.21" || hello.CoreID != "core-1" || hello.CoreName != "box" {
		t.Fatalf("hello = %+v", hello)
	}
	if !hello.Supports("terminal.read") {
		t.Fatalf("Supports(terminal.read) = false")
	}
	if hello.Supports("machine.exec") {
		t.Fatalf("Supports(machine.exec) = true for a method the core did not list")
	}
	if len(hello.Features) != 3 {
		t.Fatalf("features = %v", hello.Features)
	}
}

// No core is not a broken request: it is a runtime that is not running, and the
// adapter must say which command starts one (D0 rule 8).
func TestNoCoreIsUnavailableWithTheStartCommand(t *testing.T) {
	a, err := Open("/tmp/definitely-not-a-core.sock")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, listErr := a.List(context.Background(), agent.ListOptions{})
	if !errors.Is(listErr, ErrNoCore) {
		t.Fatalf("error %v is not ErrNoCore", listErr)
	}
	if a.StartCommand() != "hc server start" {
		t.Fatalf("StartCommand = %q", a.StartCommand())
	}
	if !strings.Contains(a.Hint(), "hc server start") {
		t.Fatalf("Hint = %q", a.Hint())
	}
}

// The channel line is what D0 rule 8 asks for: which socket answered, and by
// which rule it was found.
func TestChannelNamesTheSocket(t *testing.T) {
	a, _ := newListCore(t, nil)
	if got := a.Channel(); got != "unresolved" {
		t.Fatalf("channel before any call = %q", got)
	}
	if _, err := a.List(context.Background(), agent.ListOptions{}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := a.Channel(); !strings.HasPrefix(got, "socket ") {
		t.Fatalf("channel = %q", got)
	}
}

// An adapter opened with no explicit socket reads HC_SOCKET (that is what a
// shell in the user's own session has), and an empty one falls back to
// discovery rather than to a hardcoded path.
func TestOpenReadsHCSocket(t *testing.T) {
	t.Setenv("HC_SOCKET", "/tmp/from-env.sock")
	a, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if a.Socket != "/tmp/from-env.sock" {
		t.Fatalf("socket = %q", a.Socket)
	}
}

// `--agent hc` is the same adapter as `--agent herdr-core`: the alias is the
// binary's name, not a second implementation.
func TestAliasNameIsTheBinaryName(t *testing.T) {
	if AgentName != "herdr-core" || AliasName != "hc" {
		t.Fatalf("names = %q / %q", AgentName, AliasName)
	}
}
