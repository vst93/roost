package hermes

import (
	"context"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// session.info reports the route and may carry the context reading in its
// nested usage object or top-level context_length; both shapes are read.
func TestSessionInfoReadingCarriesNestedContext(t *testing.T) {
	used := int64(42000)
	info := infoFrame{
		Model: "claude-opus-4-5", Provider: "anthropic", ContextLength: 200000,
		ReasoningEffort: "high", ReasoningWire: "high",
		Usage: infoUsage{ContextUsed: &used, ContextMax: 200000},
	}
	got := info.reading()
	if got == nil {
		t.Fatal("no reading")
	}
	if got.Model != info.Model || got.Provider != info.Provider || got.Context == nil ||
		*got.Context != (core.ContextUsage{Used: 42000, Size: 200000}) ||
		got.Reasoning.Level != core.ReasoningHigh {
		t.Fatalf("reading = %+v", got)
	}
	// A fresh session may report only the window: keep it, marked unmeasured
	// (Used -1) so the UI shows the size instead of losing the window, without
	// claiming zero occupancy for a conversation that could already hold history.
	onlyWindow := infoFrame{Model: "m", ContextLength: 200000}
	if r := onlyWindow.reading(); r == nil || r.Model != "m" || r.Context == nil || *r.Context != (core.ContextUsage{Used: -1, Size: 200000}) {
		t.Fatalf("window-only reading = %+v", r)
	}
}

// session.create already names the route the new session will run on.
func TestCreateReturnsTheInitialRoute(t *testing.T) {
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		if method == "session.create" {
			return map[string]any{
				"session_id": "rt1", "stored_session_id": "saved1",
				"info": map[string]any{
					"model": "claude-opus-4-5", "provider": "anthropic",
					"cwd": "/work/new", "reasoning_effort": "high",
					"context_length": 200000,
				},
			}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)
	s, err := a.Create(context.Background(), adapter.CreateOptions{Title: "New"})
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "saved1" || s.Model != "claude-opus-4-5" || s.Provider != "anthropic" ||
		s.Cwd != "/work/new" || s.ThinkingEffort != core.ReasoningHigh {
		t.Fatalf("created session = %+v", s)
	}
	if s.ContextUsage == nil || *s.ContextUsage != (core.ContextUsage{Used: -1, Size: 200000}) {
		t.Fatalf("new session context window = %+v", s.ContextUsage)
	}
}
