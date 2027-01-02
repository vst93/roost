package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The session details page shows the whole conversation's consumption by
// bucket instead of the single last response, which said little about a long
// session.
func TestSessionDetailsShowsTotalUsageBreakdownAndDropsLastResponse(t *testing.T) {
	usage := core.TokenUsage{Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100}
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Usage", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", Agent: "hermes", Writable: true,
			TokenUsage: &usage,
		},
		events: []core.Event{{ID: "r1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "hi", Tokens: &core.Tokens{In: 300, Out: 40}}},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker()
	tt.Frame()
	if tt.HasText(S("composer.lastResponse")) {
		t.Fatalf("details page still shows the last response usage: %v", tt.Texts())
	}
	total := view.Tokens(int(usage.Total()))
	if !tt.HasText(total) {
		t.Fatalf("details page lacks total usage %q: %v", total, tt.Texts())
	}
	// Reasoning is part of output, so the chart splits it out as its own slice.
	for _, want := range []string{
		fmt.Sprintf("%s 1K · 15.2%%", S("composer.usageInput")),
		fmt.Sprintf("%s 5K · 75.8%%", S("composer.usageCacheRead")),
		fmt.Sprintf("%s 200 · 3.0%%", S("composer.usageCacheWrite")),
		fmt.Sprintf("%s 300 · 4.5%%", S("composer.usageOutput")),
		fmt.Sprintf("%s 100 · 1.5%%", S("composer.usageReasoning")),
	} {
		if !tt.HasText(want) {
			t.Fatalf("details page lacks usage slice %q: %v", want, tt.Texts())
		}
	}
}

// A source that only records per-response usage still gets a session total by
// summing the transcript, and events split into blocks count once per id.
func TestSessionDetailsSumsTranscriptUsageWhenRuntimeReportsNoTotal(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Sum", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", Agent: "pi", Writable: true,
		},
		events: []core.Event{
			{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "one", Tokens: &core.Tokens{In: 300, Out: 40, CacheRead: 100}},
			{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "two", Tokens: &core.Tokens{In: 300, Out: 40, CacheRead: 100}},
			{ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "three", Tokens: &core.Tokens{In: 200, Out: 60}},
		},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker()
	tt.Frame()
	// 200 + 200 input, 40 + 60 output, 100 cache read.
	if !tt.HasText(view.Tokens(600)) {
		t.Fatalf("details page lacks summed total %q: %v", view.Tokens(600), tt.Texts())
	}
	for _, want := range []string{
		fmt.Sprintf("%s 400 · 66.7%%", S("composer.usageInput")),
		fmt.Sprintf("%s 100 · 16.7%%", S("composer.usageOutput")),
		fmt.Sprintf("%s 100 · 16.7%%", S("composer.usageCacheRead")),
	} {
		if !tt.HasText(want) {
			t.Fatalf("details page lacks summed slice %q: %v", want, tt.Texts())
		}
	}
}

