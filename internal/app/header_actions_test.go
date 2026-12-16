package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// closableWorkspaceFixture is the herdr fixture plus the close capability, so
// the header's close control is part of the cluster.
type closableWorkspaceFixture struct{ workspaceFixture }

func (f closableWorkspaceFixture) CloseSession(context.Context, core.Session) error { return nil }

// A closable pane's header shows its close button at the same size as every
// other action instead of hiding it while still holding a slot open.
func TestHeaderCloseButtonIsVisibleAndActionSized(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	fixture := closableWorkspaceFixture{workspaceFixture{sent: make(chan string, 2)}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return fixture, nil
	})
	waitConnState(t, a, "herdr", client.StateConnected)
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	closeInfo, ok := tt.AccessByRole(ui.RoleButton, S("pane.close"))
	if !ok {
		t.Fatalf("a closable pane has no close button in its header: %v", tt.Texts())
	}
	if closeInfo.Bounds.W != headerActionSize || closeInfo.Bounds.H != headerActionSize {
		t.Errorf("close button is %gx%g, want %dx%d like its cluster", closeInfo.Bounds.W, closeInfo.Bounds.H, headerActionSize, headerActionSize)
	}
}

// A pane that cannot be closed has no close button and no empty slot for one.
func TestHeaderWithoutCloseHasNoCloseControl(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	attachWorkspaceFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.close")); ok {
		t.Fatal("a pane that cannot be closed still drew a close control")
	}
}
