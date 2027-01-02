package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

type acpFakeCall struct {
	Method string
	Params map[string]any
}

type fakeACPServer struct {
	mu             sync.Mutex
	calls          []acpFakeCall
	sessionCwd     string
	permission     map[string]any
	permissionResp map[string]any
	modelSet       string
	replyText      string
	writeFile      bool
	nextSession    int
	promptUsage    map[string]any
	promptCost     map[string]any
}

func (f *fakeACPServer) record(method string, params map[string]any) {
	f.mu.Lock()
	f.calls = append(f.calls, acpFakeCall{Method: method, Params: params})
	f.mu.Unlock()
}

func (f *fakeACPServer) callsOf(method string) []acpFakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []acpFakeCall
	for _, c := range f.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeACPServer) serve(conn io.ReadWriteCloser) {
	defer conn.Close()
	write := func(v any) {
		data, _ := json.Marshal(v)
		_, _ = conn.Write(append(data, '\n'))
	}
	respond := func(id json.RawMessage, result any) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	replyText := f.replyText
	if replyText == "" {
		replyText = "Hello"
	}
	modelOption := func() []map[string]any {
		return []map[string]any{{
			"id": "model", "name": "Model", "category": "model", "type": "select",
			"currentValue": "model-b",
			"options": []map[string]any{
				{"value": "model-b", "name": "Model B"},
				{"value": "model-a", "name": "Model A"},
			},
		}}
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var promptID json.RawMessage
	awaitingPrompt := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg acpMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Method == "" {
			// Response from the client to our permission request.
			if awaitingPrompt && string(msg.ID) == `"perm-1"` {
				var res map[string]any
				_ = json.Unmarshal(msg.Result, &res)
				f.mu.Lock()
				f.permissionResp = res
				f.mu.Unlock()
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-1",
					"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "m1", "content": map[string]any{"type": "text", "text": replyText[3:]}},
				}})
				if f.writeFile && f.sessionCwd != "" {
					_ = os.WriteFile(filepath.Join(f.sessionCwd, "agent-change.txt"), []byte("x\n"), 0o644)
				}
				f.mu.Lock()
				pu, pc := f.promptUsage, f.promptCost
				f.mu.Unlock()
				result := map[string]any{"stopReason": "end_turn"}
				if pu != nil {
					result["usage"] = pu
				}
				if pc != nil {
					result["cost"] = pc
				}
				respond(promptID, result)
				awaitingPrompt = false
			}
			continue
		}
		var params map[string]any
		_ = json.Unmarshal(msg.Params, &params)
		f.record(msg.Method, params)
		switch msg.Method {
		case "initialize":
			respond(msg.ID, map[string]any{
				"protocolVersion": 1,
				"agentInfo":       map[string]any{"name": "fake-acp"},
				"agentCapabilities": map[string]any{
					"sessionCapabilities": map[string]any{"resume": map[string]any{}, "close": map[string]any{}},
				},
			})
		case "session/new":
			if cwd, _ := params["cwd"].(string); cwd != "" {
				f.mu.Lock()
				f.sessionCwd = cwd
				f.nextSession++
				f.mu.Unlock()
			}
			respond(msg.ID, map[string]any{"sessionId": "sess-1", "configOptions": modelOption()})
		case "session/resume":
			respond(msg.ID, map[string]any{"configOptions": modelOption()})
		case "session/set_config_option":
			if v, _ := params["value"].(string); v != "" {
				f.mu.Lock()
				f.modelSet = v
				f.mu.Unlock()
			}
			respond(msg.ID, map[string]any{"configOptions": modelOption()})
		case "session/prompt":
			promptID = msg.ID
			awaitingPrompt = true
			write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": "sess-1",
				"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "m1", "content": map[string]any{"type": "text", "text": replyText[:3]}},
			}})
			write(map[string]any{"jsonrpc": "2.0", "id": "perm-1", "method": "session/request_permission", "params": map[string]any{
				"sessionId": "sess-1",
				"options": []map[string]any{
					{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
					{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
				},
			}})
		case "session/close":
			respond(msg.ID, map[string]any{})
		default:
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "unknown method"}})
		}
	}
}

func startFakeACPSocket(t *testing.T, f *fakeACPServer) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "acp.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return sock
}

