package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
	"github.com/vst93/roost/internal/view"
)

func TestTaskDetailShowsCollapsibleTokenUsageAndCost(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", Seq: 1, State: tasks.RunDone}}, nil)
	usage := tasks.TokenUsage{Input: 3000, Output: 500, CacheRead: 1000, CacheWrite: 200, Reasoning: 100, CostUSD: 0.1234}
	a.tasks.detail.Usage = &usage
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText(S("tasks.usage.title")) {
		t.Fatalf("detail lacks the usage card: %q", tt.Texts())
	}
	total := usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite
	if !tt.HasText(fmt.Sprintf("%s %s", view.Tokens(int(total)), S("composer.usageTokens"))) {
		t.Fatalf("detail lacks total token count: %q", tt.Texts())
	}
	if !tt.HasText(view.CostUSD(usage.CostUSD)) {
		t.Fatalf("detail lacks estimated cost: %q", tt.Texts())
	}
	if tt.HasText(S("composer.usageCacheRead")) {
		t.Fatalf("breakdown was not folded: %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.usage.title")); err != nil {
		t.Fatalf("expand usage: %v", err)
	}
	tt.Frame()
	if !a.tasks.usageOpen {
		t.Fatal("usage card did not expand")
	}
	for _, want := range []string{
		fmt.Sprintf("%s %s · %s", S("composer.usageInput"), view.Tokens(3000), contextPercentText(3000.0/float64(total))),
		fmt.Sprintf("%s %s · %s", S("composer.usageOutput"), view.Tokens(400), contextPercentText(400.0/float64(total))),
		fmt.Sprintf("%s %s · %s", S("composer.usageReasoning"), view.Tokens(100), contextPercentText(100.0/float64(total))),
		fmt.Sprintf("%s %s · %s", S("composer.usageCacheRead"), view.Tokens(1000), contextPercentText(1000.0/float64(total))),
		fmt.Sprintf("%s %s · %s", S("composer.usageCacheWrite"), view.Tokens(200), contextPercentText(200.0/float64(total))),
	} {
		if !tt.HasText(want) {
			t.Fatalf("expanded usage lacks %q: %q", want, tt.Texts())
		}
	}
	if !tt.HasText(S("tasks.usage.cost")) || !tt.HasText(S("tasks.usage.costHint")) {
		t.Fatalf("expanded usage lacks cost details: %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.usage.title")); err != nil {
		t.Fatalf("collapse usage: %v", err)
	}
	tt.Frame()
	if a.tasks.usageOpen || tt.HasText(S("composer.usageCacheRead")) {
		t.Fatal("usage card did not collapse again")
	}
}

func TestPhoneTaskDetailShowsTokenUsageCard(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", Seq: 1, State: tasks.RunDone}}, nil)
	a.platform = "ios"
	a.tasks.detail.Usage = &tasks.TokenUsage{Input: 1200, Output: 300, CacheRead: 400, CacheWrite: 100}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText(S("tasks.usage.title")) {
		t.Fatalf("phone detail lacks usage card: %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.usage.title")); err != nil {
		t.Fatalf("expand phone usage: %v", err)
	}
	tt.Frame()
	if !tt.HasText(fmt.Sprintf("%s %s · %s", S("composer.usageCacheRead"), view.Tokens(400), contextPercentText(400.0/2000.0))) {
		t.Fatalf("phone detail lacks expanded usage breakdown: %q", tt.Texts())
	}
}
