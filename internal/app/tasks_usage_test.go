package app

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
	"github.com/vst93/roost/internal/view"
)

func TestTaskDetailShowsAndCollapsesTokenUsage(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", State: tasks.RunDone}}, nil)
	usage := core.TokenUsage{Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100}
	a.tasks.detail.Usage = &usage
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()

	total := view.Tokens(int(usage.Total()))
	if !tt.HasText(total) {
		t.Fatalf("task usage header lacks total %q: %v", total, tt.Texts())
	}
	if a.tasks.usageExpanded {
		t.Fatal("task usage card should be collapsed by default")
	}
	if tt.HasText(S("composer.usageCacheRead")) {
		t.Fatalf("collapsed usage card still shows the breakdown: %v", tt.Texts())
	}

	if err := tt.Click(S("tasks.usage")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.tasks.usageExpanded {
		t.Fatal("clicking the collapsed usage card did not expand it")
	}
	for _, want := range []string{
		fmt.Sprintf("%s %s", S("composer.usageInput"), view.Tokens(1000)),
		fmt.Sprintf("%s %s", S("composer.usageOutput"), view.Tokens(300)),
		fmt.Sprintf("%s %s", S("composer.usageCacheRead"), view.Tokens(5000)),
		fmt.Sprintf("%s %s", S("composer.usageCacheWrite"), view.Tokens(200)),
		fmt.Sprintf("%s %s", S("composer.usageReasoning"), view.Tokens(100)),
	} {
		if !tt.HasText(want) {
			t.Fatalf("task usage breakdown lacks %q: %v", want, tt.Texts())
		}
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "$") {
		t.Fatalf("unpriced task showed a cost: %v", tt.Texts())
	}

	if err := tt.Click(S("tasks.usage")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tasks.usageExpanded || tt.HasText(S("composer.usageCacheRead")) {
		t.Fatalf("clicking the expanded usage card did not collapse it: %v", tt.Texts())
	}
	if !tt.HasText(total) {
		t.Fatalf("collapsed usage card lost its total %q: %v", total, tt.Texts())
	}
}

func TestTaskDetailShowsEstimatedCostWhenPricesConfigured(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", State: tasks.RunDone}}, nil)
	usage := core.TokenUsage{Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100}
	a.tasks.detail.Usage = &usage
	a.setSettings(func(st *store.Settings) {
		st.TokenPricing = store.TokenPricing{Input: 1, Output: 2, CacheRead: 0.1, CacheWrite: 0.5}
	})
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	// (1000*1 + 400*2 + 5000*0.1 + 200*0.5) / 1e6 = 0.0024
	if !tt.HasText("$0.0024") {
		t.Fatalf("task usage lacks estimated cost $0.0024: %v", tt.Texts())
	}
}

func TestTokenPricingCostAndParsing(t *testing.T) {
	p := store.TokenPricing{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	cost, ok := p.Cost(core.TokenUsage{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite: 1_000_000})
	if !ok || math.Abs(cost-22.05) > 1e-9 {
		t.Fatalf("cost = %v ok=%v, want 22.05", cost, ok)
	}
	if _, ok := (store.TokenPricing{}).Cost(core.TokenUsage{Input: 1}); ok {
		t.Fatal("zero pricing should report no cost")
	}
	for raw, want := range map[string]float64{"": 0, " 1.25 ": 1.25, "0": 0} {
		got, valid := parsePriceField(raw)
		if !valid || got != want {
			t.Fatalf("parsePriceField(%q) = %v, %v; want %v", raw, got, valid, want)
		}
	}
	for _, raw := range []string{"-1", "abc", "NaN", "Inf"} {
		if _, valid := parsePriceField(raw); valid {
			t.Fatalf("parsePriceField(%q) should be invalid", raw)
		}
	}
}

func TestSettingsShowsTokenPricingFields(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "linux"
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	for _, key := range []string{
		"settings.tokenPricing", "settings.tokenPricingInput", "settings.tokenPricingOutput",
		"settings.tokenPricingCacheRead", "settings.tokenPricingCacheWrite",
	} {
		if !tt.HasText(S(key)) {
			t.Fatalf("general settings lacks %q: %v", S(key), tt.Texts())
		}
	}
}

// When no manual token prices are configured, a server that derived a cost
// from the local Pi model catalog still shows that estimate.
func TestTaskDetailShowsServerModelPriceFallback(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", State: tasks.RunDone}}, nil)
	usage := core.TokenUsage{Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100}
	cost := 0.0042
	a.tasks.detail.Usage = &usage
	a.tasks.detail.UsageCostUSD = &cost
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText("$0.0042") {
		t.Fatalf("task usage lacks the server cost estimate $0.0042: %v", tt.Texts())
	}
}
