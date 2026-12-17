package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// Send and Stop are one button in one place: the turn's state changes what the
// button does and how it is tinted, not where it sits.
func TestSendAndStopShareOneActionButton(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	var key core.SessionKey
	for _, s := range a.client.Sessions() {
		if s.Status != core.StatusWorking && s.Pending == 0 {
			key = s.Key()
			break
		}
	}
	if key.ID == "" {
		t.Fatal("no quiet session in the fixture")
	}
	a.open(key)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("an idle session has no send action: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("an idle session also drew a stop action")
	}

	s, _ := a.client.Session(key)
	s.Status = core.StatusWorking
	a.client.Apply(core.Notice{Source: key.Source, Session: key.ID, SessionInfo: &s, Status: s.Status})
	tt.Frame()
	stop, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop"))
	if !ok {
		t.Fatalf("a running turn has no stop action: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); ok {
		t.Fatal("a running turn drew send and stop at once")
	}
	if stop.Bounds != send.Bounds {
		t.Errorf("send and stop are in two places: send=%+v stop=%+v", send.Bounds, stop.Bounds)
	}
	// The stop state wears the destructive glass, not the send accent.
	img := tt.Image()
	px := img.RGBAAt(int(stop.Bounds.X+stop.Bounds.W/2), int(stop.Bounds.Y+3))
	if px.R <= px.B {
		t.Errorf("the stop action is not red-tinted: %v", px)
	}

	s.Status = core.StatusIdle
	a.client.Apply(core.Notice{Source: key.Source, Session: key.ID, SessionInfo: &s, Status: s.Status})
	tt.Frame()
	back, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("the action did not return to send: %v", tt.Texts())
	}
	if back.Bounds != send.Bounds {
		t.Errorf("send moved after a turn: before=%+v after=%+v", send.Bounds, back.Bounds)
	}
}
