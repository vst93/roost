package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// --- fake herdr socket ---------------------------------------------------

// socketReply is what the fake answers to one method.
type socketReply struct {
	Result  any
	Code    string
	Message string
}

// fakeSocket is a stand-in for herdr's socket API: newline-delimited JSON-RPC
// 2.0, one frame per line, connection closed after each answer — the shape
// measured on herdr 0.9.5 (docs/M6-H2.md §2.2).
type fakeSocket struct {
	path   string
	handle func(method string, params json.RawMessage) socketReply

	mu     sync.Mutex
	frames []string
	conns  []net.Conn
}

func startFakeSocket(t *testing.T, handle func(method string, params json.RawMessage) socketReply) *fakeSocket {
	t.Helper()
	dir, err := os.MkdirTemp("", "hsock")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	s := &fakeSocket{path: path, handle: handle}
	var wg sync.WaitGroup
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			s.track(nc)
			wg.Add(1)
			go func(nc net.Conn) {
				defer wg.Done()
				defer nc.Close()
				line, err := bufio.NewReader(nc).ReadBytes('\n')
				if err != nil && len(line) == 0 {
					return
				}
				s.record(strings.TrimSpace(string(line)))
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				_ = json.Unmarshal(line, &req)
				var id string
				if err := json.Unmarshal(req.ID, &id); err != nil {
					id = "" // integer id: herdr answers with an empty id
					req.Method = ""
				}
				var reply socketReply
				if id == "" && req.Method == "" {
					reply = socketReply{Code: "invalid_request", Message: "invalid request: invalid type: expected a string"}
				} else {
					reply = s.handle(req.Method, req.Params)
				}
				frame := map[string]any{"id": id}
				if reply.Code != "" {
					frame["error"] = map[string]any{"code": reply.Code, "message": reply.Message}
				} else {
					frame["result"] = reply.Result
				}
				out, _ := json.Marshal(frame)
				_, _ = nc.Write(append(out, '\n'))
			}(nc)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		s.closeAll()
		wg.Wait()
	})
	return s
}

func (s *fakeSocket) track(nc net.Conn) {
	s.mu.Lock()
	s.conns = append(s.conns, nc)
	s.mu.Unlock()
}

func (s *fakeSocket) closeAll() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, nc := range conns {
		_ = nc.Close()
	}
}

func (s *fakeSocket) record(frame string) {
	s.mu.Lock()
	s.frames = append(s.frames, frame)
	s.mu.Unlock()
}

func (s *fakeSocket) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.frames))
	copy(out, s.frames)
	return out
}

// methods returns the method name of every frame the fake received, in order.
func (s *fakeSocket) methods(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, frame := range s.seen() {
		var req struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(frame), &req); err != nil {
			t.Fatalf("bad frame %q: %v", frame, err)
		}
		out = append(out, req.Method)
	}
	return out
}

// newSocketAdapter points the adapter at the fake socket and at a CLI that must
// never be used (the fake CLI records every invocation).
func newSocketAdapter(t *testing.T, srv *fakeSocket) (*Adapter, string) {
	t.Helper()
	t.Setenv("HERDR_SOCKET_PATH", srv.path)
	bin, err := filepath.Abs("testdata/fake-herdr.sh")
	if err != nil {
		t.Fatalf("abs fake-herdr: %v", err)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatalf("chmod fake-herdr: %v", err)
	}
	calls := filepath.Join(t.TempDir(), "cli-calls")
	t.Setenv("FAKE_HERDR_CALLS", calls)
	return &Adapter{BinPath: bin}, calls
}

// agentJSONInWorkspace is agentJSON with the pane placed in another workspace:
// agentJSON always reports w3B (the user's workspace on this machine).
func agentJSONInWorkspace(ws, agent, status, pane string) string {
	return strings.Replace(agentJSON(agent, status, pane, "/tmp/roost-probe", "π - roost-probe", "herdr:pi", "path", "/tmp/probe.jsonl", 1),
		`"workspace_id":"w3B"`, `"workspace_id":"`+ws+`"`, 1)
}

// --- ① list over the socket ----------------------------------------------

