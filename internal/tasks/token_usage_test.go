package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func writeTranscript(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A task's usage sums the distinct agent sessions its runs used. A Claude row
// split into several content blocks is still one response and must count once,
// and a session reused across runs must not be counted twice.
func TestTaskTokenUsageSumsDistinctAgentSessions(t *testing.T) {
	claude := writeTranscript(t, "claude.jsonl", `{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-5","content":"one","usage":{"input_tokens":100,"cache_read_input_tokens":400,"cache_creation_input_tokens":50,"output_tokens":20,"output_tokens_details":{"thinking_tokens":5}}}}
{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"two"},{"type":"tool_use","name":"Read","input":{"file_path":"a.go"}}],"usage":{"input_tokens":50,"cache_read_input_tokens":100,"output_tokens":10}}}
`)
	runs := []Run{
		{ID: "r1", Session: SessionRef{Agent: "claude", Session: claude}},
		{ID: "r2", Session: SessionRef{Agent: "claude", Session: claude}},
	}
	got := taskTokenUsage(context.Background(), runs)
	want := core.TokenUsage{Input: 150, Output: 30, CacheRead: 500, CacheWrite: 50, Reasoning: 5}
	if got == nil || *got != want || got.Total() != 730 {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

// Codex records cumulative counters in token_count events, so its metadata
// total is the whole session rather than a sum of per-response rows.
func TestTaskTokenUsageReadsCodexCumulativeTotal(t *testing.T) {
	codex := writeTranscript(t, "rollout.jsonl", `{"type":"session_meta","payload":{"model_provider":"openai","model":"gpt-5.1-codex"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":4000,"cached_input_tokens":1000,"cache_write_input_tokens":300,"output_tokens":200,"reasoning_output_tokens":50,"total_tokens":4200},"total_token_usage":{"input_tokens":10000,"cached_input_tokens":2000,"cache_write_input_tokens":100,"output_tokens":500,"reasoning_output_tokens":100,"total_tokens":10500}}}}
`)
	runs := []Run{{ID: "r1", Session: SessionRef{Agent: "codex", Session: codex}}}
	got := taskTokenUsage(context.Background(), runs)
	want := core.TokenUsage{Input: 7900, Output: 500, CacheRead: 2000, CacheWrite: 100, Reasoning: 100}
	if got == nil || *got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

// The detail endpoint carries the computed usage with the task it describes.
func TestTaskDetailEndpointIncludesTokenUsage(t *testing.T) {
	st, h := newTestAPI(t)
	ctx := context.Background()
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "count tokens"})
	if err != nil {
		t.Fatal(err)
	}
	claude := writeTranscript(t, "claude.jsonl", `{"type":"assistant","message":{"role":"assistant","content":"hi","usage":{"input_tokens":10,"cache_read_input_tokens":20,"cache_creation_input_tokens":3,"output_tokens":4}}}
`)
	if _, err := st.CreateRun(ctx, Run{
		TaskID: tk.ID, State: RunDone,
		Session: SessionRef{Agent: "claude", Session: claude},
	}); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, http.MethodGet, "/tasks/"+tk.ID, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Task Task `json:"task"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := core.TokenUsage{Input: 10, Output: 4, CacheRead: 20, CacheWrite: 3}
	if body.Task.Usage == nil || *body.Task.Usage != want {
		t.Fatalf("task usage = %+v, want %+v", body.Task.Usage, want)
	}
}
