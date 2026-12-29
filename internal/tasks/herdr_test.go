package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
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
	ws, pane, err := c.createWorkspace(ctx, "/tmp/x", "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if ws != "ws_1" || pane != "pn_1" {
		t.Fatalf("workspace=%q pane=%q", ws, pane)
	}
	if err := c.startAgent(ctx, pane, "claude", "worker"); err != nil {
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
	if err := c.closeWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	var promptParams, closeParams map[string]any
	for _, s := range seen() {
		switch s.Method {
		case "agent.prompt":
			promptParams = s.Params
		case "workspace.close":
			closeParams = s.Params
		}
	}
	if promptParams["target"] != pane || promptParams["text"] != "hello" {
		t.Fatalf("prompt params = %v", promptParams)
	}
	if closeParams["workspace_id"] != ws {
		t.Fatalf("close params = %v", closeParams)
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
	if _, _, err := empty.createWorkspace(ctx, "/tmp", "x"); err == nil || err.Error() != "herdr: no socket configured" {
		t.Fatalf("empty socket createWorkspace = %v", err)
	}
	if err := empty.startAgent(ctx, "p", "claude", "n"); err == nil {
		t.Fatal("empty socket startAgent = nil")
	}
	if err := empty.prompt(ctx, "p", "hi"); err == nil {
		t.Fatal("empty socket prompt = nil")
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
	if err := c.startAgent(ctx, "pn_1", "pi", "n", "--model", "group/dsv41"); err != nil {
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
	got := agentArgs("group/dsv41", `--foo "bar baz" 'q x' --last "unclosed`)
	want := []string{"--model", "group/dsv41", "--foo", "bar baz", "q x", "--last", "unclosed"}
	if len(got) != len(want) {
		t.Fatalf("agentArgs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("agentArgs = %v, want %v", got, want)
		}
	}
	if got := agentArgs("", ""); len(got) != 0 {
		t.Fatalf("empty agentArgs = %v", got)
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
