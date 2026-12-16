package history

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestCodexMetadataReadsContextAndRoute(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	write(t, path, `{"type":"session_meta","payload":{"id":"s","cwd":"/repo","model_provider":"openai"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex","effort":"high"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":60000,"output_tokens":700,"total_tokens":67723},"model_context_window":258400}}}
{"type":"event_msg","payload":{"type":"token_count","info":null}}
`)
	meta := ReadMetadata(Codex, path)
	if meta.Model != "gpt-5.1-codex" || meta.Provider != "openai" {
		t.Errorf("route = %q/%q", meta.Model, meta.Provider)
	}
	if meta.Reasoning.Level != core.ReasoningHigh || meta.Reasoning.Raw != "high" {
		t.Errorf("effort = %+v", meta.Reasoning)
	}
	if meta.Context == nil || *meta.Context != (core.ContextUsage{Used: 67723, Size: 258400}) {
		t.Errorf("context = %+v", meta.Context)
	}
	if meta.Tokens == nil || meta.Tokens.In != 60000 || meta.Tokens.Out != 700 {
		t.Errorf("tokens = %+v", meta.Tokens)
	}
}

func TestCodexMetadataClearsStaleEffort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	write(t, path, `{"type":"turn_context","payload":{"model":"first","effort":"high"}}
{"type":"turn_context","payload":{"model":"second"}}
`)
	meta := ReadMetadata(Codex, path)
	if meta.Model != "second" || meta.Reasoning.Raw != "" {
		t.Errorf("a new turn context kept an old effort: %+v", meta)
	}
}

func TestClaudeMetadataReadsContextAndWindow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"assistant","effort":"medium","message":{"role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":2,"cache_creation_input_tokens":700,"cache_read_input_tokens":40000,"output_tokens":900}}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":1,"cache_read_input_tokens":5000}}}
{"type":"assistant","message":{"role":"assistant","model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}
`)
	meta := ReadMetadata(Claude, path)
	if meta.Model != "claude-sonnet-4-5" {
		t.Errorf("model = %q", meta.Model)
	}
	if meta.Reasoning.Level != core.ReasoningMedium {
		t.Errorf("effort = %+v", meta.Reasoning)
	}
	if meta.Context == nil || *meta.Context != (core.ContextUsage{Used: 40702, Size: 200000}) {
		t.Errorf("context = %+v", meta.Context)
	}
	if meta.Tokens == nil || meta.Tokens.In != 40702 || meta.Tokens.Out != 900 {
		t.Errorf("tokens = %+v", meta.Tokens)
	}

	// A request past the standard window can only have run in the 1M one, and
	// the window stays after a compaction shrinks the use.
	long := filepath.Join(dir, "long.jsonl")
	write(t, long, `{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-5","usage":{"input_tokens":5,"cache_read_input_tokens":420000}}}
{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-5","usage":{"input_tokens":3,"cache_read_input_tokens":30000}}}
`)
	if got := ReadMetadata(Claude, long).Context; got == nil || *got != (core.ContextUsage{Used: 30003, Size: 1000000}) {
		t.Errorf("long context = %+v", got)
	}
}

func TestPiMetadataReadsModelChangeAndCatalogWindow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", home)
	models := `{"providers":{"test-provider":{"models":[{"id":"test-model","contextWindow":200000}],"modelOverrides":{"test-model":{"contextWindow":256000}}}}}
`
	if err := os.WriteFile(filepath.Join(home, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"session","id":"s","version":3}
{"type":"model_change","id":"m","parentId":null,"provider":"test-provider","modelId":"test-model"}
{"type":"thinking_level_change","id":"t","parentId":"m","thinkingLevel":"xhigh"}
{"type":"message","id":"a","parentId":"t","message":{"role":"assistant","model":"test-model","provider":"test-provider","content":[{"type":"text","text":"hi"}],"usage":{"input":1000,"output":200,"cacheRead":5000,"cacheWrite":0,"totalTokens":6200}}}
`)
	meta := ReadMetadata(Pi, path)
	if meta.Model != "test-model" || meta.Provider != "test-provider" {
		t.Errorf("route = %q/%q", meta.Model, meta.Provider)
	}
	if meta.Reasoning.Level != core.ReasoningXHigh {
		t.Errorf("effort = %+v", meta.Reasoning)
	}
	// The override wins over the model's own contextWindow, as Pi applies it.
	if meta.Context == nil || *meta.Context != (core.ContextUsage{Used: 6200, Size: 256000}) {
		t.Errorf("context = %+v", meta.Context)
	}
	if meta.Tokens == nil || meta.Tokens.In != 6000 || meta.Tokens.Out != 200 {
		t.Errorf("tokens = %+v", meta.Tokens)
	}
}

func TestHistoryListFillsClaudeAndCodexContext(t *testing.T) {
	dir := t.TempDir()
	codex := filepath.Join(dir, "codex", "rollout.jsonl")
	write(t, codex, `{"type":"session_meta","payload":{"id":"s","cwd":"/repo","model_provider":"openai"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex","effort":"high"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120},"model_context_window":200000}}}
`)
	a := New(Config{Kind: Codex, Root: filepath.Join(dir, "codex"), SourceID: "cx"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].Model != "gpt-5.1-codex" || ss[0].ContextUsage == nil || ss[0].ContextUsage.Size != 200000 {
		t.Fatalf("codex row = %+v", ss)
	}
	claude := filepath.Join(dir, "claude", "proj", "s.jsonl")
	write(t, claude, `{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":100,"cache_read_input_tokens":900,"output_tokens":20}}}
`)
	b := New(Config{Kind: Claude, Root: filepath.Join(dir, "claude"), SourceID: "cl"})
	ss, err = b.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].Model != "claude-sonnet-4-5" || ss[0].ContextUsage == nil || ss[0].ContextUsage.Used != 1000 {
		t.Fatalf("claude row = %+v", ss)
	}
}

func TestResolveSessionFileFindsClaudeProjectByCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := "/work/project"
	dir := filepath.Join(home, ".claude", "projects", claudeProjectSlug(cwd))
	path := filepath.Join(dir, "abc.jsonl")
	write(t, path, `{"type":"user","message":{"role":"user","content":"hi"}}`)
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(path, old, old)
	if got := ResolveSessionFile(Claude, nil, cwd); got != path {
		t.Errorf("resolved %q, want %q", got, path)
	}
}
