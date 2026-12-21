package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// closableWorkspaceFixture is the herdr fixture plus the close capability, so
// the header's close control is part of the cluster.
type closableWorkspaceFixture struct {
	workspaceFixture
	closed chan core.Session
}

func (f closableWorkspaceFixture) CloseSession(_ context.Context, s core.Session) error {
	if f.closed != nil {
		f.closed <- s
	}
	return nil
}

func attachClosableFixture(t *testing.T, a *App, closed chan core.Session) {
	t.Helper()
	fixture := closableWorkspaceFixture{workspaceFixture{sent: make(chan string, 2)}, closed}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return fixture, nil
	})
	waitConnState(t, a, "herdr", client.StateConnected)
	waitSessions(t, a)
}

// A closable pane's header shows its close button at the same size as every
// other action instead of hiding it while still holding a slot open.
func TestHeaderCloseButtonIsVisibleAndActionSized(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	attachClosableFixture(t, a, nil)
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
	// Hovering the destructive control tints it light red, not the neutral wash.
	before := tt.Image().RGBAAt(int(closeInfo.Bounds.X+6), int(closeInfo.Bounds.Y+closeInfo.Bounds.H/2))
	tt.MoveTo(ui.Point{X: closeInfo.Bounds.X + closeInfo.Bounds.W/2, Y: closeInfo.Bounds.Y + closeInfo.Bounds.H/2})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	after := tt.Image().RGBAAt(int(closeInfo.Bounds.X+6), int(closeInfo.Bounds.Y+closeInfo.Bounds.H/2))
	if after.R <= before.R || after.R <= after.G || after.R <= after.B {
		t.Errorf("close hover is not a light red tint: before=%v after=%v", before, after)
	}
}

