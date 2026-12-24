package acp

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

// Not every ACP peer fills category consistently: a model or reasoning option
// keyed only by id must still reach the composer, and a separate provider
// option must be read rather than dropped.
func TestConfigOptionsMatchByIdAndProvider(t *testing.T) {
	var info core.Session
	applyConfig(&info, []configOption{
		{ID: "model", Current: []byte(`"gemini-2.5-pro"`)},
		{ID: "reasoning_effort", Current: []byte(`"high"`)},
		{ID: "provider", Current: []byte(`"vertex"`)},
	})
	if info.Model != "gemini-2.5-pro" || info.ThinkingEffort != core.ReasoningHigh || info.Provider != "vertex" {
		t.Fatalf("config = %+v", info)
	}
}
