package herdrtui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// A Codex pane gets its route and context from the rollout its runtime names.
func TestCodexPaneReadsContextFromItsRollout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	body := `{"type":"session_meta","payload":{"id":"s","cwd":"/repo","model_provider":"openai"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex","effort":"high"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120},"model_context_window":200000}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var session core.Session
	applyAgentContext(&session, agentEntry{
		Agent:        "codex",
		AgentSession: sessionRef{Kind: "path", Value: path},
	})
	if session.Model != "gpt-5.1-codex" || session.Provider != "openai" {
		t.Errorf("route = %q/%q", session.Model, session.Provider)
	}
	if session.ContextUsage == nil || *session.ContextUsage != (core.ContextUsage{Used: 120, Size: 200000}) {
		t.Errorf("context = %+v", session.ContextUsage)
	}
	if session.ThinkingEffort != core.ReasoningHigh {
		t.Errorf("effort = %q", session.ThinkingEffort)
	}
}

// A pane whose runtime reports no session reference is matched by its cwd to
// the newest rollout of that folder.
func TestCodexPaneWithoutAReferenceResolvesByCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := "/work/project"
	day := time.Now()
	dir := filepath.Join(home, ".codex", "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	path := filepath.Join(dir, "rollout-"+day.Format("2006-01-02T15-04-05")+"-abc.jsonl")
	body := `{"type":"session_meta","payload":{"id":"s","cwd":"/work/project","model_provider":"openai"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":500},"model_context_window":200000}}}
`
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var session core.Session
	applyAgentContext(&session, agentEntry{Agent: "codex", Cwd: cwd})
	if session.Model != "gpt-5.1-codex" || session.ContextUsage == nil || session.ContextUsage.Used != 500 {
		t.Errorf("session = %+v", session)
	}
}

// A remote pane reads its route and context from the agent's own session file
// on the far host, the same reading a local pane gets. Listing caches the tail
// briefly; a watch status update asks for a fresh one.
func TestRemotePaneReadsRouteAndContextFromSessionTail(t *testing.T) {
	const remotePath = "/home/remote/.codex/sessions/rollout.jsonl"
	body := `{"type":"session_meta","payload":{"id":"s","cwd":"/repo","model_provider":"openai"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex","effort":"high"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120},"model_context_window":200000}}}
`
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.list" {
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "agent": "codex", "workspace_id": "w1",
				"agent_session": map[string]any{
					"source": "herdr:codex", "agent": "codex", "kind": "path", "value": remotePath},
			}}}
		}
		return nil
	})
	tails := 0
	a := New(Config{
		SourceID: "remote",
		Dial:     func(context.Context) (net.Conn, error) { return net.Dial("unix", sock) },
		FetchFileTail: func(_ context.Context, path string, _ int64, dst io.Writer) (int64, int64, error) {
			tails++
			if path != remotePath {
				return 0, 0, errors.New("wrong remote path")
			}
			if _, err := dst.Write([]byte(body)); err != nil {
				return 0, 0, err
			}
			return int64(len(body)), 42, nil
		},
	})
	defer a.Close()
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %+v", sessions)
	}
	s := sessions[0]
	if s.Model != "gpt-5.1-codex" || s.Provider != "openai" {
		t.Errorf("remote route = %q/%q", s.Model, s.Provider)
	}
	if s.ContextUsage == nil || *s.ContextUsage != (core.ContextUsage{Used: 120, Size: 200000}) {
		t.Errorf("remote context = %+v", s.ContextUsage)
	}
	if s.ThinkingEffort != core.ReasoningHigh {
		t.Errorf("remote effort = %q", s.ThinkingEffort)
	}
	if tails != 1 {
		t.Fatalf("tail fetches = %d, want 1", tails)
	}
	// The list cache keeps the second listing from paying for the same tail.
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tails != 1 {
		t.Fatalf("tail refetched inside TTL: %d", tails)
	}
	// A watch update after a turn asks for a fresh reading.
	usage := a.paneUsage(context.Background(), "w1:p1", nil, true)
	if usage == nil || usage.Model != "gpt-5.1-codex" || usage.Context == nil || usage.Context.Used != 120 {
		t.Fatalf("watch usage = %+v", usage)
	}
	if tails != 2 {
		t.Fatalf("fresh watch tail fetches = %d, want 2", tails)
	}
}

// A remote pane that names only the agent's session id (or just its cwd) asks
// the far side for the file, and then reads its route and context from it.
func TestRemotePaneResolvesIDOnlySessionThroughHost(t *testing.T) {
	body := `{"type":"session","id":"s","version":3}
{"type":"model_change","id":"m","parentId":null,"provider":"p","modelId":"m"}
{"type":"message","id":"x","parentId":"m","message":{"role":"assistant","model":"m","provider":"p","usage":{"input":100,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":120},"stopReason":"stop"}}
`
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.list" {
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "agent": "pi", "workspace_id": "w1", "cwd": "/work/repo",
				"agent_session": map[string]any{"source": "herdr:pi", "agent": "pi", "kind": "id", "value": "s1"},
			}}}
		}
		return nil
	})
	const remotePath = "/home/remote/.pi/agent/sessions/--work-repo--/s.jsonl"
	resolved := []string{}
	a := New(Config{
		SourceID: "remote",
		Dial:     func(context.Context) (net.Conn, error) { return net.Dial("unix", sock) },
		FetchFileTail: func(_ context.Context, path string, _ int64, dst io.Writer) (int64, int64, error) {
			if _, err := dst.Write([]byte(body)); err != nil {
				return 0, 0, err
			}
			return int64(len(body)), 1, nil
		},
		ResolveSession: func(_ context.Context, agent, id, cwd string) (string, bool, error) {
			resolved = append(resolved, agent+"|"+id+"|"+cwd)
			return remotePath, true, nil
		},
	})
	defer a.Close()
	// The window comes from the model catalog on this (fake "remote") side,
	// since the test's far side is local to the test process.
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	cat := `{"providers":{"p":{"models":[{"id":"m","contextWindow":200000}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(cat), 0o644); err != nil {
		t.Fatal(err)
	}
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %+v", sessions)
	}
	s := sessions[0]
	if s.ContextUsage == nil || s.ContextUsage.Size != 200000 || s.ContextUsage.Used != 120 {
		t.Fatalf("resolved remote context = %+v", s.ContextUsage)
	}
	if len(resolved) == 0 || resolved[0] != "pi|s1|/work/repo" {
		t.Fatalf("resolver calls = %v", resolved)
	}
}
