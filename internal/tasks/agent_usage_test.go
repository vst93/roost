package tasks

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

func TestClaudeTranscriptBlocksCountTokensOnce(t *testing.T) {
	events := []core.Event{
		// Both blocks belong to one Claude response (shared l1 prefix).
		{ID: "l1-0", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "m1", Tokens: &core.Tokens{In: 300, Out: 40, CacheRead: 100}},
		{ID: "l1-1", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "m1", Tokens: &core.Tokens{In: 300, Out: 40, CacheRead: 100}},
		{ID: "l2", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "m1", Tokens: &core.Tokens{In: 200, Out: 60}},
	}
	got := sessionUsageFromEvents(history.Claude, events, history.Metadata{})
	if got == nil {
		t.Fatal("no usage")
	}
	// Input excludes cache read: 200 + 200 = 400; output 40 + 60 = 100; cache read 100.
	if got.Input != 400 || got.Output != 100 || got.CacheRead != 100 || got.CacheWrite != 0 || got.total() != 600 {
		t.Fatalf("usage = %+v", got)
	}
}

func TestAgentSessionUsageReadsTranscriptAndConfiguredPrice(t *testing.T) {
	catalogDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", catalogDir)
	if err := os.WriteFile(filepath.Join(catalogDir, "models.json"), []byte(`{
  "providers": {"acme": {"models": [
    {"id": "m1", "contextWindow": 100000, "cost": {"input": 10, "output": 50, "cacheRead": 1, "cacheWrite": 12.5}}
  ]}}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	transcript := `{"type":"session","id":"s","version":3}
{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":"hi"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","model":"m1","provider":"acme","content":[{"type":"text","text":"ok"}],"usage":{"input":1000,"output":200,"cacheRead":500,"cacheWrite":100,"reasoning":50}}}
{"type":"message","id":"a2","parentId":"a1","message":{"role":"assistant","model":"m1","provider":"acme","content":[{"type":"text","text":"done"}],"usage":{"input":2000,"output":100,"cacheRead":0,"cacheWrite":0}}}
`
	if err := os.WriteFile(path, []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := agentSessionUsage(context.Background(), path, "pi")
	if !ok || got == nil {
		t.Fatalf("usage missing: %+v ok=%v", got, ok)
	}
	if got.Input != 3000 || got.Output != 300 || got.CacheRead != 500 || got.CacheWrite != 100 || got.Reasoning != 50 || got.total() != 3900 {
		t.Fatalf("usage = %+v", got)
	}
	wantCost := (3000*10.0 + 300*50.0 + 500*1.0 + 100*12.5) / 1e6
	if math.Abs(got.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("cost = %v, want %v", got.CostUSD, wantCost)
	}
}

func TestTaskTokenUsageCountsReusedSessionOnce(t *testing.T) {
	runs := []Run{
		{ID: "r1", Session: SessionRef{Agent: "pi", Session: "/tmp/s1.jsonl"}, Usage: &TokenUsage{Input: 100, Output: 20}},
		{ID: "r2", Session: SessionRef{Agent: "pi", Session: "/tmp/s1.jsonl"}, Usage: &TokenUsage{Input: 300, Output: 50}},
		{ID: "r3", Session: SessionRef{Agent: "pi", Session: "/tmp/s2.jsonl"}, Usage: &TokenUsage{Input: 70, Output: 10, CostUSD: 0.5}},
		{ID: "r4", Session: SessionRef{Agent: "acp"}, Usage: &TokenUsage{Input: 5, Output: 5}},
	}
	got := storedTaskTokenUsage(runs)
	if got == nil {
		t.Fatal("no total usage")
	}
	if got.Input != 375 || got.Output != 65 || math.Abs(got.CostUSD-0.5) > 1e-9 {
		t.Fatalf("task usage = %+v", got)
	}
	if nilTotal := storedTaskTokenUsage([]Run{{ID: "r5"}}); nilTotal != nil {
		t.Fatalf("empty runs usage = %+v", nilTotal)
	}
}

func TestRunUsagePersistsAndDetailAggregatesIt(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "metered"})
	if err != nil {
		t.Fatal(err)
	}
	mod := NewModule(st, t.TempDir(), "")
	session := SessionRef{Agent: "pi", Session: "/tmp/session.jsonl"}
	r1, err := st.CreateRun(ctx, Run{TaskID: tk.ID, State: RunDone, Session: session})
	if err != nil {
		t.Fatal(err)
	}
	r1.Usage = &TokenUsage{Input: 100, Output: 20, CacheRead: 10, CacheWrite: 5, CostUSD: 0.01}
	if err := mod.saveRun(ctx, &r1); err != nil {
		t.Fatal(err)
	}
	// A second run on the same session stores the newer cumulative snapshot.
	r2, err := st.CreateRun(ctx, Run{TaskID: tk.ID, State: RunDone, Session: session,
		Usage: &TokenUsage{Input: 250, Output: 40, CacheRead: 30, CacheWrite: 5, CostUSD: 0.03}})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListRuns(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0].Usage == nil || runs[0].Usage.Input != 100 || runs[1].Usage == nil || runs[1].Usage.Input != 250 {
		t.Fatalf("stored runs = %+v", runs)
	}
	var resp struct {
		Task Task  `json:"task"`
		Runs []Run `json:"runs"`
	}
	rec := doJSON(t, h, http.MethodGet, "/tasks/"+tk.ID, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.Usage == nil || resp.Task.Usage.Input != 250 || resp.Task.Usage.Output != 40 || resp.Task.Usage.CacheRead != 30 || resp.Task.Usage.CacheWrite != 5 {
		t.Fatalf("detail usage = %+v", resp.Task.Usage)
	}
	if resp.Task.UsageCostUSD == nil || math.Abs(*resp.Task.UsageCostUSD-0.03) > 1e-9 {
		t.Fatalf("detail cost = %v, want 0.03", resp.Task.UsageCostUSD)
	}
	_ = r2
}

func TestCodexSessionUsageUsesCumulativeMetadataAndPrice(t *testing.T) {
	catalogDir := t.TempDir()
	t.Setenv("CODEX_HOME", catalogDir)
	if err := os.WriteFile(filepath.Join(catalogDir, "models.json"), []byte(`{
  "providers": {"openai": {"models": [
    {"id": "gpt-5-codex", "contextWindow": 200000, "cost": {"input": 2, "output": 10, "cacheRead": 0.1, "cacheWrite": 2.5}}
  ]}}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rollout-x.jsonl")
	body := `{"type":"session_meta","payload":{"id":"s","cwd":"/repo","model_provider":"openai","model":"gpt-5-codex"}}
{"type":"turn_context","payload":{"model":"gpt-5-codex","effort":"high"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":200,"cache_write_input_tokens":50,"output_tokens":300,"reasoning_output_tokens":20,"total_tokens":1350},"model_context_window":200000}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := agentSessionUsage(context.Background(), path, "codex")
	if !ok || got == nil {
		t.Fatalf("usage missing: %+v ok=%v", got, ok)
	}
	if got.Input != 750 || got.Output != 300 || got.CacheRead != 200 || got.CacheWrite != 50 || got.Reasoning != 20 {
		t.Fatalf("usage = %+v", got)
	}
	wantCost := (750*2.0 + 300*10.0 + 200*0.1 + 50*2.5) / 1e6
	if math.Abs(got.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("cost = %v, want %v", got.CostUSD, wantCost)
	}
}

func TestTaskTokenUsageUsesStoredSnapshotForACPRunCost(t *testing.T) {
	runs := []Run{{
		ID: "r1", Session: SessionRef{Source: "acp", Agent: "acp", Session: "sess-1"},
		Usage: &TokenUsage{Input: 100, Output: 20, CostUSD: 0.12, CostKnown: true, CostComplete: true},
	}}
	got := taskTokenUsage(context.Background(), runs)
	if got == nil || got.CostUSD != 0.12 || !got.CostKnown || !got.CostComplete {
		t.Fatalf("task usage = %+v, want stored ACP cost 0.12", got)
	}
}
