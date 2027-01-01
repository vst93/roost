package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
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

func TestTaskDetailShowsAgentReportedCost(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", State: tasks.RunDone}}, nil)
	usage := core.TokenUsage{
		Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100,
		CostUSD: 0.0024, CostKnown: true, CostComplete: true,
	}
	a.tasks.detail.Usage = &usage
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText("$0.0024") {
		t.Fatalf("task usage lacks reported cost $0.0024: %v", tt.Texts())
	}
	if err := tt.Click(S("tasks.usage")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(S("tasks.usage.cost") + ": $0.0024") {
		t.Fatalf("task usage lacks the cost label: %v", tt.Texts())
	}
}

func TestTaskDetailMarksCostUnavailableWithoutPrice(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", State: tasks.RunDone}}, nil)
	usage := core.TokenUsage{Input: 1000, Output: 400}
	a.tasks.detail.Usage = &usage
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText(S("tasks.usage.costUnavailable")) {
		t.Fatalf("unpriced task usage lacks unavailable mark: %v", tt.Texts())
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "$") {
		t.Fatalf("unpriced task showed a dollar amount: %v", tt.Texts())
	}
}

func TestSettingsNoLongerShowsTokenPricingFields(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "linux"
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	for _, key := range []string{
		"settings.tokenPricing", "settings.tokenPricingInput", "settings.tokenPricingOutput",
	} {
		if tt.HasText(key) {
			t.Fatalf("general settings still shows %q: %v", key, tt.Texts())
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