func TestListOverSocket(t *testing.T) {
	srv := startFakeSocket(t, func(method string, params json.RawMessage) socketReply {
		if method != "agent.list" {
			return socketReply{Code: "invalid_request", Message: "unexpected method " + method}
		}
		var env listEnvelope
		_ = json.Unmarshal([]byte(listJSON(realPiEntry)), &env)
		return socketReply{Result: listResult{Agents: env.Result.Agents, Type: "agent_list"}}
	})
	a, calls := newSocketAdapter(t, srv)

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("want 1 session, got %d", len(sessions))
	}
	got := sessions[0]
	if got.ID != "w3B:p1" || got.Source != "herdr:pi" || got.Status != proto.StatusDone ||
		got.MessageCount != 74 || got.Cwd != "/home/tar/workspace/qy-oa-backend" {
		t.Fatalf("mapping over the socket differs: %+v", got)
	}
	if got.UpdatedAt != nil {
		t.Fatalf("UpdatedAt must stay nil: %+v", got.UpdatedAt)
	}
	if ch := a.Channel(); !strings.HasPrefix(ch, "socket ") || !strings.Contains(ch, srv.path) {
		t.Fatalf("Channel() = %q, want the socket path", ch)
	}
	if tr := a.Transport(context.Background()); tr != a.Channel() {
		t.Fatalf("Transport() = %q, Channel() = %q: both must describe the same channel", tr, a.Channel())
	}
	// The CLI must not have run: the socket answered.
	if _, err := os.Stat(calls); err == nil {
		raw, _ := os.ReadFile(calls)
		t.Fatalf("the CLI ran even though the socket worked:\n%s", raw)
	}
	if got := srv.methods(t); len(got) != 1 || got[0] != "agent.list" {
		t.Fatalf("socket frames = %v", got)
	}
}

// --- ② fallback to the CLI -----------------------------------------------

// A socket path that does not exist is an explicit answer: no fallback to the
// default socket, straight to the CLI.
func TestListFallsBackToCLI(t *testing.T) {
	a := newTestAdapter(t) // pins HERDR_SOCKET_PATH at a missing file
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_HERDR_CALLS", calls)
	pointList(t, listJSON(realPiEntry))

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "w3B:p1" {
		t.Fatalf("CLI fallback lost the agent: %+v", sessions)
	}
	ch := a.Channel()
	if !strings.HasPrefix(ch, "cli ") || !strings.Contains(ch, "unavailable") {
		t.Fatalf("Channel() = %q, want the CLI plus the reason", ch)
	}
	if _, err := os.Stat(calls); err != nil {
		t.Fatalf("the CLI did not run: %v", err)
	}
}

// An RPC error is not a reason to fall back: the CLI talks to the same server.
func TestListRPCErrorDoesNotFallBack(t *testing.T) {
	srv := startFakeSocket(t, func(method string, params json.RawMessage) socketReply {
		return socketReply{Code: "invalid_request", Message: "no such method"}
	})
	a, calls := newSocketAdapter(t, srv)

	_, err := a.List(context.Background(), agent.ListOptions{})
	if err == nil {
		t.Fatal("want the server's error")
	}
	if !strings.Contains(err.Error(), "invalid_request") {
		t.Fatalf("error should carry herdr's code, got %v", err)
	}
	if _, statErr := os.Stat(calls); statErr == nil {
		raw, _ := os.ReadFile(calls)
		t.Fatalf("fell back to the CLI on an RPC error:\n%s", raw)
	}
}

// --- ③ screen read over the socket ---------------------------------------

func TestTranscriptScreenOverSocket(t *testing.T) {
	const screen = "│ hello from the pane │\n│ second row           │"
	srv := startFakeSocket(t, func(method string, params json.RawMessage) socketReply {
		switch method {
		case "agent.list":
			var env listEnvelope
			_ = json.Unmarshal([]byte(listJSON(agentJSON("claude", "working", "w9B:p1", "/tmp", "claude", "herdr:claude", "path", "/tmp/claude.jsonl", 3))), &env)
			return socketReply{Result: listResult{Agents: env.Result.Agents, Type: "agent_list"}}
		case "agent.read":
			var p struct {
				Target string `json:"target"`
				Source string `json:"source"`
				Lines  int    `json:"lines"`
				Format string `json:"format"`
			}
			_ = json.Unmarshal(params, &p)
			if p.Target != "w9B:p1" || p.Source != "recent" || p.Lines != 200 || p.Format != "text" {
				return socketReply{Code: "invalid_request", Message: fmt.Sprintf("bad read params %+v", p)}
			}
			return socketReply{Result: map[string]any{
				"type": "pane_read",
				"read": map[string]any{
					"pane_id": "w9B:p1", "source": "recent", "format": "text", "text": screen,
				},
			}}
		}
		return socketReply{Code: "invalid_request", Message: "unexpected " + method}
	})
	a, calls := newSocketAdapter(t, srv)

	events, next, err := a.Transcript(context.Background(), "w9B:p1", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("want one scraped event, got %d: %+v", len(events), events)
	}
	if !strings.HasPrefix(events[0].Text, "[pane] ") || !strings.Contains(events[0].Text, "hello from the pane") {
		t.Fatalf("scraped text = %q", events[0].Text)
	}
	if next.SinceID != 1 {
		t.Fatalf("cursor = %d, want 1", next.SinceID)
	}
	if _, err := os.Stat(calls); err == nil {
		raw, _ := os.ReadFile(calls)
		t.Fatalf("the CLI ran even though the socket worked:\n%s", raw)
	}
	if got := srv.methods(t); strings.Join(got, ",") != "agent.list,agent.read" {
		t.Fatalf("socket frames = %v", got)
	}
}

