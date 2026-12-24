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

// ACP is the generic protocol path: grouped model options expose their group
// as the provider label, and the session-support checks only advertise pickers
// for options the peer actually sent.
func TestACPGroupedModelsAndSessionSupport(t *testing.T) {
	modelOpts := []configOption{{
		ID: "model", Category: "model", Current: []byte(`"gpt-a"`),
		Options: []byte(`[{"group":"OpenAI","name":"OpenAI","options":[{"value":"gpt-a","name":"GPT A"},{"value":"gpt-b","name":"GPT B"}]},{"group":"Google","options":[{"value":"gemini-2.5-pro","name":"Gemini 2.5 Pro"}]}]`),
	}}
	effortOpts := []configOption{{
		ID: "thought_level", Category: "thought_level", Current: []byte(`"high"`),
		Options: []byte(`[{"value":"low","name":"Low"},{"value":"high","name":"High"}]`),
	}}
	s := &session{config: append(append([]configOption(nil), modelOpts...), effortOpts...)}
	c := &connection{wire: &wire{}, sessions: map[string]*session{"one": s}}
	a := &Adapter{state: c}
	sess := core.Session{ID: "one"}
	if !a.SupportsModels(sess) || !a.SupportsEfforts(sess) {
		t.Fatal("session advertising model and effort selects should support both")
	}
	if a.SupportsModels(core.Session{ID: "missing"}) {
		t.Error("unknown session should not claim model support")
	}
	models, err := a.Models(t.Context(), sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 || models[0].Provider != "OpenAI" || !models[0].Current || models[2].Provider != "Google" {
		t.Fatalf("grouped models = %+v", models)
	}
	s2 := &session{config: modelOpts}
	c.sessions["two"] = s2
	if a.SupportsEfforts(core.Session{ID: "two"}) {
		t.Error("a session without an effort select should not claim effort support")
	}
}