func TestACPAgentRunPermissionsModelAndReply(t *testing.T) {
	f := &fakeACPServer{writeFile: true, replyText: "Hello"}
	sock := startFakeACPSocket(t, f)
	repo, _ := initRepoWithCommit(t)
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(context.Background(), Space{
		Name: "demo", BaseDir: repo, Agent: "acp", AgentArgs: "unix:" + sock, Model: "model-a",
		TargetBranch: "main", Concurrency: 1, Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Use generic ACP agent")
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)

	if got := f.callsOf("initialize"); len(got) != 1 {
		t.Fatalf("initialize calls = %d", len(got))
	}
	if got := f.callsOf("session/new"); len(got) != 1 {
		t.Fatalf("session/new calls = %d", len(got))
	}
	if got := f.callsOf("session/set_config_option"); len(got) != 1 || got[0].Params["value"] != "model-a" {
		t.Fatalf("model option calls = %+v", got)
	}
	if got := f.callsOf("session/prompt"); len(got) != 1 {
		t.Fatalf("session/prompt calls = %d", len(got))
	}
	f.mu.Lock()
	perm := f.permissionResp
	f.mu.Unlock()
	outcome, _ := perm["outcome"].(map[string]any)
	if outcome["optionId"] != "allow-once" {
		t.Fatalf("permission response = %+v, want allow-once", perm)
	}
	runs, err := st.ListRuns(context.Background(), task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[0].Session.Source != "acp" || runs[0].Session.Agent != "acp" || runs[0].Session.Session != "sess-1" {
		t.Fatalf("run session = %+v", runs[0].Session)
	}
	events, _, err := st.ListEvents(context.Background(), EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		if ev.Kind != "task.agent.reply" {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Text == "Hello" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing ACP reply event in %+v", events)
	}
	if _, err := os.Stat(filepath.Join(runs[0].Workspace.Path, "agent-change.txt")); err != nil {
		t.Fatalf("ACP agent file change missing: %v", err)
	}
}

func TestACPDshProfileUsesStdioACP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake dsh launcher uses a shell script")
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	binDir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ROOST_FAKE_ACP_ARGS\"\nexec \"$ROOST_FAKE_ACP_BIN\" -test.run '^TestACPDshHelperProcess$'\n"
	if err := os.WriteFile(filepath.Join(binDir, "dsh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ROOST_FAKE_ACP_ARGS", argsFile)
	t.Setenv("ROOST_FAKE_ACP_BIN", os.Args[0])
	t.Setenv("ROOST_ACP_HELPER", "1")
	repo, _ := initRepoWithCommit(t)
	st, mod, _ := startScheduler(t, "")
	sp, err := st.CreateSpace(context.Background(), Space{
		Name: "demo", BaseDir: repo, Agent: "dsh", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Use DSH")
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(string(raw)), " "); got != "--profile acp" {
		t.Fatalf("dsh args = %q, want --profile acp", got)
	}
	runs, err := st.ListRuns(context.Background(), task.ID)
	if err != nil || len(runs) != 1 || runs[0].Session.Source != "acp" || runs[0].Session.Session != "sess-1" {
		t.Fatalf("dsh runs = %+v err=%v", runs, err)
	}
}

// TestACPDshHelperProcess is the fake `dsh --profile acp` stdio peer used by
// TestACPDshProfileUsesStdioACP. Without the env marker it is a no-op test.
func TestACPDshHelperProcess(t *testing.T) {
	if os.Getenv("ROOST_ACP_HELPER") != "1" {
		return
	}
	f := &fakeACPServer{replyText: "dsh ok"}
	type stdio struct {
		io.Reader
		io.Writer
	}
	f.serve(struct {
		io.Reader
		io.Writer
		io.Closer
	}{os.Stdin, os.Stdout, io.NopCloser(strings.NewReader(""))})
	os.Exit(0)
}

func TestACPTaskRunCapturesPromptUsageAndCost(t *testing.T) {
	f := &fakeACPServer{
		replyText: "Hello",
		promptUsage: map[string]any{
			"inputTokens": 1000, "outputTokens": 200, "cachedReadTokens": 50,
			"cachedWriteTokens": 10, "thoughtTokens": 30,
		},
		promptCost: map[string]any{"amount": 0.25, "currency": "USD"},
	}
	sock := startFakeACPSocket(t, f)
	repo, _ := initRepoWithCommit(t)
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(context.Background(), Space{
		Name: "demo", BaseDir: repo, Agent: "acp", AgentArgs: "unix:" + sock, Model: "model-a",
		TargetBranch: "main", Concurrency: 1, Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "ACP usage")
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()
	waitTaskState(t, st, task.ID, StateReview)
	runs, err := st.ListRuns(context.Background(), task.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	got := runs[0].Usage
	if got == nil {
		t.Fatal("ACP run stored no usage")
	}
	// Input excludes cache buckets; output includes reasoning.
	if got.Input != 940 || got.Output != 200 || got.CacheRead != 50 || got.CacheWrite != 10 || got.Reasoning != 30 {
		t.Fatalf("ACP usage = %+v", got)
	}
	if got.CostUSD != 0.25 || !got.CostKnown || !got.CostComplete {
		t.Fatalf("ACP cost = %+v", got)
	}
}
