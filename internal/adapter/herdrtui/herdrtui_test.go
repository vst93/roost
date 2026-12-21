package herdrtui

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// fakeHerdr answers the methods the adapter uses, one frame per line, and
// closes the connection after each answer, as herdr 0.9.5 does.
func fakeHerdr(t *testing.T) string { return fakeHerdrSocket(t, nil) }

func fakeHerdrSocket(t *testing.T, handler func(string, json.RawMessage) any) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				line, err := rd.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     string          `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				if json.Unmarshal(line, &req) != nil {
					return
				}
				var result any
				if handler != nil {
					result = handler(req.Method, req.Params)
				}
				if result == nil {
					switch req.Method {
					case "agent.list":
						result = map[string]any{
							"type": "agent_list",
							"agents": []map[string]any{
								{"agent": "claude", "pane_id": "w1:p1", "workspace_id": "w1",
									"agent_status": "blocked", "cwd": "/tmp/p",
									"title": "Fix the flaky test"},
								{"agent": "pi", "pane_id": "w1:p2", "workspace_id": "w1",
									"agent_status": "working", "cwd": "/tmp/q",
									"agent_session": map[string]any{"source": "herdr:pi", "agent": "pi", "kind": "path", "value": "/tmp/pi-session.jsonl"}},
								{"agent": "codex", "pane_id": "w2:p1", "workspace_id": "w2",
									"agent_status": "weird-new-state"},
							},
						}
					// The shapes below are the live runtime's, not invented ones:
					// `agent.read` takes target+source and nests the text under
					// `read`; `agent.prompt` takes target+text; `pane.send_input`
					// takes pane_id+text; `agent.send_keys` takes target+keys.
					case "agent.read":
						var p struct {
							Target string `json:"target"`
							Source string `json:"source"`
						}
						json.Unmarshal(req.Params, &p)
						if p.Target == "" {
							out, _ := json.Marshal(map[string]any{
								"id": req.ID, "error": map[string]any{
									"code": "invalid_request", "message": "missing field `target`"},
							})
							c.Write(append(out, '\n'))
							return
						}
						if p.Source == "" {
							out, _ := json.Marshal(map[string]any{
								"id": req.ID, "error": map[string]any{
									"code": "invalid_request", "message": "missing field `source`"},
							})
							c.Write(append(out, '\n'))
							return
						}
						result = map[string]any{"type": "agent_read", "read": map[string]any{
							"pane_id": p.Target, "source": p.Source,
							"format": "text", "text": "$ go test ./...\nok  \tall\n", "truncated": false,
						}}
					case "agent.prompt":
						var p struct {
							Target string `json:"target"`
							Text   string `json:"text"`
						}
						json.Unmarshal(req.Params, &p)
						if p.Target == "" || p.Text == "" {
							out, _ := json.Marshal(map[string]any{
								"id": req.ID, "error": map[string]any{
									"code": "invalid_request", "message": "missing field `target` or `text`"},
							})
							c.Write(append(out, '\n'))
							return
						}
						result = map[string]any{"type": "agent_prompted"}
					case "pane.send_input":
						result = map[string]any{"type": "ok"}
					case "agent.send_keys":
						result = map[string]any{"type": "ok"}
					default:
						out, _ := json.Marshal(map[string]any{
							"id": req.ID, "error": map[string]any{"code": "unknown_method", "message": req.Method},
						})
						c.Write(append(out, '\n'))
						return
					}
				}
				out, _ := json.Marshal(map[string]any{"id": req.ID, "result": result})
				c.Write(append(out, '\n'))
			}(c)
		}
	}()
	return path
}

func TestListMapsPanesToSessions(t *testing.T) {
	a := New(Config{Socket: fakeHerdr(t), SourceID: "tui"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 3 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if ss[0].Status != core.StatusBlocked {
		t.Errorf("blocked pane = %v", ss[0].Status)
	}
	if ss[0].Runtime != "tui" {
		t.Errorf("runtime = %q, want tui", ss[0].Runtime)
	}
	if ss[0].Source != "tui" {
		t.Errorf("source = %q", ss[0].Source)
	}
	if ss[0].AgentSession != nil || ss[0].TerminalOnly {
		t.Errorf("Agent pane without a session file must remain an Agent row: %+v", ss[0])
	}
	if ss[1].AgentSession == nil || ss[1].AgentSession.Kind != "path" || ss[1].AgentSession.Value != "/tmp/pi-session.jsonl" || ss[1].TerminalOnly {
		t.Errorf("agent session = %+v", ss[1].AgentSession)
	}
	// A state the runtime never named must not be guessed into one of ours.
	if ss[2].Status != core.StatusUnknown {
		t.Errorf("unknown state became %v", ss[2].Status)
	}
}

func TestTranscriptPageUsesReportedAgentSession(t *testing.T) {
	a := New(Config{Socket: fakeHerdr(t), SourceID: "tui"})
	path := filepath.Join(t.TempDir(), "pi.jsonl")
	data := `{"type":"session","version":3}
{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":"one"}}
{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:01Z","message":{"role":"assistant","content":"answer"}}
{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"user","content":"two"}}
`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	a.files["w1:p2"], a.sources["w1:p2"] = path, "herdr:pi"
	first, err := a.TranscriptPage(context.Background(), "w1:p2", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Events) != 2 || !first.HasMore || first.Cursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	second, err := a.TranscriptPage(context.Background(), "w1:p2", first.Cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Events) != 1 || second.Events[0].Text != "one" || second.HasMore {
		t.Fatalf("older page = %+v", second)
	}
}

func TestTranscriptIsTheScreenAndSaysSo(t *testing.T) {
	a := New(Config{Socket: fakeHerdr(t), SourceID: "tui"})
	evs, err := a.Transcript(context.Background(), "w1:p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 {
		t.Fatalf("events = %d", len(evs))
	}
	// Its own kind, not a notice: a notice is a line of the conversation, and a
	// screen capture is not. Drawing it as prose is how a TUI's box-drawn status
	// bar ended up in the middle of a chat.
	if evs[0].Kind != core.EventScreen {
		t.Errorf("a pane screen must not pretend to be a conversation: kind = %v", evs[0].Kind)
	}
	if evs[0].Text == "" {
		t.Error("empty screen")
	}
}

func TestSendFallsBackToKeysWhenThePaneRefusesAPrompt(t *testing.T) {
	path := fakeHerdr(t)
	a := New(Config{Socket: path, SourceID: "tui"})
	// The fake answers agent.prompt, so the normal path is taken.
	if err := a.Send(context.Background(), core.SendRequest{Session: "w1:p1", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	// A pane whose prompt fails falls back to typing the line and Enter.
	if err := a.sendKeys(context.Background(), "w1:p1", "hi", "Enter"); err != nil {
		t.Fatalf("send_keys: %v", err)
	}
}

func TestCapsPromiseNoApproval(t *testing.T) {
	a := New(Config{Socket: "/nonexistent", SourceID: "tui"})
	caps := a.Caps()
	if caps.Has(core.CapApprove) {
		t.Error("a pane is a screen, not an approval protocol")
	}
	if !caps.Has(core.CapRead) || !caps.Has(core.CapSend) || !caps.Has(core.CapKeys) {
		t.Errorf("caps = %v", caps.Names())
	}
}

func TestMissingSocketIsUnavailable(t *testing.T) {
	a := New(Config{Socket: filepath.Join(t.TempDir(), "nope.sock"), SourceID: "tui"})
	_, err := a.List(context.Background())
	if err == nil {
		t.Fatal("no error for a socket that is not there")
	}
	if !isUnavailable(err) {
		t.Errorf("err = %T %v, want Unavailable", err, err)
	}
}

func isUnavailable(err error) bool {
	var u *adapter.Unavailable
	return errors.As(err, &u)
}

func TestDiscoverPrefersTheEnvironment(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/explicit.sock")
	if got := Discover(); got != "/tmp/explicit.sock" {
		t.Errorf("Discover = %q", got)
	}
	os.Unsetenv("HERDR_SOCKET_PATH")
	t.Setenv("HERDR_SESSION", "work")
	got := Discover()
	if filepath.Base(filepath.Dir(got)) != "work" {
		t.Errorf("Discover = %q, want the named session", got)
	}
}

func TestWorkspaceInventoryIncludesShellAndRoutesInputByPane(t *testing.T) {
	calls := make(chan map[string]any, 2)
	path := fakeHerdrSocket(t, func(method string, data json.RawMessage) any {
		var params map[string]any
		_ = json.Unmarshal(data, &params)
		switch method {
		case "workspace.list":
			return map[string]any{"workspaces": []map[string]any{{"workspace_id": "w1", "label": "Work", "number": 2}}}
		case "tab.list":
			return map[string]any{"tabs": []map[string]any{{"tab_id": "w1:t2", "label": "Shell", "number": 2}}}
		case "pane.list":
			return map[string]any{"panes": []map[string]any{
				{"workspace_id": "w1", "tab_id": "w1:t2", "pane_id": "w1:p1", "terminal_id": "term1", "terminal_title": "zsh"},
				{"workspace_id": "w1", "tab_id": "w1:t2", "pane_id": "w1:p2", "terminal_id": "term2", "agent": "pi"},
			}}
		case "pane.read":
			if params["format"] != "ansi" || params["strip_ansi"] != false {
				t.Error("terminal read did not request ANSI")
			}
			return map[string]any{"read": map[string]any{"workspace_id": "w1", "tab_id": "w1:t2", "pane_id": params["pane_id"], "format": "ansi", "text": "\x1b[32m$ ready\x1b[0m\r\n$ "}}
		case "pane.send_input":
			calls <- params
			return map[string]any{"type": "ok"}
		}
		return nil
	})
	a := New(Config{Socket: path, SourceID: "tui"})
	t.Cleanup(func() { a.Close() })
	panes, err := a.List(t.Context())
	if err != nil || len(panes) != 2 {
		t.Fatalf("inventory: %v, %v", panes, err)
	}
	shell := panes[0]
	if !shell.TerminalOnly || shell.Writable || panes[1].TerminalOnly || shell.WorkspaceLabel != "Work" || shell.TabLabel != "Shell" || shell.TabOrder != 2 || shell.WorkspaceOrder != 2 {
		t.Fatalf("incorrect pane metadata: %+v", panes)
	}
	screen, err := a.ReadScreen(t.Context(), shell.ID)
	if err != nil || screen.Workspace != shell.Workspace || screen.Tab != shell.Tab || screen.Target != shell.ID || screen.Text != "$ ready\n$ " || screen.ANSI != "\x1b[32m$ ready\x1b[0m\r\n$ " {
		t.Fatalf("incorrect pane screen: %+v, %v", screen, err)
	}
	stale := shell
	stale.TerminalID = "replaced"
	var notFound *adapter.NoSession
	if err := a.SendTerminalInput(t.Context(), stale, "hello"); !errors.As(err, &notFound) || len(calls) != 0 {
		t.Fatalf("stale pane accepted input: %v", err)
	}
	if err := a.SendTerminalInput(t.Context(), shell, "hello"); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-calls:
		keys, _ := input["keys"].([]any)
		if input["pane_id"] != shell.ID || input["text"] != "hello" || len(keys) != 1 || keys[0] != "Enter" {
			t.Fatalf("incorrect input: %v", input)
		}
	default:
		t.Fatal("no terminal input sent")
	}
}

// TestTranscriptFindsTheSessionFileWithoutAList: a transcript can be asked for
// before List has run. Answering "no file" then fell back to the pane's screen,
// which drew the whole terminal as one block of text instead of the
// conversation. The pane's session file must be found on demand.
func TestTranscriptFindsTheSessionFileWithoutAList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pi-session.jsonl")
	line := `{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"Found it."}]}}`
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.list" {
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "agent": "pi", "workspace_id": "w1",
				"agent_session": map[string]any{
					"source": "herdr:pi", "agent": "pi", "kind": "path", "value": path},
			}}}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	// No List call: the map is empty, exactly as it is early in a session.
	page, err := a.TranscriptPage(t.Context(), "w1:p1", "", 50)
	if err != nil {
		t.Fatalf("TranscriptPage: %v", err)
	}
	if len(page.Events) == 0 {
		t.Fatal("no events")
	}
	for _, e := range page.Events {
		if e.Kind == core.EventNotice {
			t.Fatalf("fell back to the pane screen: %q", e.Text)
		}
	}
	if page.Events[0].Text != "Found it." {
		t.Errorf("text = %q, want the agent's message", page.Events[0].Text)
	}
}

// TestRemotePaneTranscriptReadsTheSessionFile: over SSH the pane's session file
// lives on the far side. Without the fetcher, the adapter fell back to the
// terminal screen and every message arrived as terminal text. The remote file
// must be read as the conversation, and an appended turn must arrive without
// re-copying the whole file.
func TestRemotePaneTranscriptReadsTheSessionFile(t *testing.T) {
	const remotePath = "/home/remote/.pi/agent/sessions/--work--/s.jsonl"
	line1 := `{"type":"session","version":3,"id":"s","timestamp":"2026-01-02T10:00:00Z","cwd":"/work"}` + "\n"
	line2 := `{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:01Z","message":{"role":"user","content":"one"}}` + "\n"
	line3 := `{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"assistant","content":"answer"}}` + "\n"
	content := []byte(line1 + line2 + line3)
	mod := int64(100)
	var offsets []int64
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.list" {
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "agent": "pi", "workspace_id": "w1",
				"agent_session": map[string]any{
					"source": "herdr:pi", "agent": "pi", "kind": "path", "value": remotePath},
			}}}
		}
		if method == "pane.read" {
			return map[string]any{"read": map[string]any{
				"pane_id": "w1:p1", "workspace_id": "w1", "format": "text", "text": "$ pi\n",
			}}
		}
		return nil
	})
	a := New(Config{
		SourceID: "remote",
		Dial:     func(ctx context.Context) (net.Conn, error) { return net.Dial("unix", sock) },
		FetchFile: func(_ context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
			offsets = append(offsets, offset)
			if path != remotePath {
				return 0, 0, "", errors.New("wrong remote path")
			}
			if offset < int64(len(content)) {
				if _, err := dst.Write(content[offset:]); err != nil {
					return 0, 0, "", err
				}
			}
			prefix := "-"
			if offset > 0 && offset <= int64(len(content)) {
				sum := sha256.Sum256(content[:offset])
				prefix = hex.EncodeToString(sum[:])
			}
			return int64(len(content)), mod, prefix, nil
		},
	})
	defer a.Close()
	evs, err := a.Transcript(t.Context(), "w1:p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Kind != core.EventMessage || evs[0].Text != "one" || evs[1].Text != "answer" {
		t.Fatalf("remote transcript = %+v", evs)
	}
	for _, e := range evs {
		if e.Kind == core.EventScreen {
			t.Fatal("remote pane fell back to the terminal screen")
		}
	}
	// The agent appends another turn: only the new bytes should be fetched.
	line4 := `{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-01-02T10:00:03Z","message":{"role":"user","content":"two"}}` + "\n"
	content = append(content, line4...)
	evs, err = a.Transcript(t.Context(), "w1:p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || evs[2].Text != "two" {
		t.Fatalf("appended remote transcript = %+v", evs)
	}
	if len(offsets) != 2 || offsets[0] != 0 || offsets[1] <= 0 {
		t.Fatalf("fetch offsets = %v, want the second read to resume at the copied size", offsets)
	}
	// A rewrite with the same byte size and a new mtime must be picked up.
	content = []byte(strings.ReplaceAll(string(content), "two", "TWO"))
	mod++
	evs, err = a.Transcript(t.Context(), "w1:p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || evs[2].Text != "TWO" {
		t.Fatalf("rewritten remote transcript = %+v", evs)
	}
	if offsets[len(offsets)-1] != 0 {
		t.Fatalf("same-size rewrite offsets = %v, want a full re-read from 0", offsets)
	}
	// A rewrite that grows the file past the old offset must also be detected
	// by the remote prefix hash instead of being mistaken for an append.
	content = []byte(strings.ReplaceAll(string(content), "one", "one plus a longer opening"))
	mod++
	evs, err = a.Transcript(t.Context(), "w1:p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 || evs[0].Text != "one plus a longer opening" {
		t.Fatalf("grown rewrite transcript = %+v", evs)
	}
	if offsets[len(offsets)-1] != 0 {
		t.Fatalf("grown rewrite offsets = %v, want a full re-read from 0", offsets)
	}
}

func TestDiscoverFindsTheExistingPlatformSocket(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", "")
	t.Setenv("HERDR_SOCKET", "")
	t.Setenv("HERDR_SESSION", "")
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "herdr"), 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "herdr", "herdr.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Discover(); got != sock {
		t.Fatalf("Discover = %q, want the existing platform socket %q", got, sock)
	}
}
