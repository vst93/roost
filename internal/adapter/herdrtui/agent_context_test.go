package herdrtui

import (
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
