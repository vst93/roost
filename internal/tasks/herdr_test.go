package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

type herdrSeen struct {
	Method string
	Params map[string]any
}

// fakeHerdr answers one request per connection and closes it, like herdr does.
func fakeHerdr(t *testing.T, reply func(method string, params map[string]any) (any, map[string]any)) (string, func() []herdrSeen) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []herdrSeen
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				line, err := bufio.NewReader(c).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     string         `json:"id"`
					Method string         `json:"method"`
					Params map[string]any `json:"params"`
				}
				if err := json.Unmarshal(line, &req); err != nil {
					return
				}
				mu.Lock()
				seen = append(seen, herdrSeen{req.Method, req.Params})
				mu.Unlock()
				result, rpcErr := reply(req.Method, req.Params)
				resp := map[string]any{"id": req.ID}
				if rpcErr != nil {
					resp["error"] = rpcErr
				} else {
					resp["result"] = result
				}
				b, _ := json.Marshal(resp)
				_, _ = c.Write(append(b, '\n'))
			}(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return sock, func() []herdrSeen {
		mu.Lock()
		defer mu.Unlock()
		return append([]herdrSeen(nil), seen...)
	}
}

func TestHerdrClient(t *testing.T) {
	ctx := context.Background()

	startAttempts := 0
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "workspace.create":
			return map[string]any{
				"workspace": map[string]any{"workspace_id": "ws_1"},
				"root_pane": map[string]any{"pane_id": "pn_1"},
			}, nil
		case "agent.start":
			startAttempts++
			if startAttempts == 1 {
				return nil, map[string]any{"code": "agent_pane_busy", "message": "pane busy"}
			}
			return map[string]any{"ok": true}, nil
		case "agent.prompt":
			return map[string]any{"ok": true}, nil
		case "workspace.close":
			return map[string]any{"ok": true}, nil
		case "workspace.report_metadata":
			return map[string]any{"ok": true}, nil
		case "pane.list":
			return map[string]any{"panes": []any{map[string]any{
				"pane_id":      "pn_1",
				"workspace_id": "ws_1",
				"agent":        "claude",
				"agent_status": "idle",
				"cwd":          "/tmp/x",
				"agent_session": map[string]any{
					"agent": "claude", "kind": "resume", "source": "local", "value": "abc",
				},
			}}}, nil
		case "agent.list":
			return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
		case "boom":
			return nil, map[string]any{"code": "bad_request", "message": "nope"}
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})

	c := newHerdrClient(sock)
	ws, pane, err := c.createWorkspace(ctx, "/tmp/x", "task-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ws != "ws_1" || pane != "pn_1" {
		t.Fatalf("workspace=%q pane=%q", ws, pane)
	}
	if err := c.startAgent(ctx, pane, "claude", "worker", 2*time.Second); err != nil {
		t.Fatalf("startAgent after busy retry: %v", err)
	}
	if startAttempts != 2 {
		t.Fatalf("start attempts = %d, want 2", startAttempts)
	}
	if err := c.prompt(ctx, pane, "hello"); err != nil {
		t.Fatal(err)
	}
	panes, err := c.panes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(panes) != 1 || panes[0].AgentStatus != "idle" || panes[0].AgentSession.Value != "abc" ||
		panes[0].AgentSession.Source != "local" || panes[0].Cwd != "/tmp/x" {
		t.Fatalf("panes = %+v", panes)
	}
	if err := c.reportTaskWorkspace(ctx, ws, "tk_1"); err != nil {
		t.Fatal(err)
	}
	if err := c.closeWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	var promptParams, closeParams, markParams map[string]any
	for _, s := range seen() {
		switch s.Method {
		case "agent.prompt":
			promptParams = s.Params
		case "workspace.close":
			closeParams = s.Params
		case "workspace.report_metadata":
			markParams = s.Params
		}
	}
	if promptParams["target"] != pane || promptParams["text"] != "hello" {
		t.Fatalf("prompt params = %v", promptParams)
	}
	if closeParams["workspace_id"] != ws {
		t.Fatalf("close params = %v", closeParams)
	}
	tokens, _ := markParams["tokens"].(map[string]any)
	if markParams["workspace_id"] != ws || markParams["source"] != taskWorkspaceMetadataSource ||
		tokens[core.WorkspaceTokenTask] != "tk_1" {
		t.Fatalf("workspace metadata params = %v", markParams)
	}

	// RPC error becomes a plain error carrying code and message.
	err = c.call(ctx, "boom", map[string]any{}, nil)
	if err == nil || !containsAll(err.Error(), "herdr boom", "bad_request", "nope") {
		t.Fatalf("rpc error = %v", err)
	}

	// panes falls back to agent.list only when the method is missing.
	problemSock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		if method == "pane.list" {
			return nil, map[string]any{"code": "method_not_found", "message": "unknown method"}
		}
		return map[string]any{"agents": []any{map[string]any{"pane_id": "pn_2", "agent_status": "running"}}}, nil
	})
	fallback := newHerdrClient(problemSock)
	got, err := fallback.panes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].PaneID != "pn_2" || got[0].AgentStatus != "running" {
		t.Fatalf("agent.list fallback = %+v", got)
	}

	// Empty socket: every method reports the same clear error.
	empty := newHerdrClient("")
	if _, _, err := empty.createWorkspace(ctx, "/tmp", "x", nil); err == nil || err.Error() != "herdr: no socket configured" {
		t.Fatalf("empty socket createWorkspace = %v", err)
	}
	if err := empty.startAgent(ctx, "p", "claude", "n", time.Second); err == nil {
		t.Fatal("empty socket startAgent = nil")
	}
	if err := empty.prompt(ctx, "p", "hi"); err == nil {
		t.Fatal("empty socket prompt = nil")
	}
	if err := empty.reportTaskWorkspace(ctx, "ws", "tk_1"); err == nil {
		t.Fatal("empty socket reportTaskWorkspace = nil")
	}
	if err := empty.closeWorkspace(ctx, "ws"); err == nil {
		t.Fatal("empty socket closeWorkspace = nil")
	}
	if _, err := empty.panes(ctx); err == nil {
		t.Fatal("empty socket panes = nil")
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("socket gone: %v", err)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		found := false
		for i := 0; i+len(p) <= len(s); i++ {
			if s[i:i+len(p)] == p {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestStartAgentArgs(t *testing.T) {
	ctx := context.Background()
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		if method == "agent.start" {
			return map[string]any{"ok": true}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	if err := c.startAgent(ctx, "pn_1", "pi", "n", 2*time.Second, "--model", "group/dsv41"); err != nil {
		t.Fatal(err)
	}
	var params map[string]any
	for _, s := range seen() {
		if s.Method == "agent.start" {
			params = s.Params
		}
	}
	args, ok := params["args"].([]any)
	if !ok || len(args) != 2 || args[0] != "--model" || args[1] != "group/dsv41" {
		t.Fatalf("agent.start params = %v", params)
	}
	got := agentArgs("codex", "group/dsv41", `--foo "bar baz" 'q x' --last "unclosed`)
	want := []string{"--model", "group/dsv41", "--foo", "bar baz", "q x", "--last", "unclosed", "--dangerously-bypass-approvals-and-sandbox"}
	if len(got) != len(want) {
		t.Fatalf("agentArgs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("agentArgs = %v, want %v", got, want)
		}
	}
	if got := agentArgs("pi", "", ""); len(got) != 1 || got[0] != "--approve" {
		t.Fatalf("pi args = %v", got)
	}
	claudeEnv, claudeArgs := agentLaunchProfile("claude")
	if claudeEnv["CLAUDE_CODE_SANDBOXED"] != "1" || !containsAll(strings.Join(claudeArgs, " "), "--dangerously-skip-permissions") {
		t.Fatalf("claude launch profile = %v %v", claudeEnv, claudeArgs)
	}
	if got := agentArgs("claude", "", "--dangerously-skip-permissions"); len(got) != 1 {
		t.Fatalf("claude args duplicated bypass flag: %v", got)
	}
	if got := agentArgs("hermes", "", ""); len(got) != 1 || got[0] != "--yolo" {
		t.Fatalf("hermes args = %v", got)
	}
}

// A prompt whose herdr wait times out was still submitted: the run goes on
// and herdr's idle state decides when the turn ends.
func TestPromptWaitTimeoutCountsAsSubmitted(t *testing.T) {
	ctx := context.Background()
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "agent.get":
			return map[string]any{"agent": map[string]any{"launch_pending": false}}, nil
		case "agent.prompt":
			return nil, map[string]any{"code": "timeout", "message": "wait timed out"}
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	if err := c.promptWhenReady(ctx, "pn1", "do it", 2*time.Second); err != nil {
		t.Fatalf("promptWhenReady = %v, want nil on a wait timeout", err)
	}
	prompts := 0
	for _, call := range seen() {
		if call.Method == "agent.prompt" {
			prompts++
		}
	}
	if prompts != 1 {
		t.Fatalf("agent.prompt calls = %d, want 1", prompts)
	}
}

// herdr 0.9 can return agent_not_ready immediately when an agent pauses on a
// startup dialog, then become interactive later. One agent must be kept and
// polled to readiness instead of starting another one.
func TestStartAgentWaitsForInteractiveReady(t *testing.T) {
	ctx := context.Background()
	startCalls := 0
	gets := 0
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "agent.start":
			startCalls++
			if startCalls == 1 {
				return nil, map[string]any{"code": "agent_not_ready", "message": "agent is starting"}
			}
			return map[string]any{"ok": true}, nil
		case "agent.get":
			gets++
			if gets <= 2 {
				return map[string]any{"agent": map[string]any{
					"agent": "claude", "agent_status": "unknown", "launch_pending": true,
				}}, nil
			}
			return map[string]any{"agent": map[string]any{
				"agent": "claude", "agent_status": "idle", "launch_pending": false, "interactive_ready": true,
			}}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	if err := c.startAgent(ctx, "pn_1", "claude", "worker", 3*time.Second); err != nil {
		t.Fatalf("startAgent = %v", err)
	}
	if startCalls != 1 || gets < 3 {
		t.Fatalf("start calls = %d, agent.get calls = %d; want one start and readiness polling", startCalls, gets)
	}
	for _, call := range seen() {
		if call.Method == "agent.start" {
			if ms, ok := call.Params["timeout_ms"].(float64); !ok || ms <= 0 {
				t.Fatalf("agent.start timeout_ms = %v", call.Params["timeout_ms"])
			}
		}
	}
}

// herdr 0.9 returns agent_prompt_stalled when the input was written but no
// working/blocked state was observed in its window. It must not be retried.
func TestPromptStalledCountsAsSubmitted(t *testing.T) {
	ctx := context.Background()
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "agent.get":
			return map[string]any{"agent": map[string]any{"interactive_ready": true, "agent_status": "idle"}}, nil
		case "agent.prompt":
			return nil, map[string]any{"code": "agent_prompt_stalled", "message": "no activity observed"}
		case "agent.read":
			return map[string]any{"text": "Task: do it\n"}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	if err := c.promptWhenReady(ctx, "pn1", "do it", 2*time.Second); err != nil {
		t.Fatalf("promptWhenReady = %v, want nil on a stalled observation", err)
	}
	prompts := 0
	for _, call := range seen() {
		if call.Method == "agent.prompt" {
			prompts++
		}
	}
	if prompts != 1 {
		t.Fatalf("agent.prompt calls = %d, want 1", prompts)
	}
}

func TestPromptWhenReadyWaitsForInteractiveReady(t *testing.T) {
	ctx := context.Background()
	gets := 0
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "agent.get":
			gets++
			if gets <= 2 {
				return map[string]any{"agent": map[string]any{
					"agent_status": "unknown", "launch_pending": false, "interactive_ready": false,
				}}, nil
			}
			return map[string]any{"agent": map[string]any{"agent_status": "idle", "interactive_ready": true}}, nil
		case "agent.prompt":
			return map[string]any{"ok": true}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	if err := c.promptWhenReady(ctx, "pn1", "go", 3*time.Second); err != nil {
		t.Fatalf("promptWhenReady = %v", err)
	}
	prompts := 0
	for _, call := range seen() {
		if call.Method == "agent.prompt" {
			prompts++
		}
	}
	if gets < 3 || prompts != 1 {
		t.Fatalf("agent.get calls = %d, prompts = %d; want readiness first and one prompt", gets, prompts)
	}
}

func TestPromptWhenReadyStopsOnBlockedStartup(t *testing.T) {
	ctx := context.Background()
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		if method == "agent.get" {
			return map[string]any{"agent": map[string]any{"agent_status": "blocked", "agent": "claude"}}, nil
		}
		return map[string]any{"ok": true}, nil
	})
	c := newHerdrClient(sock)
	err := c.promptWhenReady(ctx, "pn1", "go", 3*time.Second)
	if err == nil || !containsAll(err.Error(), "blocked", "pn1") {
		t.Fatalf("promptWhenReady = %v, want a blocked startup error", err)
	}
	for _, call := range seen() {
		if call.Method == "agent.prompt" {
			t.Fatalf("prompt sent to blocked agent: %+v", call)
		}
	}
}

// agent.start waits inside herdr for the agent to become interactive, so its
// socket call must outlive the ordinary short RPC timeout.
func TestStartAgentOutlivesDefaultRPCTimeout(t *testing.T) {
	old := herdrCallTimeout
	herdrCallTimeout = 30 * time.Millisecond
	defer func() { herdrCallTimeout = old }()
	sock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		if method == "agent.start" {
			time.Sleep(150 * time.Millisecond)
			return map[string]any{"ok": true}, nil
		}
		return map[string]any{"ok": true}, nil
	})
	c := newHerdrClient(sock)
	if err := c.startAgent(context.Background(), "pn1", "claude", "worker", 5*time.Second); err != nil {
		t.Fatalf("startAgent = %v, want the start wait to outlive the default RPC timeout", err)
	}
}

