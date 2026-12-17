package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A live session change reaches the composer without switching sessions: the
// footer's route, the context ring and the turn's controls are bindings on the
// window's state, not values read once as the composer was made.
func TestComposerFollowsLiveSessionChanges(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	k := a.selected.Get()
	s, ok := a.client.Session(k)
	if !ok {
		t.Fatal("the opened session is missing")
	}
	s.Model, s.Provider = "claude-sonnet-4.5", "anthropic"
	s.ThinkingEffort, s.ThinkingRaw = core.ReasoningHigh, "high"
	s.ContextUsage = &core.ContextUsage{Used: 84000, Size: 200000}
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, SessionInfo: &s})
	tt.Frame()
	route, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": Anthropic · claude-sonnet-4.5 · high")
	if !ok {
		t.Fatalf("the route did not follow the live session: %v", tt.Texts())
	}
	if !strings.Contains(route.Description, "84K") || !strings.Contains(route.Description, "200K") {
		t.Errorf("the context reading did not follow: %q", route.Description)
	}

	// The context moves by itself while the turn runs.
	s.ContextUsage = &core.ContextUsage{Used: 120000, Size: 200000}
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, SessionInfo: &s})
	tt.Frame()
	route, ok = tt.AccessByRole(ui.RoleButton, S("composer.route")+": Anthropic · claude-sonnet-4.5 · high")
	if !ok || !strings.Contains(route.Description, "120K") {
		t.Errorf("a newer context reading did not reach the route: %+v", route)
	}

	// A turn starting shows the stop control without remaking the page.
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("a stopped session offered a stop control")
	}
	s.Status = core.StatusWorking
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, SessionInfo: &s, Status: s.Status})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); !ok {
		t.Errorf("a running turn did not show its stop control: %v", tt.Texts())
	}
}