// --- ④ agent.prompt against the probe workspace --------------------------

// promptHarness answers agent.list with one pane in the probe workspace, then
// agent.prompt, then the screen read that follows the turn. The prompt answer
// is herdr 0.9.5's real `agent_prompted` shape (measured, M145-F4): the agent
// object with its counters advanced, not a bare status.
func promptHarness(t *testing.T, paneWorkspace string) *fakeSocket {
	t.Helper()
	return promptHarnessSeq(t, paneWorkspace, 2)
}

// promptHarnessSeq is promptHarness with the completion sequence herdr reports
// after the prompt. The list below reports 1, so anything above 1 is "a turn
// completed" and 1 or less is "nothing new finished".
func promptHarnessSeq(t *testing.T, paneWorkspace string, after int) *fakeSocket {
	t.Helper()
	return startFakeSocket(t, func(method string, params json.RawMessage) socketReply {
		switch method {
		case "agent.list":
			var env listEnvelope
			_ = json.Unmarshal([]byte(listJSON(agentJSON("pi", "done", "wPR:p1", "/tmp/roost-probe", "π - roost-probe", "herdr:pi", "path", "/tmp/probe.jsonl", 1))), &env)
			agents := env.Result.Agents
			if len(agents) == 1 {
				agents[0].WorkspaceID = paneWorkspace
			}
			return socketReply{Result: listResult{Agents: agents, Type: "agent_list"}}
		case "agent.prompt":
			var env listEnvelope
			_ = json.Unmarshal([]byte(listJSON(agentJSON("pi", "idle", "wPR:p1", "/tmp/roost-probe", "π - roost-probe", "herdr:pi", "path", "/tmp/probe.jsonl", after))), &env)
			return socketReply{Result: map[string]any{
				"type":  "agent_prompted",
				"agent": env.Result.Agents[0],
			}}
		case "agent.read":
			return socketReply{Result: map[string]any{
				"type": "pane_read",
				"read": map[string]any{"text": "HERDR-OK"},
			}}
		}
		return socketReply{Code: "invalid_request", Message: "unexpected " + method}
	})
}