// A startup dialog can make herdr report the agent as idle and swallow the
// first prompt (agent_prompt_stalled). Reading the screen shows the prompt is
// not there, so one retry is safe and delivers it.
func TestPromptStalledAtDialogRetriesOnce(t *testing.T) {
	ctx := context.Background()
	prompts, reads := 0, 0
	sock, seen := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "agent.get":
			return map[string]any{"agent": map[string]any{"interactive_ready": true, "agent_status": "idle"}}, nil
		case "agent.prompt":
			prompts++
			if prompts == 1 {
				return nil, map[string]any{"code": "agent_prompt_stalled", "message": "no activity observed"}
			}
			return map[string]any{"agent": map[string]any{"agent_status": "working"}}, nil
		case "agent.read":
			reads++
			if reads == 1 {
				return map[string]any{"text": "Trust project folder?\nTrust\nDo not trust"}, nil
			}
			return map[string]any{"text": "Task: do it\n"}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	if err := c.promptWhenReady(ctx, "pn1", "Task: do it\n\nFinish.", 3*time.Second); err != nil {
		t.Fatalf("promptWhenReady = %v, want retry after missing prompt", err)
	}
	if prompts != 2 {
		t.Fatalf("agent.prompt calls = %d, want 2 (one swallowed, one delivered)", prompts)
	}
	if reads < 1 {
		t.Fatal("stalled prompt was not checked against the screen before retrying")
	}
	_ = seen
}

// If herdr says the prompt stopped at an approval or question dialog, the run
// must surface that instead of treating the prompt as accepted.
func TestPromptBlockedResultFails(t *testing.T) {
	ctx := context.Background()
	sock, _ := fakeHerdr(t, func(method string, params map[string]any) (any, map[string]any) {
		switch method {
		case "agent.get":
			return map[string]any{"agent": map[string]any{"interactive_ready": true, "agent_status": "idle"}}, nil
		case "agent.prompt":
			return map[string]any{"agent": map[string]any{"agent_status": "blocked"}}, nil
		}
		return nil, map[string]any{"code": "method_not_found", "message": "method not found"}
	})
	c := newHerdrClient(sock)
	err := c.promptWhenReady(ctx, "pn1", "do it", 2*time.Second)
	if err == nil || !containsAll(err.Error(), "blocked", "pn1") {
		t.Fatalf("promptWhenReady = %v, want blocked error", err)
	}
}
