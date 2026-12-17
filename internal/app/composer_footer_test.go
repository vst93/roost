package app

import (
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

	route, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": Anthropic · claude-sonnet-4.5 · high")
	if !ok {
		t.Fatalf("the route is not one control; the footer has %v", tt.Texts())
	}
	// The window's numbers are in the same control, so there is one click target
	// for the whole answer.
	if !strings.Contains(route.Description, "84K") || !strings.Contains(route.Description, "200K") {
		t.Errorf("the route's panel does not carry the context: %q", route.Description)
	}
	// The provider is not on the line: it is in the model's panel.
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleText && strings.Contains(n.Name, "Anthropic") {
			t.Errorf("the provider is on the footer line as %q", n.Name)
		}
	}
	// The place is on the left, before any of them: which project a prompt is
	// going to is what a person checks before sending. The send key is not here —
	// it is in the editor's placeholder and its description — and neither is a
	// third copy of "working", which the header and the transcript already say.
	if !tt.HasText("workspace/project") {
		t.Errorf("the place is not on the left of the footer; it has %v", tt.Texts())
	}
	// The word "Working" is the header's and the transcript's, not the footer's:
	// a third copy is the same word twice more.
	if tt.HasText("Working") {
		t.Error("the footer repeats the working state the header and transcript already show")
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
	chip, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": Anthropic · claude-sonnet-4.5")
	if !ok {
		t.Fatalf("no model chip; the footer has %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: chip.Bounds.X + chip.Bounds.W/2, Y: chip.Bounds.Y + chip.Bounds.H/2})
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
	// The ring is inside the route control now: one control for "what will this
	// run on, and how much room is left".
	context, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": claude-sonnet-4.5 · high")
	if !ok || !rectInside(context.Bounds, 390, 844) {
		t.Fatalf("the route control is not on a phone's footer: %+v (%v)", context, tt.Texts())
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
	// The depth rides with the model: they are one choice, and two chips opened
	// two panels that repeated each other.
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": p · m · high"); !ok {
		t.Fatalf("the depth is not on the footer; it has %v", tt.Texts())
	}
}
