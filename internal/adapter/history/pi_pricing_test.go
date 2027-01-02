package history

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestPiCatalogReadsConfiguredTokenPrices(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	models := `{
  "providers": {
    "acme": {
      "models": [
        {"id": "m1", "contextWindow": 1000, "cost": {
          "input": 10, "output": 50, "cacheRead": 1, "cacheWrite": 12.5,
          "tiers": [{"inputTokensAbove": 1000, "input": 20, "output": 60, "cacheRead": 2, "cacheWrite": 25}]
        }},
        {"id": "m2", "contextWindow": 2000}
      ],
      "modelOverrides": {
        "m2": {"cost": {"input": 1, "output": 2, "cacheRead": 0.5, "cacheWrite": 0.25}}
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	store := `{"cached": {"models": [{"id": "cached-model", "contextWindow": 4000, "cost": {"input": 0.3, "output": 1.2, "cacheRead": 0.006, "cacheWrite": 0}}]}}`
	if err := os.WriteFile(filepath.Join(dir, "models-store.json"), []byte(store), 0o644); err != nil {
		t.Fatal(err)
	}

	price, ok := PiModelPrice("m1", "acme")
	if !ok || price.Input != 10 || price.Output != 50 || price.CacheRead != 1 || price.CacheWrite != 12.5 || len(price.Tiers) != 1 {
		t.Fatalf("m1 price = %+v ok=%v", price, ok)
	}
	// Below the tier threshold the base rates apply; above it the tier wins.
	small := price.Cost(core.TokenUsage{Input: 100000, Output: 10000}, 100)
	wantSmall := (100000*10 + 10000*50) / 1e6
	if math.Abs(small-wantSmall) > 1e-9 {
		t.Fatalf("small cost = %v, want %v", small, wantSmall)
	}
	large := price.Cost(core.TokenUsage{Input: 500000, Output: 200000, CacheRead: 1000000, CacheWrite: 100000}, 1500000)
	wantLarge := (500000*20 + 200000*60 + 1000000*2 + 100000*25) / 1e6
	if math.Abs(large-wantLarge) > 1e-9 {
		t.Fatalf("large cost = %v, want %v", large, wantLarge)
	}

	overridden, ok := PiModelPrice("m2", "acme")
	if !ok || overridden.Input != 1 || overridden.Output != 2 {
		t.Fatalf("override price = %+v ok=%v", overridden, ok)
	}
	// An unknown provider falls back to a catalog that lists the model id.
	if fallback, ok := PiModelPrice("m1", "alias"); !ok || fallback.Input != 10 {
		t.Fatalf("fallback price = %+v ok=%v", fallback, ok)
	}
	// Cached provider models carry prices too.
	cached, ok := PiModelPrice("cached-model", "cached")
	if !ok || cached.Input != 0.3 || cached.Output != 1.2 || cached.CacheRead != 0.006 {
		t.Fatalf("cached price = %+v ok=%v", cached, ok)
	}
	if _, ok := PiModelPrice("missing-model", ""); ok {
		t.Fatal("unknown model returned a price")
	}
}

func TestAgentModelPriceUsesEachAgentsOwnCatalog(t *testing.T) {
	piDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", piDir)
	if err := os.WriteFile(filepath.Join(piDir, "models.json"), []byte(`{
  "providers": {"acme": {"models": [{"id": "m1", "contextWindow": 1000, "cost": {"input": 10, "output": 50, "cacheRead": 1, "cacheWrite": 12.5}}]}}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	codexDir := t.TempDir()
	t.Setenv("CODEX_HOME", codexDir)
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("model_catalog_json = \"catalog.json\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "catalog.json"), []byte(`{"models":[{"slug":"gpt-x","cost":{"input":2,"output":10,"cache_read":0.1,"cache_write":2.5}}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	if err := os.WriteFile(filepath.Join(claudeDir, "models.json"), []byte(`{
  "providers": {"anthropic": {"models": [{"id": "claude-x", "contextWindow": 200000, "cost": {"input": 3, "output": 15, "cacheRead": 0.3, "cacheWrite": 3.75}}]}}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, ok := EstimateCost(Pi, "m1", "acme", core.TokenUsage{Input: 1_000_000, Output: 1_000_000}); !ok || math.Abs(c-60) > 1e-9 {
		t.Fatalf("pi cost = %v ok=%v, want 60", c, ok)
	}
	if c, ok := EstimateCost(Codex, "gpt-x", "openai", core.TokenUsage{Input: 1_000_000, Output: 1_000_000}); !ok || math.Abs(c-12) > 1e-9 {
		t.Fatalf("codex cost = %v ok=%v, want 12", c, ok)
	}
	if c, ok := EstimateCost(Claude, "claude-x", "anthropic", core.TokenUsage{Input: 1_000_000, Output: 1_000_000}); !ok || math.Abs(c-18) > 1e-9 {
		t.Fatalf("claude cost = %v ok=%v, want 18", c, ok)
	}
	if _, ok := EstimateCost(Claude, "unknown-model", "", core.TokenUsage{Input: 100}); ok {
		t.Fatal("unknown model should have no configured price")
	}
}

func TestUsageFromEventsPrefersReportedCostAndFallsBackToCatalog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(`{
  "providers": {"acme": {"models": [{"id": "m1", "contextWindow": 1000, "cost": {"input": 2, "output": 10, "cacheRead": 0, "cacheWrite": 0}}]}}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	events := []core.Event{
		{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "m1", Provider: "acme", Tokens: &core.Tokens{In: 1000000, Out: 0, CostUSD: 7}},
		{ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "m1", Provider: "acme", Tokens: &core.Tokens{In: 1000000, Out: 0}},
		{ID: "a3", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "unknown", Provider: "x", Tokens: &core.Tokens{In: 100}},
	}
	u := UsageFromEvents(Pi, events, Metadata{})
	if u.Total() != 2_000_100 || math.Abs(u.CostUSD-9) > 1e-9 || !u.CostKnown || u.CostComplete {
		t.Fatalf("usage = %+v, want total 2000100 cost 9 known incomplete", u)
	}
	// A zero reported cost is no price; the catalog is not consulted for that
	// response when the agent explicitly reported zero? Zero means unknown.
	zero := UsageFromEvents(Pi, []core.Event{
		{ID: "z", Kind: core.EventMessage, Role: core.RoleAssistant, Model: "missing", Tokens: &core.Tokens{In: 10, Out: 1}},
	}, Metadata{})
	if zero.CostKnown || zero.CostUSD != 0 {
		t.Fatalf("unpriced usage = %+v", zero)
	}
}

func TestClaudeTranscriptGetsEstimatedCostFromItsOwnCatalog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(`{
  "providers": {"anthropic": {"models": [{"id": "claude-x", "cost": {"input": 3, "output": 15, "cacheRead": 0.3, "cacheWrite": 3.75}}]}}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	events := mapClaude(map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"role":    "assistant",
			"model":   "claude-x",
			"content": []any{map[string]any{"type": "text", "text": "hi"}},
			"usage": map[string]any{
				"input_tokens": 1_000_000, "cache_read_input_tokens": 0,
				"cache_creation_input_tokens": 0, "output_tokens": 0,
			},
		},
	}, 1)
	u := UsageFromEvents(Claude, events, Metadata{})
	if math.Abs(u.CostUSD-3) > 1e-9 || !u.CostKnown || !u.CostEstimated || !u.CostComplete {
		t.Fatalf("claude estimated usage = %+v, want cost 3", u)
	}
}
