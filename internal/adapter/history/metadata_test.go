package history

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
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
	if meta.Tokens == nil || meta.Tokens.In != 40702 || meta.Tokens.Out != 900 ||
		meta.Tokens.CacheRead != 40000 || meta.Tokens.CacheWrite != 700 {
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

// Linux installs may move an agent's store with CLAUDE_CONFIG_DIR, CODEX_HOME
// or PI_CODING_AGENT_DIR; the resolver and history listing must follow them.
func TestResolveSessionFileUsesEnvironmentOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	cwd := "/home/u/app"

	claudeConfig := filepath.Join(t.TempDir(), "claude-config")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeConfig)
	claudePath := filepath.Join(claudeConfig, "projects", claudeProjectSlug(cwd), "s.jsonl")
	write(t, claudePath, `{"type":"user","message":{"role":"user","content":"hi"}}`)
	if got := ResolveSessionFile(Claude, nil, cwd); got != claudePath {
		t.Errorf("CLAUDE_CONFIG_DIR resolved %q, want %q", got, claudePath)
	}

	codexHome := filepath.Join(t.TempDir(), "codex-home")
	t.Setenv("CODEX_HOME", codexHome)
	codexPath := filepath.Join(codexHome, "sessions", "2026", "12", "16", "rollout-c.jsonl")
	write(t, codexPath, `{"type":"session_meta","payload":{"cwd":"/home/u/app"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}}
`)
	if got := ResolveSessionFile(Codex, nil, cwd); got != codexPath {
		t.Errorf("CODEX_HOME resolved %q, want %q", got, codexPath)
	}

	piDir := filepath.Join(t.TempDir(), "pi-agent")
	t.Setenv("PI_CODING_AGENT_DIR", piDir)
	piPath := filepath.Join(piDir, "sessions", "--home-u-app--", "s.jsonl")
	write(t, piPath, `{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"hi"}}`)
	if got := ResolveSessionFile(Pi, nil, cwd); got != piPath {
		t.Errorf("PI_CODING_AGENT_DIR resolved %q, want %q", got, piPath)
	}
}

// Pi names a cwd bucket `--` + cwd without its leading slash, separators as
// dashes, + `--`. The old encoder kept the slash and produced `---`.
func TestPiProjectBucketEncoding(t *testing.T) {
	if got := piProjectPrefix("/home/u/app"); got != "--home-u-app" {
		t.Fatalf("pi prefix = %q, want --home-u-app", got)
	}
	if got := piProjectPrefix(`C:\Users\u\app`); got != "--C--Users-u-app" {
		t.Fatalf("windows pi prefix = %q", got)
	}
}

// Claude encodes every non-alphanumeric character as a dash and shortens long
// paths to their first 200 characters plus a hash suffix.
func TestClaudeProjectSlugMatchesClaudeCode(t *testing.T) {
	if got := claudeProjectSlug("/home/u/my_app.v2"); got != "-home-u-my-app-v2" {
		t.Fatalf("claude slug = %q", got)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	cwd := "/work/" + strings.Repeat("long-segment-", 20)
	encoded := claudeProjectSlug(cwd)
	if len(encoded) <= 200 {
		t.Fatalf("test path is too short: %d", len(encoded))
	}
	dir := filepath.Join(home, ".claude", "projects", encoded[:200]+"-deadbeef")
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"user","message":{"role":"user","content":"hi"}}`)
	if got := ResolveSessionFile(Claude, nil, cwd); got != path {
		t.Errorf("long claude bucket resolved %q, want %q", got, path)
	}
}

// A fresh Codex rollout that only wrote its session_meta header must not hide
// a resumed conversation in the same folder, and dates older than a week are
// still searched.
func TestCodexResolverSkipsEmptyHeaderAndOldDates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	cwd := "/work/app"
	old := filepath.Join(home, ".codex", "sessions", "2026", "11", "01", "rollout-old.jsonl")
	write(t, old, `{"type":"session_meta","payload":{"cwd":"/work/app"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"old question"}]}}
`)
	empty := filepath.Join(home, ".codex", "sessions", "2026", "12", "16", "rollout-new-empty.jsonl")
	write(t, empty, `{"type":"session_meta","payload":{"cwd":"/work/app"}}