func TestSendPromptsProbePane(t *testing.T) {
	srv := promptHarness(t, "wPROBE")
	a, calls := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	res, err := a.Send(context.Background(), agent.SendRequest{
		SessionID: "wPR:p1",
		Text:      "reply with exactly: HERDR-OK",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID != "wPR:p1" || res.SessionFrom != "pane" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Events) != 3 {
		t.Fatalf("want 3 events (user, screen, result), got %d: %+v", len(res.Events), res.Events)
	}
	if res.Events[0].Type != proto.EventUserMessage || res.Events[0].Text != "reply with exactly: HERDR-OK" {
		t.Fatalf("event 0 = %+v", res.Events[0])
	}
	if res.Events[1].Type != proto.EventAssistantText || !strings.Contains(res.Events[1].Text, "HERDR-OK") {
		t.Fatalf("event 1 = %+v", res.Events[1])
	}
	if !strings.HasPrefix(res.Events[1].Text, "[pane] ") {
		t.Fatalf("screen text must be marked: %q", res.Events[1].Text)
	}
	if res.Events[2].Type != proto.EventTurnResult || !strings.Contains(res.Events[2].Text, "agent_prompt") {
		t.Fatalf("event 2 = %+v", res.Events[2])
	}
	if !strings.Contains(res.Text, "HERDR-OK") {
		t.Fatalf("SendResult.Text = %q", res.Text)
	}

	// The prompt frame: string id, the text verbatim, the three settled states
	// (never `done` alone — pi and claude never report it, M145-F4), and a
	// five-minute default timeout in milliseconds.
	var promptFrame string
	for _, frame := range srv.seen() {
		if strings.Contains(frame, `"agent.prompt"`) {
			promptFrame = frame
		}
	}
	if promptFrame == "" {
		t.Fatalf("no agent.prompt frame: %v", srv.seen())
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Params struct {
			Target string `json:"target"`
			Text   string `json:"text"`
			Wait   struct {
				Until     []string `json:"until"`
				TimeoutMS uint64   `json:"timeout_ms"`
			} `json:"wait"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(promptFrame), &req); err != nil {
		t.Fatalf("prompt frame: %v", err)
	}
	if !strings.HasPrefix(string(req.ID), `"`) {
		t.Fatalf("prompt id must be a JSON string: %s", req.ID)
	}
	if req.Params.Target != "wPR:p1" || req.Params.Text != "reply with exactly: HERDR-OK" {
		t.Fatalf("prompt params = %+v", req.Params)
	}
	if len(req.Params.Wait.Until) != 3 || strings.Join(req.Params.Wait.Until, ",") != "idle,done,blocked" {
		t.Fatalf("wait.until = %v, want [idle done blocked]", req.Params.Wait.Until)
	}
	if req.Params.Wait.TimeoutMS != uint64((5 * time.Minute).Milliseconds()) {
		t.Fatalf("wait.timeout_ms = %d, want %d", req.Params.Wait.TimeoutMS, (5 * time.Minute).Milliseconds())
	}
	// The CLI must never carry a prompt.
	if _, err := os.Stat(calls); err == nil {
		raw, _ := os.ReadFile(calls)
		t.Fatalf("the CLI ran for a send:\n%s", raw)
	}
}

// A settled state herdr reports is not proof that a turn ran: its wait tracks
// lifecycle state, not one turn, so a prompt that never started can come back
// with the counter an earlier turn left. roost reports that instead of handing
// the caller the pane screen as if it were a reply.
func TestSendRejectsUnchangedCompletionSeq(t *testing.T) {
	srv := promptHarnessSeq(t, "wPROBE", 1) // list said 1, the prompt answer says 1
	a, _ := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	res, err := a.Send(context.Background(), agent.SendRequest{SessionID: "wPR:p1", Text: "hello"})
	if err == nil {
		t.Fatalf("want an error, got %+v", res)
	}
	if !strings.Contains(err.Error(), "completed turn") || !strings.Contains(err.Error(), "completion_seq 1") {
		t.Fatalf("error should name the counter, got %v", err)
	}
	for _, method := range srv.methods(t) {
		if method == "agent.read" {
			t.Fatalf("the screen was read for a turn that never ran: %v", srv.seen())
		}
	}
}

// The workspace check is against herdr's own workspace_id, so a pane in the
// user's workspace is refused even when a probe workspace is configured.
func TestSendRefusesPaneOutsideProbeWorkspace(t *testing.T) {
	srv := promptHarness(t, "w3B") // the pane really lives in the user's workspace
	a, _ := newSocketAdapter(t, srv)
	a.ProbeWorkspace = "wPROBE"

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "wPR:p1", Text: "hello"})
	if err == nil {
		t.Fatal("want a refusal")
	}
	if !strings.Contains(err.Error(), "w3B") || !strings.Contains(err.Error(), "wPROBE") {
		t.Fatalf("error should name both workspaces, got %v", err)
	}
	for _, method := range srv.methods(t) {
		if method == "agent.prompt" {
			t.Fatalf("a prompt was sent: %v", srv.seen())
		}
	}
}

// Without a probe workspace there is no target at all: Send refuses before any
// I/O, socket included.
func TestSendRefusesWithoutProbeWorkspaceSocket(t *testing.T) {
	srv := promptHarness(t, "wPROBE")
	a, _ := newSocketAdapter(t, srv)

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "wPR:p1", Text: "hello"})
	if err == nil {
		t.Fatal("want a refusal")
	}
	if !strings.Contains(err.Error(), "probe workspace") {
		t.Fatalf("error = %v", err)
	}
	if got := srv.seen(); len(got) != 0 {
		t.Fatalf("Send talked to herdr without a probe workspace: %v", got)
	}
}

// A send needs the socket: the CLI would type into whatever pane it is handed,
// with no workspace check in front of it.
func TestSendNeedsSocket(t *testing.T) {
	a := newTestAdapter(t) // no socket
	a.ProbeWorkspace = "wPROBE"
	pointList(t, listJSON(agentJSONInWorkspace("wPROBE", "pi", "done", "wPR:p1")))

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "wPR:p1", Text: "hello"})
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(err.Error(), "socket") {
		t.Fatalf("error should say the socket is required, got %v", err)
	}
}

// --new would create a pane in the user's workspace, so it is refused.
func TestSendRefusesNew(t *testing.T) {
	a := newTestAdapter(t)
	a.ProbeWorkspace = "wPROBE"
	if _, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "hello"}); err == nil {
		t.Fatal("want a refusal for --new")
	}
}