// Closing a pane asks first by default; cancelling keeps it, confirming closes
// it, and turning the setting off closes at once.
func TestClosingAPaneAsksFirst(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	closed := make(chan core.Session, 2)
	attachClosableFixture(t, a, closed)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !a.settings.Get().ConfirmClose {
		t.Fatal("close confirmation defaults off")
	}
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(S("pane.closeConfirmTitle")) {
		t.Fatalf("closing a pane did not ask first: %v", tt.Texts())
	}
	if err := tt.Click(S("settings.cancel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	select {
	case s := <-closed:
		t.Fatalf("cancelling still closed %s", s.ID)
	default:
	}
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(S("pane.closeConfirmAction")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	select {
	case s := <-closed:
		if s.ID != "w1:p2" {
			t.Fatalf("closed %s, want w1:p2", s.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("confirming did not close the pane")
	}

	// With the preference off the same click closes without a dialog.
	a.setSettings(func(st *store.Settings) { st.ConfirmClose = false })
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt.Frame()
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(S("pane.closeConfirmTitle")) {
		t.Fatal("a disabled confirmation still asked")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("closing with confirmation off did not close the pane")
	}
}

// The close confirmation settles and stays put while the screen underneath
// keeps updating, and Enter confirms it as its default action.
func TestCloseConfirmationHoldsStillAndEnterConfirms(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	closed := make(chan core.Session, 2)
	attachClosableFixture(t, a, closed)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	settled, ok := tt.AccessNamed(S("pane.closeConfirmTitle"))
	if !ok {
		t.Fatalf("closing a pane did not open its confirmation: %v", tt.Texts())
	}
	// Polling and streaming keep moving the revision underneath the dialog;
	// its layer must not replay its arrival pose each time.
	for i := 0; i < 4; i++ {
		a.rev.Set(a.rev.Peek() + 1)
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		got, ok := tt.AccessNamed(S("pane.closeConfirmTitle"))
		if !ok {
			t.Fatalf("rev %d: the confirmation vanished: %v", i, tt.Texts())
		}
		if got.Bounds != settled.Bounds {
			t.Fatalf("rev %d: the confirmation moved from %+v to %+v", i, settled.Bounds, got.Bounds)
		}
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	select {
	case s := <-closed:
		if s.ID != "w1:p2" {
			t.Fatalf("closed %s, want w1:p2", s.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Enter did not confirm the dialog")
	}
}

// The appearance page carries the switch and writes the setting.
func TestAppearanceOffersCloseConfirmation(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsAppearancePage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := S("settings.confirmClose")
	sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("appearance has no %q switch; it has %v", label, tt.Texts())
	}
	if !a.settings.Get().ConfirmClose || !sw.Checked {
		t.Fatal("close confirmation does not default on")
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if a.settings.Get().ConfirmClose {
		t.Fatal("tapping the switch did not turn close confirmation off")
	}
	skipLabel := S("settings.skipCloseConfirm")
	skip, ok := tt.AccessByRole(ui.RoleSwitch, skipLabel)
	if !ok {
		t.Fatalf("appearance has no %q switch; it has %v", skipLabel, tt.Texts())
	}
	if a.settings.Get().SkipCloseConfirm || skip.Checked {
		t.Fatal("skip close confirmation must default off")
	}
	tt.ClickAt(ui.Point{X: skip.Bounds.X + skip.Bounds.W/2, Y: skip.Bounds.Y + skip.Bounds.H/2})
	tt.Frame()
	if !a.settings.Get().SkipCloseConfirm {
		t.Fatal("tapping skip close confirmation did not turn it on")
	}
}

// With "skip confirmation" on, the close button closes the pane at once.
func TestSkipCloseConfirmationClosesAtOnce(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	closed := make(chan core.Session, 2)
	attachClosableFixture(t, a, closed)
	a.setSettings(func(st *store.Settings) { st.SkipCloseConfirm = true })
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.confirm.open || tt.HasText(S("pane.closeConfirmTitle")) {
		t.Fatal("skip confirmation still opened the dialog")
	}
	select {
	case s := <-closed:
		if s.ID != "w1:p2" {
			t.Fatalf("closed %s, want w1:p2", s.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("skipping confirmation did not close the pane")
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

// The close confirmation sits in the middle of the window, lets a press reach
// what is behind it, and closes when the press lands outside it.
func TestCloseConfirmationIsCenteredAndPassesClicksThrough(t *testing.T) {
	for _, tc := range []struct {
		name          string
		platform      string
		width, height float32
	}{
		{"desktop", "linux", 1240, 820},
		{"phone", "ios", 390, 844},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := focusTestApp(t)
			a.platform = tc.platform
			t.Cleanup(a.client.Close)
			attachClosableFixture(t, a, make(chan core.Session, 2))
			a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
			waitLoad(t, a)
			tt := ui.NewTester(a.View, tc.width, tc.height)
			tt.Frame()
			if tc.platform == "ios" {
				// On a phone the header's close control lives in the overflow menu.
				more, ok := tt.AccessNamed(S("header.more"))
				if !ok {
					t.Fatal("no phone overflow control")
				}
				tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
				tt.Frame()
			}
			if err := tt.Click(S("pane.close")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(MotionOverlay * 2)
			tt.Frame()
			dialog, ok := tt.AccessByRole(ui.RoleDialog, S("pane.closeConfirmTitle"))
			if !ok {
				t.Fatalf("confirmation not found: %v", tt.Texts())
			}
			cx := dialog.Bounds.X + dialog.Bounds.W/2
			cy := dialog.Bounds.Y + dialog.Bounds.H/2
			if abs32(cx-tc.width/2) > 2 || abs32(cy-tc.height/2) > 2 {
				t.Errorf("dialog center = (%g, %g), want (%g, %g)", cx, cy, tc.width/2, tc.height/2)
			}
			// A press outside closes the confirmation and still reaches the
			// window beneath it.
			b := a.sidebarRows[core.SessionKey{Source: "herdr", ID: "w1:p1"}].Bounds()
			tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			waitTickOf(a)
			if a.confirm.open {
				t.Fatal("pressing outside did not close the confirmation")
			}
			if a.hasSel.Get() && a.selected.Peek().ID == "w1:p1" {
				return
			}
			// On the phone the sidebar is not on screen behind the dialog; a
			// background press still closes it even when no row was hit.
			if !tt.HasText(S("pane.closeConfirmTitle")) {
				return
			}
			t.Fatal("the confirmation stayed open after a press outside")
		})
	}
}
