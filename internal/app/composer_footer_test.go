package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The composer's footer answers "what will this turn run on", in the order a
// person asks it: the send key on the left, then the model, the thinking depth
// and the context window on the right.
//
// It used to be one sentence — "provider · model · depth · agent" — in which the
// three facts a person changes sat in the middle and the one they never change
// sat at the end, and only the context had a picture. The provider moved into the
// model's panel: a person picks a model, and the provider is how it is reached.
func TestTheComposerFooterNamesTheModelBeforeTheProvider(t *testing.T) {
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
		Model: "claude-sonnet-4.5", Provider: "anthropic", Tokens: &core.Tokens{In: 300, Out: 40}})
	s, _ := a.session()
	s.Status = core.StatusWorking
	s.Cwd = "/workspace/project"
	s.Model, s.Provider = "claude-sonnet-4.5", "anthropic"
	s.ThinkingEffort = core.ReasoningHigh
	s.ContextUsage = &core.ContextUsage{Used: 84000, Size: 200000}
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.refreshTranscript()
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	model, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": claude-sonnet-4.5")
	if !ok {
		t.Fatalf("the model is not its own control; the footer has %v", tt.Texts())
	}
	effort, ok := tt.AccessByRole(ui.RoleButton, S("composer.effort")+": high")
	if !ok {
		t.Fatalf("the thinking depth is not its own control; the footer has %v", tt.Texts())
	}
	context, ok := tt.AccessByRole(ui.RoleButton, fmt.Sprintf(S("composer.contextPercent"), 42.0))
	if !ok {
		t.Fatalf("the context ring is missing; the footer has %v", tt.Texts())
	}

	// Model, then depth, then context, left to right.
	if model.Bounds.X >= effort.Bounds.X || effort.Bounds.X >= context.Bounds.X {
		t.Errorf("the footer reads model=%v depth=%v context=%v, want them in that order",
			model.Bounds, effort.Bounds, context.Bounds)
	}
	// The provider is not on the line: it is in the model's panel.
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleText && strings.Contains(n.Name, "Anthropic") {
			t.Errorf("the provider is on the footer line as %q", n.Name)
		}
	}
	// The send key is on the left, before any of them. A running turn shows
	// "Working" there instead, which is the more useful of the two.
	if !tt.HasText("Ctrl+Enter") && !tt.HasText("⌘+Enter") && !tt.HasText(S("composer.working")) {
		t.Errorf("nothing is on the left of the footer; it has %v", tt.Texts())
	}
}

// The model's panel says which provider serves it, and what the last response
// cost.
func TestTheModelChipOpensItsRoute(t *testing.T) {
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
		Model: "claude-sonnet-4.5", Provider: "anthropic", Tokens: &core.Tokens{In: 300, Out: 40}})
	s, _ := a.session()
	s.Status = core.StatusWorking
	s.Cwd = "/workspace/project"
	s.Model, s.Provider = "claude-sonnet-4.5", "anthropic"
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	chip, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": claude-sonnet-4.5")
	if !ok {
		t.Fatalf("no model chip; the footer has %v", tt.Texts())
	}
	tt.ClickAt(chip.Bounds.X+chip.Bounds.W/2, chip.Bounds.Y+chip.Bounds.H/2)
	tt.Frame()
	if !tt.HasText("Anthropic") {
		t.Errorf("the model's panel does not name its provider; it has %v", tt.Texts())
	}
}

// A phone has room for one of the three, and it is the context ring: the model
// and the depth are facts a person chose, and the ring is the one that changes by
// itself.
func TestAPhoneFooterKeepsTheContextRing(t *testing.T) {
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
		Model: "claude-sonnet-4.5", Provider: "anthropic", Tokens: &core.Tokens{In: 300, Out: 40}})
	a.platform = "ios"
	s, _ := a.session()
	s.Status = core.StatusWorking
	s.Cwd = "/workspace/project"
	s.Model, s.Provider = "claude-sonnet-4.5", "anthropic"
	s.ThinkingEffort = core.ReasoningHigh
	s.ContextUsage = &core.ContextUsage{Used: 84000, Size: 200000}
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	context, ok := tt.AccessByRole(ui.RoleButton, fmt.Sprintf(S("composer.contextPercent"), 42.0))
	if !ok || !rectInside(context.Bounds, 390, 844) {
		t.Fatalf("the context ring is not on a phone's footer: %+v (%v)", context, tt.Texts())
	}
	// The action button still has its own room, which is what the chips gave
	// up. A running turn shows Stop where Send would be.
	action := S("composer.stop")
	if _, ok := tt.AccessByRole(ui.RoleButton, action); !ok {
		action = S("composer.send")
	}
	if b, ok := tt.AccessByRole(ui.RoleButton, action); !ok || overlap(b.Bounds, context.Bounds) {
		t.Errorf("%q and the context ring overlap on a phone: %+v vs %+v", action, b.Bounds, context.Bounds)
	}
}

// The working directory is on the line, because which project a prompt is going
// to is a fact a person checks before they send it.
func TestTheComposerFooterNamesTheWorkingDirectory(t *testing.T) {
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
		Model: "claude-sonnet-4.5", Provider: "anthropic"})
	s, _ := a.session()
	s.Status = core.StatusWorking
	s.Cwd = "/home/tar/workspace/roost"
	s.Model, s.Provider = "claude-sonnet-4.5", "anthropic"
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	// The tail of the path, which is what tells one checkout from another.
	if !tt.HasText("roost") {
		t.Errorf("the working directory is not on the footer; it has %v", tt.Texts())
	}
	// The whole path is in the tooltip, not on the line.
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleText && n.Name == "/home/tar/workspace/roost" {
			t.Error("the footer prints the whole path instead of its tail")
		}
	}
}

// The thinking depth is a word, not a drawing: every glyph tried for it said
// something else.
func TestTheThinkingDepthIsAWord(t *testing.T) {
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
		Model: "m", Provider: "p"})
	s, _ := a.session()
	s.Status = core.StatusWorking
	s.Model, s.Provider = "m", "p"
	s.ThinkingEffort = core.ReasoningHigh
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.effort")+": high"); !ok {
		t.Fatalf("the thinking depth is not on the footer; it has %v", tt.Texts())
	}
}
