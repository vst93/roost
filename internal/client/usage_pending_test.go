package client

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// A freshly created session can report its route and context before the next
// list poll carries the row. That first reading is the only one a new chat has
// until its first turn, so the client keeps it for mergeLocked to attach.
func TestUsageForASessionNotYetListedIsKept(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	k := core.SessionKey{Source: "demo", ID: "fresh"}
	window := core.ContextUsage{Used: 0, Size: 200000}
	usage := core.SessionUsage{
		Model: "claude-sonnet-4.5", Provider: "anthropic", Context: &window,
		Reasoning: core.Reasoning{Level: core.ReasoningHigh, Raw: "high"},
	}
	if !src.push(core.Notice{Session: k.ID, Usage: &usage}) {
		t.Fatal("watch unavailable")
	}
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, ok := c.liveUsage[k]
		return ok
	})
	mergeLikeRefresh(c, k.Source, []core.Session{{
		ID: k.ID, Title: "New session", Status: core.StatusIdle, Updated: time.Now(),
	}})
	s, ok := c.Session(k)
	if !ok {
		t.Fatal("the new session was not merged")
	}
	if s.Model != "claude-sonnet-4.5" || s.Provider != "anthropic" ||
		s.ContextUsage == nil || *s.ContextUsage != window ||
		s.ThinkingEffort != core.ReasoningHigh || s.ThinkingRaw != "high" {
		t.Fatalf("the first route reading was dropped: %+v", s)
	}
}

// A later partial reading must not erase the route or context that an earlier
// one reported; the runtime sends each field as it learns it.
func TestLiveUsageKeepsFieldsAcrossPartialReadings(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	k := core.SessionKey{Source: "demo", ID: "s4"}
	window := core.ContextUsage{Used: 100, Size: 200000}
	push := func(u core.SessionUsage) {
		t.Helper()
		if !src.push(core.Notice{Session: k.ID, Usage: &u}) {
			t.Fatal("watch unavailable")
		}
	}
	push(core.SessionUsage{Model: "m", Provider: "p", Context: &window})
	push(core.SessionUsage{Reasoning: core.Reasoning{Level: core.ReasoningLow, Raw: "low"}})
	mergeLikeRefresh(c, "demo", []core.Session{{ID: k.ID, Status: core.StatusIdle}})
	s, _ := c.Session(k)
	if s.Model != "m" || s.Provider != "p" || s.ContextUsage == nil || *s.ContextUsage != window || s.ThinkingEffort != core.ReasoningLow {
		t.Fatalf("partial reading erased earlier fields: %+v", s)
	}
}
