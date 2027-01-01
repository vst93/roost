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

// The phone window overflow menu unfolds from its button as an anchored
// panel and closes before acting.
func TestPhoneMenusOpenCenteredAndAct(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatal("phone window overflow menu missing")
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
	if phoneDialogCount(tt) != 0 {
		t.Fatalf("header overflow menu opened as a centered dialog: %v", tt.Texts())
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	menu, ok := tt.AccessByRole(ui.RolePopup, "")
	if !ok {
		menu, ok = tt.AccessByRole(ui.RolePopup, S("header.more"))
	}
	if !ok {
		t.Fatalf("overflow menu is not an anchored popup: %v", tt.Texts())
	}
	if menu.Bounds.Y < more.Bounds.Y+more.Bounds.H-1 {
		t.Errorf("overflow menu %+v did not unfold below its button %+v", menu.Bounds, more.Bounds)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.settings")); !ok {
		t.Fatalf("menu item missing: %v", tt.Texts())
	}
	if err := tt.Click(S("header.settings")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RolePopup, ""); ok {
		t.Fatalf("the menu stayed open after choosing an item: %v", tt.Texts())
	}
	if a.screen.Peek() != ScreenSettings {
		t.Fatal("choosing Settings did not open settings")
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

// List rows open the same menu on both platforms: a drawn glass menu on a
// desktop, matching the header's overflow, and the centered modal card on a
// phone, matching its menu buttons. Neither falls back to a native menu.
func TestListRowMenusShareOneStylePerPlatform(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.hasSel.Set(false)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	if len(rows) == 0 {
		t.Fatal("phone list has no rows")
	}
	b := a.sidebarRows[rows[0].Session.Key()].Bounds()
	p := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	tt.Frame()
	if phoneDialogCount(tt) != 1 {
		t.Fatalf("phone row menu is not the centered modal card: %v", tt.Texts())
	}
	if !tt.HasText(S("menu.open")) || len(tt.Menu()) != 0 {
		t.Fatalf("phone row menu missed its items or used the system menu: %v / %v", tt.Texts(), tt.Menu())
	}

	d := newTest(t)
	t.Cleanup(d.client.Close)
	waitSessions(t, d)
	d.hasSel.Set(false)
	dtt := ui.NewTester(d.View, 1240, 820)
	dtt.SetSystemMenus(true)
	dtt.Frame()
	drows := sidebarSessionRows(d.sidebarFeed.Get())
	if len(drows) == 0 {
		t.Fatal("desktop list has no rows")
	}
	db := d.sidebarRows[drows[0].Session.Key()].Bounds()
	dtt.RightClickAt(ui.Point{X: db.X + db.W/2, Y: db.Y + db.H/2})
	dtt.Frame()
	if len(dtt.Menu()) != 0 {
		t.Fatalf("desktop row menu is still the system menu: %v", dtt.Menu())
	}
	if _, ok := dtt.AccessByRole(ui.RoleMenuItem, S("menu.open")); !ok {
		t.Fatalf("desktop row menu is not drawn in the window: %v", dtt.Texts())
	}
}
