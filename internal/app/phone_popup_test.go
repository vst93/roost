package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func phoneDialogCount(tt *ui.Tester) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleDialog && info.Bounds.W > 0 && info.Bounds.H > 0 {
			n++
		}
	}
	return n
}

func phoneDialogBounds(tt *ui.Tester) ui.Rect {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleDialog && info.Bounds.W > 0 && info.Bounds.H > 0 {
			return info.Bounds
		}
	}
	return ui.Rect{}
}

// A click popup on a phone opens as a centered modal card with an enter and an
// exit transition, instead of a small panel anchored beside its trigger.
func TestPhonePopoversAreCenteredAndAnimated(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	a.hasSel.Set(false)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if phoneDialogCount(tt) != 1 {
		t.Fatalf("filter popup is not a modal dialog: %v", tt.Texts())
	}
	if !tt.Animating() {
		t.Fatal("phone popup skipped its opening transition")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("phone popup opening never settled")
	}
	b := phoneDialogBounds(tt)
	if b.W > 390-2*Space16+1 || b.W < 260 {
		t.Fatalf("phone popup width = %g, want a centered card inside the window", b.W)
	}
	if cx := b.X + b.W/2; cx < 194 || cx > 196 {
		t.Errorf("phone popup center x = %g, want the window center 195", cx)
	}
	if cy := b.Y + b.H/2; cy < 420 || cy > 424 {
		t.Errorf("phone popup center y = %g, want the window center 422", cy)
	}
	tt.ClickAt(ui.Point{X: 4, Y: 400})
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("closing a phone popup skipped its exit transition")
	}
	tt.Advance(MotionOverlay / 2)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("phone popup exit ended before its animation")
	}
	tt.Advance(time.Second)
	tt.Frame()
	if tt.Animating() || phoneDialogCount(tt) != 0 {
		t.Fatal("closed phone popup did not settle away")
	}
}

// Phone menus share the centered card presentation and close before acting.
func TestPhoneMenusOpenCenteredAndAct(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	a.hasSel.Set(false)
	a.setInventory(inventoryHermes)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatal("phone overflow menu missing")
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
	if phoneDialogCount(tt) != 1 {
		t.Fatalf("overflow menu is not a centered dialog: %v", tt.Texts())
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if b := phoneDialogBounds(tt); b.X+b.W/2 < 194 || b.X+b.W/2 > 196 {
		t.Errorf("phone menu center x = %g, want 195", b.X+b.W/2)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.new")); !ok {
		t.Fatalf("menu item missing: %v", tt.Texts())
	}
	before := len(a.client.Sessions())
	if err := tt.Click(S("header.new")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if phoneDialogCount(tt) != 0 {
		t.Fatalf("the menu stayed open after choosing an item: %v", tt.Texts())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(a.client.Sessions()) <= before {
		waitTickOf(a)
	}
	if got := len(a.client.Sessions()); got <= before {
		t.Fatalf("choosing New did not create a session: %d -> %d", before, got)
	}
}

// The phone drawer opens and closes with a short slide, without the full-screen
// blur material that used to stutter on every frame.
func TestPhoneDrawerOpensSmoothlyWithoutFullScreenMaterial(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("header.sidebar")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("drawer open did not animate")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("drawer open never settled")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("drawer close did not animate")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("drawer close never settled")
	}
}
