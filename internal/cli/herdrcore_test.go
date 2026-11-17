package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/herdrcore/hctest"
)

// hcCore is a fake herdr-core with two terminals and the method list a real
// hc 0.1.21 advertises.
func hcCore(t *testing.T) *hctest.Core {
	t.Helper()
	return hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		switch method {
		case "hello":
			return map[string]any{
				"version":  "0.1.21",
				"core":     map[string]any{"id": "core-1", "name": "box"},
				"features": []string{"framed", "events", "status"},
				"methods": []string{
					"hello", "server.status", "terminal.run", "terminal.list",
					"terminal.get", "terminal.read", "terminal.send", "events.subscribe",
				},
				"framed": false,
			}, nil
		case "terminal.list":
			return map[string]any{
				"hidden_finished": 0,
				"machines":        []any{},
				"terminals": []any{
					map[string]any{
						"address": "t1", "name": "build", "state": "live",
						"cwd": "/srv/app", "created_ms": 1700000000000,
						"status_ms": 1700000005000,
						"status":    map[string]any{"state": "working", "app": "claude"},
					},
					map[string]any{
						"address": "t2", "name": "review", "state": "live",
						"cwd": "/srv/app", "created_ms": 1700000001000,
						"status": map[string]any{"state": "blocked", "app": "codex"},
					},
				},
			}, nil
		default:
			return nil, &hctest.Error{Code: -32601, Message: "unknown method " + method, Kind: "unknown_method"}
		}
	})
}

// TestSessionsAgentHerdrCore is the C1 delivery on the CLI: `--agent herdr-core`
// lists a real core's terminals through the OpenRPC socket, and `--agent hc`
// (the binary's own name) is the same adapter.
func TestSessionsAgentHerdrCore(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	out, err := captureStdout(t, func() error {
		return Run([]string{"sessions", "--agent", "herdr-core", "--json"})
	})
	if err != nil {
		t.Fatalf("sessions --agent herdr-core: %v", err)
	}
	var sessions []struct {
		ID     string `json:"id"`
		Agent  string `json:"agent"`
		Title  string `json:"title"`
		Source string `json:"source"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &sessions); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions = %d, want 2 (%s)", len(sessions), out)
	}
	if sessions[0].ID != "t1" || sessions[0].Agent != "herdr-core" || sessions[0].Title != "build" {
		t.Fatalf("first session = %+v", sessions[0])
	}
	if sessions[0].Status != "working" || sessions[1].Status != "blocked" {
		t.Fatalf("statuses = %q/%q, want working/blocked", sessions[0].Status, sessions[1].Status)
	}

	// The alias must reach the same adapter, not a second implementation.
	aliasOut, aliasErr := captureStdout(t, func() error {
		return Run([]string{"sessions", "--agent", "hc", "--json"})
	})
	if aliasErr != nil {
		t.Fatalf("sessions --agent hc: %v", aliasErr)
	}
	if aliasOut != out {
		t.Fatalf("--agent hc output differs from --agent herdr-core:\n%s\n%s", aliasOut, out)
	}
}

// TestConnectAgentHerdrCore is the capability probe: version, features and the
// method list come from the core itself, and the unimplemented milestones are
// named instead of hidden.
func TestConnectAgentHerdrCore(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	out, err := captureStdout(t, func() error {
		return Run([]string{"connect", "--agent", "herdr-core", "--json"})
	})
	if err != nil {
		t.Fatalf("connect --agent herdr-core: %v", err)
	}
	var got struct {
		OK       bool            `json:"ok"`
		Version  string          `json:"version"`
		CoreID   string          `json:"core_id"`
		Features []string        `json:"features"`
		Methods  []string        `json:"methods"`
		Probe    map[string]bool `json:"probe"`
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
		Notes map[string]string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if !got.OK || got.Version != "0.1.21" || got.CoreID != "core-1" {
		t.Fatalf("probe = %+v", got)
	}
	if !got.Probe["terminal.list"] || !got.Probe["terminal.read"] || !got.Probe["terminal.send"] {
		t.Fatalf("probe = %v, want the core's own methods", got.Probe)
	}
	if len(got.Sessions) != 2 {
		t.Fatalf("sessions = %d, want 2", len(got.Sessions))
	}
	if !strings.Contains(got.Notes["read"], "C2") || !strings.Contains(got.Notes["send"], "C3") {
		t.Fatalf("notes = %v, want the milestones named", got.Notes)
	}
}

// TestHerdrCoreUnavailableNamesTheFix: no core is a normal state, and the exit
// is 1 with the command that starts one — not a bare transport error.
func TestHerdrCoreUnavailableNamesTheFix(t *testing.T) {
	t.Setenv("HC_SOCKET", hctest.ErrNoSocket(t))

	_, err := captureStdout(t, func() error {
		return Run([]string{"sessions", "--agent", "herdr-core", "--json"})
	})
	if err == nil {
		t.Fatal("want an error when no core answers, got nil")
	}
	if !strings.Contains(err.Error(), "hc server start") {
		t.Fatalf("error %q does not name the start command", err)
	}
	if code := ExitCode(err); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

// TestHerdrCoreTranscriptRefused: C1 cannot read a terminal. The refusal must
// name the capability, not send the person to start a core that is running.
func TestHerdrCoreTranscriptRefused(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"transcript", "--agent", "herdr-core", "--id", "t1", "--json"})
	})
	if err == nil {
		t.Fatal("want a refusal, got nil")
	}
	if !strings.Contains(err.Error(), "does not support reading") {
		t.Fatalf("error %q does not say the capability is missing", err)
	}
	if strings.Contains(err.Error(), "hc server start") {
		t.Fatalf("error %q tells the person to start a core that is running", err)
	}
}

// TestHerdrCoreSearchRefused: an empty hit list would read as "no matches", so
// an undeclared capability is a refusal that says so.
func TestHerdrCoreSearchRefused(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"search", "--agent", "herdr-core", "--q", "x"})
	})
	if err == nil || !strings.Contains(err.Error(), "does not support search") {
		t.Fatalf("search err = %v, want a capability refusal", err)
	}
}

// TestHerdrCoreIsNotHerdrTUI pins that the two runtimes stay two adapters: a
// TUI socket in HERDR_SOCKET_PATH must not make --agent herdr-core answer, and
// a core socket must not make --agent herdr answer.
func TestHerdrCoreIsNotHerdrTUI(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)
	// The TUI transport looks at these; neither points anywhere real, so a TUI
	// call has to fail on its own instead of borrowing the core's socket.
	t.Setenv("HERDR_SOCKET_PATH", hctest.ErrNoSocket(t))
	t.Setenv("HERDR_SOCKET", "")
	t.Setenv("HERDR_SESSION", "")
	// A TUI binary that cannot answer either: with both channels dead, the only
	// way `--agent herdr` could succeed is by borrowing the core's socket.
	t.Setenv("HERDR_BIN", "/bin/false")

	if _, err := captureStdout(t, func() error {
		return Run([]string{"sessions", "--agent", "herdr", "--json"})
	}); err == nil {
		t.Fatal("--agent herdr answered with a herdr-core socket present")
	}
}