`)
	now := time.Now()
	_ = os.Chtimes(old, now.Add(-time.Hour), now.Add(-time.Hour))
	_ = os.Chtimes(empty, now, now)
	if got := ResolveSessionFile(Codex, nil, cwd); got != old {
		t.Errorf("codex resolver picked %q, want %q", got, old)
	}
}

func TestCodexArchivedRolloutIsReadable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	cwd := "/work/app"
	dir := filepath.Join(home, ".codex", "sessions", "2026", "12", "01")
	path := filepath.Join(dir, "rollout-2026-12-01T10-00-00-archived.jsonl.zst")
	content := `{"type":"session_meta","payload":{"cwd":"/work/app","model_provider":"openai"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex","effort":"high"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"archived question"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"archived answer"}]}}
`
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw, err := zstd.NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got := ResolveSessionFile(Codex, nil, cwd); got != path {
		t.Fatalf("archived rollout resolved %q, want %q", got, path)
	}
	a := New(Config{Kind: Codex, Root: filepath.Join(home, ".codex", "sessions")})
	page, err := a.TranscriptPage(context.Background(), path, "", 50)
	if err != nil {
		t.Fatalf("read archived rollout: %v", err)
	}
	if len(page.Events) < 2 {
		t.Fatalf("archived rollout events = %d, want messages: %+v", len(page.Events), page.Events)
	}
	ss, err := a.List(context.Background())
	if err != nil || len(ss) != 1 {
		t.Fatalf("archived rollout list = %d, err %v", len(ss), err)
	}
}

func TestHistoryListFollowsEnvironmentRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	claudeConfig := filepath.Join(t.TempDir(), "claude-config")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeConfig)
	write(t, filepath.Join(claudeConfig, "projects", "-work-app", "s.jsonl"), `{"type":"user","message":{"role":"user","content":"hello from claude"}}`)
	a := New(Config{Kind: Claude, SourceID: "cl"})
	ss, err := a.List(context.Background())
	if err != nil || len(ss) != 1 {
		t.Fatalf("claude env list = %d, err %v", len(ss), err)
	}
	codexHome := filepath.Join(t.TempDir(), "codex-home")
	t.Setenv("CODEX_HOME", codexHome)
	write(t, filepath.Join(codexHome, "sessions", "2026", "12", "16", "rollout-x.jsonl"), `{"type":"session_meta","payload":{"cwd":"/work/app"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello from codex"}]}}
`)
	b := New(Config{Kind: Codex, SourceID: "cx"})
	ss, err = b.List(context.Background())
	if err != nil || len(ss) != 1 {
		t.Fatalf("codex env list = %d, err %v", len(ss), err)
	}
	piDir := filepath.Join(t.TempDir(), "pi-agent")
	t.Setenv("PI_CODING_AGENT_DIR", piDir)
	write(t, filepath.Join(piDir, "sessions", "--work-app--", "s.jsonl"), `{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"hello from pi"}}`)
	c := New(Config{Kind: Pi, SourceID: "pi"})
	ss, err = c.List(context.Background())
	if err != nil || len(ss) != 1 {
		t.Fatalf("pi env list = %d, err %v", len(ss), err)
	}
}

func TestSameDirectoryNormalizesWindowsPaths(t *testing.T) {
	if !sameDirectory(`C:\Users\Dev\Repo`, `c:/users/dev/repo/`) {
		t.Error("Windows path spelling differences should name the same directory")
	}
	if sameDirectory("/home/u/app", "/home/u/other") {
		t.Error("different Unix directories matched")
	}
	if !sameDirectory(`C:\Users\a\b`, "c:/users/a/b/") {
		t.Error("Windows separators, drive case and trailing slash should match")
	}
	if !sameDirectory("/home/u/app/", "/home/u/app") {
		t.Error("trailing slash should not change a Unix directory")
	}
}

// A Pi session records its route on start, before the first response fills
// any context. The window comes from Pi's catalog, so the freshly opened pane
// has a complete route and a truthful empty occupancy.
func TestPiNewSessionReportsZeroContextWithCatalogWindow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", home)
	models := `{"providers":{"magpie-local":{"models":[{"id":"group/dsv41","contextWindow":200000}]}}}`
	if err := os.WriteFile(filepath.Join(home, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new.jsonl")
	write(t, path, `{"type":"session","id":"s","version":3}
{"type":"model_change","id":"m","parentId":null,"provider":"magpie-local","modelId":"group/dsv41"}
{"type":"thinking_level_change","id":"t","parentId":"m","thinkingLevel":"high"}
`)
	meta := ReadMetadata(Pi, path)
	if meta.Context == nil || *meta.Context != (core.ContextUsage{Used: 0, Size: 200000}) {
		t.Fatalf("new session context = %+v", meta.Context)
	}
	if meta.Model != "group/dsv41" || meta.Provider != "magpie-local" {
		t.Fatalf("new session route = %q/%q", meta.Model, meta.Provider)
	}
}

func TestCodexMetadataReadsCumulativeTokenBuckets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	write(t, path, `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":4000,"cached_input_tokens":1000,"cache_write_input_tokens":300,"output_tokens":200,"reasoning_output_tokens":50,"total_tokens":4200},"total_token_usage":{"input_tokens":10000,"cached_input_tokens":2000,"cache_write_input_tokens":100,"output_tokens":500,"reasoning_output_tokens":100,"total_tokens":10500}}}}`)
	meta := ReadMetadata(Codex, path)
	if meta.Tokens == nil || meta.Tokens.In != 4000 || meta.Tokens.Out != 200 ||
		meta.Tokens.CacheRead != 1000 || meta.Tokens.CacheWrite != 300 || meta.Tokens.Reasoning != 50 {
		t.Fatalf("last response tokens = %+v", meta.Tokens)
	}
	want := core.TokenUsage{Input: 7900, Output: 500, CacheRead: 2000, CacheWrite: 100, Reasoning: 100}
	if meta.TokenUsage == nil || *meta.TokenUsage != want || meta.TokenUsage.Total() != 10500 {
		t.Fatalf("cumulative tokens = %+v, want %+v", meta.TokenUsage, want)
	}
}
