package acp

import (
	"encoding/json"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestSessionMetadataReportsContextWithoutAddingEvents(t *testing.T) {
	c := &connection{agent: "hermes-agent", sessions: make(map[string]*session), wake: make(chan struct{}, 1)}
	update := func(body string) {
		c.handle(packet{Method: "session/update", Params: json.RawMessage(`{"sessionId":"one","update":` + body + `}`)})
	}
	update(`{"sessionUpdate":"usage_update","used":0,"size":128000}`)
	update(`{"sessionUpdate":"config_option_update","configOptions":[{"category":"speed","currentValue":true},{"category":"model","currentValue":"openrouter:anthropic/model-a"},{"category":"thought_level","currentValue":"high"}]}`)
	if got := c.sessions["one"].info; got.Model != "anthropic/model-a" || got.Provider != "openrouter" || got.ThinkingEffort != "high" || got.ContextUsage == nil || got.ContextUsage.Used != 0 {
		t.Fatalf("initial session metadata: %+v", got)
	}
	update(`{"sessionUpdate":"usage_update","used":42000,"size":128000}`)
	update(`{"sessionUpdate":"usage_update","size":128000}`)
	s := c.sessions["one"]
	if got := s.info.ContextUsage; got == nil || *got != (core.ContextUsage{Used: 42000, Size: 128000}) || len(s.events) != 0 || len(c.notices) != 3 {
		t.Fatalf("got usage %+v, %d events and %d notices", got, len(s.events), len(c.notices))
	}
	update(`{"sessionUpdate":"config_option_update","configOptions":[{"category":"model","currentValue":"custom:team:anthropic/model-a"}]}`)
	if s.info.Model != "anthropic/model-a" || s.info.Provider != "custom:team" || s.info.ContextUsage != nil || c.notices[2].SessionInfo.ContextUsage.Used != 42000 {
		t.Fatal("model switch must clear occupancy and leave earlier snapshots intact")
	}
}

func TestACPUsageUpdateCarriesReportedCost(t *testing.T) {
	c := &connection{agent: "hermes-agent", sessions: make(map[string]*session), wake: make(chan struct{}, 1)}
	c.handle(packet{Method: "session/update", Params: json.RawMessage(`{"sessionId":"one","update":{"sessionUpdate":"usage_update","used":42000,"size":128000,"cost":{"amount":1.25,"currency":"USD"}}}`)})
	s := c.sessions["one"]
	if s.info.TokenUsage == nil || s.info.TokenUsage.CostUSD != 1.25 || !s.info.TokenUsage.CostKnown {
		t.Fatalf("cost usage = %+v", s.info.TokenUsage)
	}
	// Non-USD cost is not guessed into dollars.
	c.handle(packet{Method: "session/update", Params: json.RawMessage(`{"sessionId":"one","update":{"sessionUpdate":"usage_update","used":42000,"size":128000,"cost":{"amount":2,"currency":"EUR"}}}`)})
	if s.info.TokenUsage.CostUSD != 1.25 {
		t.Fatalf("eur cost overwrote usd: %+v", s.info.TokenUsage)
	}
}
