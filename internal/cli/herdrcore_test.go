package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent/herdr"
	coreagent "github.com/vst93/roost/internal/agent/herdrcore"
	"github.com/vst93/roost/internal/herdrcore/hctest"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// hcCore is a fake herdr-core with two terminals and the method list a real
// hc 0.1.21 advertises. `terminal.read` answers a real screen; a terminal it
// does not know is a not_found error with hc's own hint.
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
		case "terminal.get":
			// C3: the workspace check reads the terminal's labels from the core.
			var p struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(params, &p)
			if p.Terminal != "t1" && p.Terminal != "t2" {
				return nil, &hctest.Error{
					Code: -32000, Message: "no terminal \"" + p.Terminal + "\"",
					Kind: "not_found", Hint: "see `hc ls --all`",
				}
			}
			labels := map[string]string{}
			if p.Terminal == "t1" {
				// t1 is the probe terminal; t2 belongs to the user.
				labels["roost-workspace"] = "ws-probe"
			}
			return map[string]any{
				"address": p.Terminal, "name": "build", "state": "live", "labels": labels,
			}, nil
		case "terminal.send":
			// hc 0.1.21's SendResult with wait (docs/M151-C3.md §2.1).
			var p struct {
				Terminal string `json:"terminal"`
				Text     string `json:"text"`
			}
			_ = json.Unmarshal(params, &p)
			return map[string]any{
				"started": true, "status": "idle", "turn": 0,
				"wait": map[string]any{
					"terminal": p.Terminal, "ended": true, "reason": "status",
					"status": "done", "turn": 1, "exit_code": nil,
				},
			}, nil
		case "terminal.interrupt":
			// C6: hc 0.1.21's InterruptResult (docs/M187-C6.md §2).
			var p struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(params, &p)
			if p.Terminal != "t1" && p.Terminal != "t2" {
				return nil, &hctest.Error{
					Code: -32000, Message: "no terminal \"" + p.Terminal + "\"",
					Kind: "not_found", Hint: "see `hc ls --all`",
				}
			}
			return map[string]any{"key": "ctrl+c", "outcome": "stopped"}, nil
		case "terminal.read":
			var p struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(params, &p)
			if p.Terminal != "t1" && p.Terminal != "t2" {
				// hc 0.1.21's shape for an unknown terminal (measured).
				return nil, &hctest.Error{
					Code: -32000, Message: "no terminal \"" + p.Terminal + "\"",
					Kind: "not_found", Hint: "see `hc ls --all`",
				}
			}
			// hc 0.1.21's shape (docs/M150-C2.md §2.1).
			return map[string]any{
				"text":     "reviewer ready\nno findings yet\n",
				"complete": true,
				"how":      "history",
				"why":      nil,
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
	// C2 made read real, C3 made send real: the note has to say *how* send is
	// gated, because "send: supported" alone would read as "any terminal".
	if !strings.Contains(got.Notes["read"], "snapshot") {
		t.Fatalf("notes = %v, want read to say what a screen dump is", got.Notes)
	}
	if !strings.Contains(got.Notes["send"], "roost-workspace") {
		t.Fatalf("notes = %v, want send's gate named", got.Notes)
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

// TestHerdrCoreTranscript is the C2 delivery on the CLI: `transcript --agent
// herdr-core` reads a terminal's screen through `terminal.read`, and the event
// carries what the text is (a snapshot) instead of an invented role or time.
func TestHerdrCoreTranscript(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	out, err := captureStdout(t, func() error {
		return Run([]string{"transcript", "--agent", "herdr-core", "--id", "t2", "--json"})
	})
	if err != nil {
		t.Fatalf("transcript --agent herdr-core: %v", err)
	}
	var events []struct {
		ID   int64  `json:"id"`
		Text string `json:"text"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(out), &events); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want one snapshot event: %s", len(events), out)
	}
	if !strings.Contains(events[0].Text, "reviewer ready") {
		t.Fatalf("event text %q does not carry the screen", events[0].Text)
	}
	if !strings.Contains(events[0].Text, "snapshot") {
		t.Fatalf("event text %q does not say the text is a snapshot", events[0].Text)
	}
	if !strings.Contains(events[0].Text, "terminal t2") {
		t.Fatalf("event text %q does not name the terminal", events[0].Text)
	}

	// The cursor saturates: a screen is not a log, so the second read is empty
	// rather than the same text again (which would duplicate on every poll).
	out, err = captureStdout(t, func() error {
		return Run([]string{"transcript", "--agent", "herdr-core", "--id", "t2", "--since-id", "1", "--json"})
	})
	if err != nil {
		t.Fatalf("second transcript: %v", err)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("second read = %q, want an empty list", strings.TrimSpace(out))
	}
}

// A core that answers "no terminal" is running: the start hint would send the
// person to fix something that is already up, and the error says what was
// searched instead (D0 rule 8).
func TestHerdrCoreReadFailureIsNotAStartProblem(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"transcript", "--agent", "herdr-core", "--id", "t99", "--json"})
	})
	if err == nil {
		t.Fatal("want the core's refusal, got nil")
	}
	if strings.Contains(err.Error(), "hc server start") {
		t.Fatalf("error %q tells the person to start a core that answered", err)
	}
	if !strings.Contains(err.Error(), "no terminal") || !strings.Contains(err.Error(), "hc ls") {
		t.Fatalf("error %q does not carry the id and what was searched", err)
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

// TestSendAgentHerdrCoreWithoutProbeWorkspaceRefusesBeforeIO is C3's first line:
// a `send --agent herdr-core` that names no workspace must fail before an
// adapter is opened, so a mistaken invocation types nothing anywhere.
func TestSendAgentHerdrCoreWithoutProbeWorkspaceRefusesBeforeIO(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"send", "--agent", "herdr-core", "--id", "t1", "--text", "hi"})
	})
	if err == nil {
		t.Fatal("send: want a refusal without --probe-workspace, got nil")
	}
	if !strings.Contains(err.Error(), "--probe-workspace") || !strings.Contains(err.Error(), "roost-workspace") {
		t.Fatalf("err = %v, want the flag and the label named", err)
	}
	if frames := core.Frames(); len(frames) != 0 {
		t.Fatalf("frames = %v, want no I/O before the refusal", frames)
	}
}

// TestSendAgentHerdrCoreDeliversOneTurn is C3 on the CLI: the flag reaches the
// adapter, the workspace check passes for the labelled terminal, and the answer
// is the program's screen.
func TestSendAgentHerdrCoreDeliversOneTurn(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	out, err := captureStdout(t, func() error {
		return Run([]string{"send", "--agent", "herdr-core", "--id", "t1", "--text", "2+2?",
			"--probe-workspace", "ws-probe", "--json"})
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var events []proto.SendEvent
	if err := json.Unmarshal([]byte(out), &events); err != nil {
		t.Fatalf("send --json: %v (out=%q)", err, out)
	}
	if len(events) != 3 {
		t.Fatalf("events = %d (%s), want 3", len(events), out)
	}
	if events[0].Type != proto.EventUserMessage || events[0].Text != "2+2?" {
		t.Fatalf("event[0] = %+v, want the typed text", events[0])
	}
	if !strings.Contains(events[1].Text, "[terminal] ") {
		t.Fatalf("event[1].text = %q, want the screen marker", events[1].Text)
	}
	// The wire order is the gate: the workspace is read from the core before the
	// text is typed.
	var order []string
	for _, f := range core.Frames() {
		switch {
		case strings.Contains(f, "terminal.get"):
			order = append(order, "get")
		case strings.Contains(f, "terminal.send"):
			order = append(order, "send")
		}
	}
	if strings.Join(order, ",") != "get,send" {
		t.Fatalf("frames = %v, want the workspace checked before the send", order)
	}
}

// TestSendAgentHerdrCoreRefusesTheUsersTerminal: the terminal the core reports
// without the probe label is refused, and nothing is typed into it.
func TestSendAgentHerdrCoreRefusesTheUsersTerminal(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"send", "--agent", "herdr-core", "--id", "t2", "--text", "hi",
			"--probe-workspace", "ws-probe"})
	})
	if err == nil || !strings.Contains(err.Error(), "not the probe workspace") {
		t.Fatalf("err = %v, want the workspace mismatch named", err)
	}
	for _, f := range core.Frames() {
		if strings.Contains(f, "terminal.send") {
			t.Fatalf("frames = %v, want no send to the user's terminal", core.Frames())
		}
	}
}

// TestServeHerdrCoreWithoutProbeWorkspaceDoesNotAdvertiseSend is C3's hub half:
// a hub whose core has no probe workspace must report send:false instead of
// offering a composer that can only fail (the same rule as M146 for the TUI).
func TestServeHerdrCoreWithoutProbeWorkspaceDoesNotAdvertiseSend(t *testing.T) {
	a, err := coreagent.Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	hb, _ := servedBackend(context.Background(), a)
	if hb.Sender != nil {
		t.Fatalf("a hub with no --herdr-core-probe-workspace was wired as a sender (%T)", hb.Sender)
	}

	if err := applyCoreProbeWorkspace([]servedAgent{{name: "herdr-core", a: a}}, " ws-probe "); err != nil {
		t.Fatalf("applyCoreProbeWorkspace: %v", err)
	}
	hb, _ = servedBackend(context.Background(), a)
	if hb.Sender == nil {
		t.Fatal("a hub with --herdr-core-probe-workspace was not wired as a sender")
	}
	if ws, writable := a.Scope(); !writable || ws != "ws-probe" {
		t.Fatalf("Scope = (%q, %v), want the trimmed ws-probe and writable", ws, writable)
	}
}

// TestServeRefusesCoreProbeWorkspaceWithoutCore: a flag that would do nothing is
// refused, not ignored.
func TestServeRefusesCoreProbeWorkspaceWithoutCore(t *testing.T) {
	err := applyCoreProbeWorkspace(nil, "ws-probe")
	if err == nil || !strings.Contains(err.Error(), "no herdr-core agent is served") {
		t.Fatalf("err = %v, want the flag refused", err)
	}
}

// TestServeCoreProbeWorkspaceIsNotTheTUIWorkspace: the two runtimes' flags are
// not interchangeable, and passing one must not silently scope the other.
func TestServeCoreProbeWorkspaceIsNotTheTUIWorkspace(t *testing.T) {
	tui, err := herdr.Open("")
	if err != nil {
		t.Fatalf("herdr.Open: %v", err)
	}
	if err := applyCoreProbeWorkspace([]servedAgent{{name: "herdr", a: tui}}, "ws-probe"); err == nil {
		t.Fatal("a herdr TUI adapter was scoped by the herdr-core flag")
	}
	if strings.TrimSpace(tui.ProbeWorkspace) != "" {
		t.Fatalf("tui.ProbeWorkspace = %q, want untouched", tui.ProbeWorkspace)
	}
}

// TestServePutsBothHerdrRuntimesOnTheWire is C4's hub half: one hub can serve the
// TUI's socket and the core at once, and /api/v1/agents must say which runtime
// each adapter is — the names differ by a suffix, the programs do not share a
// byte of state, and a client that cannot tell them apart would type into the
// wrong one (docs/M152-C4.md).
func TestServePutsBothHerdrRuntimesOnTheWire(t *testing.T) {
	core, err := coreagent.Open("")
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	tui, err := herdr.Open("/bin/true")
	if err != nil {
		t.Fatalf("Open herdr: %v", err)
	}
	// The two probe workspaces are different coordinates: a core terminal has a
	// label, a TUI pane has a workspace id. Naming both is what a dual hub does.
	if err := applyProbeWorkspace([]servedAgent{{name: "herdr", a: tui}}, "ws-tui"); err != nil {
		t.Fatalf("applyProbeWorkspace: %v", err)
	}
	if err := applyCoreProbeWorkspace([]servedAgent{{name: "herdr-core", a: core}}, "ws-core"); err != nil {
		t.Fatalf("applyCoreProbeWorkspace: %v", err)
	}

	hb, _ := servedBackend(context.Background(), tui)
	hbc, _ := servedBackend(context.Background(), core)
	if hb.Runtime != "tui" || hbc.Runtime != "core" {
		t.Fatalf("runtimes = %q / %q, want tui / core", hb.Runtime, hbc.Runtime)
	}
	// The word is the adapter's, so it is on the adapter too — one place, and a
	// hub cannot drift from it.
	if tui.Runtime() != "tui" || core.Runtime() != "core" {
		t.Fatalf("adapter runtimes = %q / %q", tui.Runtime(), core.Runtime())
	}
}

// TestInterruptAgentHerdrCoreWithoutProbeWorkspaceRefusesBeforeIO is C6's first
// line on the CLI: a stop names a write, so a `interrupt --agent herdr-core` that
// names no workspace must fail before an adapter is opened — otherwise the
// refusal would come from the adapter after discovery, which reads as "the core
// is unreachable" instead of "you did not say where".
func TestInterruptAgentHerdrCoreWithoutProbeWorkspaceRefusesBeforeIO(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"interrupt", "--agent", "herdr-core", "--id", "t1"})
	})
	if err == nil {
		t.Fatal("interrupt: want a refusal without --probe-workspace, got nil")
	}
	if !strings.Contains(err.Error(), "--probe-workspace") || !strings.Contains(err.Error(), "roost-workspace") {
		t.Fatalf("err = %v, want the flag and the label named", err)
	}
	if frames := core.Frames(); len(frames) != 0 {
		t.Fatalf("frames = %v, want no I/O before the refusal", frames)
	}
}

// TestInterruptAgentHerdrCoreStopsTheProbeTerminal is C6 on the CLI: the flag
// reaches the adapter, the gate passes for the labelled terminal, and the CLI
// says the stop happened.
func TestInterruptAgentHerdrCoreStopsTheProbeTerminal(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	out, err := captureStdout(t, func() error {
		return Run([]string{"interrupt", "--agent", "herdr-core", "--id", "t1", "--probe-workspace", "ws-probe"})
	})
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	var res struct {
		OK        bool   `json:"ok"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	if !res.OK || res.SessionID != "t1" {
		t.Fatalf("res = %+v, want ok for t1", res)
	}
	var interrupted bool
	for _, frame := range core.Frames() {
		if strings.Contains(frame, `"terminal.interrupt"`) {
			interrupted = true
			if !strings.Contains(frame, `"terminal":"t1"`) {
				t.Fatalf("frame = %s, want t1", frame)
			}
		}
	}
	if !interrupted {
		t.Fatalf("frames = %v, want a terminal.interrupt call", core.Frames())
	}
}

// TestInterruptAgentHerdrCoreRefusesTheUsersTerminal: t2 is live but carries no
// roost-workspace label, so the CLI must refuse without pressing anything.
func TestInterruptAgentHerdrCoreRefusesTheUsersTerminal(t *testing.T) {
	core := hcCore(t)
	t.Setenv("HC_SOCKET", core.Path)

	_, err := captureStdout(t, func() error {
		return Run([]string{"interrupt", "--agent", "herdr-core", "--id", "t2", "--probe-workspace", "ws-probe"})
	})
	if err == nil {
		t.Fatal("interrupt on the user's terminal: want a refusal, got nil")
	}
	if !strings.Contains(err.Error(), "not the probe workspace") {
		t.Fatalf("err = %v, want the workspace refusal", err)
	}
	for _, frame := range core.Frames() {
		if strings.Contains(frame, `"terminal.interrupt"`) {
			t.Fatalf("frame = %s: a refused stop must not press anything", frame)
		}
	}
}

// TestServeAdvertisesNewOnlyWhereTheAdapterCan is M216-U15's wiring half: the
// `new` bit must come from the adapter's own CapNew, not from the fact that a
// composer exists. Both herdr runtimes can send into something that already
// exists and neither can start one (the TUI types into a pane, the core refuses
// to create a terminal in the user's workspace), so both must report
// `send:true, new:false` — the pair that lets a window draw a composer and no
// "new conversation" control.
func TestServeAdvertisesNewOnlyWhereTheAdapterCan(t *testing.T) {
	tui, err := herdr.Open("/bin/true")
	if err != nil {
		t.Fatalf("Open herdr: %v", err)
	}
	if err := applyProbeWorkspace([]servedAgent{{name: "herdr", a: tui}}, "ws-tui"); err != nil {
		t.Fatalf("applyProbeWorkspace: %v", err)
	}
	hb, _ := servedBackend(context.Background(), tui)
	if hb.Sender == nil {
		t.Fatal("herdr with a probe workspace was not wired as a sender")
	}
	n, ok := hb.Newer.(hub.Newer)
	if !ok {
		t.Fatal("herdr: the hub was given no Newer, so the wire cannot say new:false")
	}
	if n.StartsSessions() {
		t.Error("herdr: StartsSessions = true, but --new is refused by the adapter")
	}

	core, err := coreagent.Open("")
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	if err := applyCoreProbeWorkspace([]servedAgent{{name: "herdr-core", a: core}}, "ws-core"); err != nil {
		t.Fatalf("applyCoreProbeWorkspace: %v", err)
	}
	hbc, _ := servedBackend(context.Background(), core)
	if hbc.Sender == nil {
		t.Fatal("herdr-core with a probe workspace was not wired as a sender")
	}
	nc, ok := hbc.Newer.(hub.Newer)
	if !ok {
		t.Fatal("herdr-core: the hub was given no Newer")
	}
	if nc.StartsSessions() {
		t.Error("herdr-core: StartsSessions = true, but --new is refused by the adapter")
	}
}
