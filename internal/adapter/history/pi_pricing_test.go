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