func TestModelSearchMatchesWordsInAnyOrderAndSubsequences(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Search", Status: core.StatusIdle,
			Model: "p00-m0", Provider: "provider-00", Writable: true,
		},
		models: []core.ModelOption{
			{ID: "p00-m0", Name: "Base Model", Provider: "provider-00", Current: true},
			{ID: "p05-m2", Name: "Model 05 2", Provider: "provider-05"},
			{ID: "gptx", Name: "GPT X", Provider: "provider-09"},
		},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker(routePickerModel)
	for i := 0; i < 30 && !tt.HasText("Base Model"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if err := tt.Click(S("composer.modelSearch")); err != nil {
		t.Fatalf("click search: %v", err)
	}
	tt.Type("2 05 model")
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("Model 05 2 · provider-05"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("Model 05 2 · provider-05") || tt.HasText("Base Model") {
		t.Fatalf("multi-word search did not match in any order: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.modelSearchClear")); err != nil {
		t.Fatalf("clear search: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("composer.modelSearch")); err != nil {
		t.Fatalf("click search: %v", err)
	}
	tt.Type("gptx")
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("GPT X · provider-09"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("GPT X · provider-09") {
		t.Fatalf("subsequence search did not match GPT X: %v", tt.Texts())
	}
}

// With many providers the menu can be searched and its list scrolls, and the
// model list itself scrolls through an all-providers scope instead of being
// stuck on the first rows.
func TestProviderMenuSearchAndModelListScrollWithManyProviders(t *testing.T) {
	var models []core.ModelOption
	for p := 0; p < 40; p++ {
		for m := 0; m < 3; m++ {
			models = append(models, core.ModelOption{
				ID: fmt.Sprintf("p%02d-m%d", p, m), Name: fmt.Sprintf("Model %02d %d", p, m),
				Provider: fmt.Sprintf("provider-%02d", p), Current: p == 0 && m == 0,
			})
		}
	}
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Many", Status: core.StatusIdle,
			Model: "p00-m0", Provider: "provider-00", Writable: true,
		},
		models: models,
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker(routePickerModel)
	for i := 0; i < 40 && !tt.HasText("Model 00 0"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	tt.Frame()
	if err := tt.Click(S("composer.provider")); err != nil {
		t.Fatalf("open provider menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("composer.providerSearch")); !ok {
		t.Fatalf("provider menu lacks its search field: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.providerSearch")); err != nil {
		t.Fatalf("focus provider search: %v", err)
	}
	tt.Type("37")
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("provider-37"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("provider-37") || tt.HasText("provider-05") {
		t.Fatalf("provider search did not filter: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.providerSearchClear")); err != nil {
		t.Fatalf("clear provider search: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20; i++ {
		waitTickOf(a)
		tt.Frame()
		found := false
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleListItem && n.Name == "provider-00" && n.Bounds.H > 0 && !n.Offscreen {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	// Scroll the provider list to the end.
	var providerScroll ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleScroll && n.Bounds.W > 200 && n.Bounds.W < 300 && n.Bounds.H > 100 {
			providerScroll = n
		}
	}
	if providerScroll.Bounds.H == 0 {
		t.Fatal("provider list has no scroll area")
	}
	visible := func(within ui.Rect) []string {
		var names []string
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleListItem && !n.Offscreen && n.Bounds.H > 0 &&
				n.Bounds.X >= within.X && n.Bounds.X < within.X+within.W {
				names = append(names, n.Name)
			}
		}
		return names
	}
	before := fmt.Sprint(visible(providerScroll.Bounds))
	tt.Wheel(ui.Point{X: providerScroll.Bounds.X + providerScroll.Bounds.W/2, Y: providerScroll.Bounds.Y + providerScroll.Bounds.H/2}, 0, 5000, false, 0)
	for i := 0; i < 8; i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if after := fmt.Sprint(visible(providerScroll.Bounds)); after == before {
		t.Fatalf("provider list did not scroll: %v", before)
	}
	if err := tt.Click("provider-39"); err != nil {
		t.Fatalf("pick provider-39 after scrolling: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("Model 39 0"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("Model 39 0") {
		t.Fatalf("picked provider did not scope models: %v", tt.Texts())
	}

	// Choose All and scroll the model list through the providers.
	if err := tt.Click(S("composer.provider")); err != nil {
		t.Fatalf("open provider menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("composer.allProviders")); err != nil {
		t.Fatalf("choose all providers: %v", err)
	}
	tt.Frame()
	for i := 0; i < 30 && !tt.HasText("Model 01 0"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	tt.Frame()
	var modelScroll ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleScroll && n.Bounds.W > 300 {
			modelScroll = n
		}
	}
	if modelScroll.Bounds.H == 0 {
		t.Fatal("model list has no scroll area")
	}
	firstModel := func() string {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && !n.Offscreen && n.Bounds.H > 0 &&
				n.Bounds.X >= modelScroll.Bounds.X && n.Bounds.X < modelScroll.Bounds.X+modelScroll.Bounds.W &&
				n.Bounds.Y >= modelScroll.Bounds.Y && n.Bounds.Y < modelScroll.Bounds.Y+modelScroll.Bounds.H {
				return n.Name
			}
		}
		return ""
	}
	beforeModel := firstModel()
	tt.Wheel(ui.Point{X: modelScroll.Bounds.X + modelScroll.Bounds.W/2, Y: modelScroll.Bounds.Y + modelScroll.Bounds.H/2}, 0, 1000, false, 0)
	for i := 0; i < 8; i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if after := firstModel(); after == "" || after == beforeModel {
		t.Fatalf("model list did not scroll in all-providers scope: before=%q after=%q", beforeModel, after)
	}
}

// A runtime without an in-window model catalog falls back to the agent's
// /model command in the composer, instead of jumping into terminal mode.
func TestAgentModelFallbackStaysInChat(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Fallback", Status: core.StatusIdle,
			Model: "model-a", Writable: true,
		},
	}
	a, k, _ := mediaApp(t, f)
	open := ui.NewSignal(true)
	a.openAgentModelCommand(k, open)
	if open.Peek() {
		t.Error("the fallback left the route card open")
	}
	if a.termOpen.Peek() {
		t.Error("the model fallback jumped into terminal mode")
	}
	if got := a.composer.Peek(); got != "/model " {
		t.Errorf("composer = %q, want /model command", got)
	}
}

// The session info card shows reported or agent-configured cost, and marks it
// unavailable rather than inventing a dollar amount when nothing priced it.
func TestSessionDetailsCostRowShowsAmountOrUnavailable(t *testing.T) {
	usage := core.TokenUsage{
		Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100,
		CostUSD: 0.12, CostKnown: true, CostComplete: true,
	}
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Cost", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", Agent: "hermes", Writable: true,
			TokenUsage: &usage,
		},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker()
	tt.Frame()
	if !tt.HasText(S("composer.cost")+": $0.120") && !tt.HasText("$0.120") {
		t.Fatalf("details page lacks reported cost: %v", tt.Texts())
	}

	unpriced := core.TokenUsage{Input: 1000, Output: 400}
	f2 := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Unpriced", Status: core.StatusIdle,
			Model: "unknown-model", Provider: "unknown", Agent: "hermes", Writable: true,
			TokenUsage: &unpriced,
		},
	}
	a2, _, tt2 := mediaApp(t, f2)
	a2.openRoutePicker()
	tt2.Frame()
	if !tt2.HasText(S("composer.costUnavailable")) {
		t.Fatalf("unpriced details page lacks unavailable cost: %v", tt2.Texts())
	}
}
