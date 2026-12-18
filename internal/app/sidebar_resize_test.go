package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

func dragSidebarHandle(t *testing.T, tt *ui.Tester, dx float32) {
	t.Helper()
	handle, ok := tt.AccessNamed(S("sidebar.resizeHandle"))
	if !ok || handle.Bounds.W <= 0 || handle.Bounds.H <= 0 {
		t.Fatalf("sidebar resize handle missing: %+v", handle)
	}
	start := ui.Point{X: handle.Bounds.X + handle.Bounds.W/2, Y: handle.Bounds.Y + handle.Bounds.H/2}
	end := ui.Point{X: start.X + dx, Y: start.Y}
	tt.PressButton(start, 0, 1)
	tt.Frame()
	tt.MoveTo(end)
	tt.Frame()
	tt.ReleaseButton(end, 0)
	tt.Frame()
}

func TestSidebarResizeDragsWithinBoundsAndPersists(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	handle, ok := tt.AccessNamed(S("sidebar.resizeHandle"))
	if !ok || handle.Bounds.W <= 0 || handle.Bounds.H <= 0 {
		t.Fatalf("sidebar resize handle missing: %+v", handle)
	}
	if handle.Bounds.X < SidebarWidth-Space4-0.5 || handle.Bounds.X+handle.Bounds.W > SidebarWidth+0.5 {
		t.Fatalf("resize handle is not at the sidebar seam: %+v", handle.Bounds)
	}
	if !a.wideLayout {
		t.Fatal("fixture is not in the wide layout")
	}
	dragSidebarHandle(t, tt, 100)
	if a.sidebarWidth != 420 {
		t.Fatalf("drag widened sidebar to %g, want 420", a.sidebarWidth)
	}
	if got := a.settings.Get().SidebarWidth; got != 420 {
		t.Fatalf("saved sidebar width = %g, want 420", got)
	}
	// The session rows follow the new width.
	if rows := sidebarSessionRows(a.sidebarFeed.Peek()); len(rows) > 0 {
		if b := a.sidebarRows[rows[0].Session.Key()].Bounds(); abs32(b.W-(420-2*Space12)) > 1 {
			t.Fatalf("row width = %g, want %g after resize", b.W, 420-2*Space12)
		}
	}
	// The reading column still fits and stays centred after resizing.
	tt.Frame()
	if bad := layoutOverflow(tt, 1240); len(bad) > 0 {
		t.Fatalf("layout overflowed after resize: %v", bad)
	}
	dragSidebarHandle(t, tt, 1000)
	if a.sidebarWidth != SidebarMaxWidth {
		t.Fatalf("drag past the maximum = %g, want %g", a.sidebarWidth, SidebarMaxWidth)
	}
	dragSidebarHandle(t, tt, -1000)
	if a.sidebarWidth != SidebarMinWidth {
		t.Fatalf("drag past the minimum = %g, want %g", a.sidebarWidth, SidebarMinWidth)
	}
	// A narrow window has no resizable split; the list fills it.
	a.hasSel.Set(false)
	narrow := ui.NewTester(a.View, 640, 820)
	narrow.Frame()
	if _, ok := narrow.AccessNamed(S("sidebar.resizeHandle")); ok {
		t.Fatal("narrow layout drew a resize handle")
	}
}

func TestSidebarResizeKeepsRoomForTheConversation(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The maximum leaves the conversation at least MainPaneMinWidth.
	if maxW := clampSidebarWidth(SidebarMaxWidth, 1000); maxW > 1000-MainPaneMinWidth {
		t.Fatalf("clamped max %g leaves less than %g for the conversation", maxW, MainPaneMinWidth)
	}
	if got := clampSidebarWidth(100, 1240); got != SidebarMinWidth {
		t.Fatalf("clamped min = %g, want %g", got, SidebarMinWidth)
	}
	if got := clampSidebarWidth(SidebarWidth, 880); got > 880-MainPaneMinWidth {
		t.Fatalf("at 880px sidebar %g leaves no room for the conversation", got)
	}
	dragSidebarHandle(t, tt, -100)
	if a.sidebarWidth < SidebarMinWidth || a.sidebarWidth > SidebarMaxWidth {
		t.Fatalf("resized width %g is outside [%g, %g]", a.sidebarWidth, SidebarMinWidth, SidebarMaxWidth)
	}
}

func TestSidebarResizeShowsDefaultGuideWhileDragging(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	handle, ok := tt.AccessNamed(S("sidebar.resizeHandle"))
	if !ok || handle.Bounds.W <= 0 {
		t.Fatal("sidebar resize handle missing")
	}
	start := ui.Point{X: handle.Bounds.X + handle.Bounds.W/2, Y: handle.Bounds.Y + handle.Bounds.H/2}
	tt.PressButton(start, 0, 1)
	tt.Frame()
	tt.MoveTo(ui.Point{X: start.X + 60, Y: start.Y})
	tt.Frame()
	want := fmt.Sprintf(S("sidebar.resizeDefault"), int(SidebarWidth))
	if !tt.HasText(want) {
		t.Fatalf("default-width guide missing while dragging: %v", tt.Texts())
	}
	tt.ReleaseButton(ui.Point{X: start.X + 60, Y: start.Y}, 0)
	tt.Frame()
	if tt.HasText(want) {
		t.Fatal("default-width guide stayed after release")
	}
}

// Dragging near the default guide snaps onto the default width, so returning to
// the default is a gesture rather than pixel-hunting. The snap target is the
// guide's own clamped position, so the two agree at every window size.
func TestSidebarResizeSnapsToTheDefaultGuide(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	handle, ok := tt.AccessNamed(S("sidebar.resizeHandle"))
	if !ok || handle.Bounds.W <= 0 {
		t.Fatal("sidebar resize handle missing")
	}
	start := ui.Point{X: handle.Bounds.X + handle.Bounds.W/2, Y: handle.Bounds.Y + handle.Bounds.H/2}
	press := func() {
		tt.PressButton(start, 0, 1)
		tt.Frame()
	}
	release := func(at ui.Point) {
		tt.ReleaseButton(at, 0)
		tt.Frame()
	}
	// Drag to 6 points right of the default: inside the magnet band, so the
	// width lands exactly on the default rather than 326.
	press()
	near := ui.Point{X: start.X + 6, Y: start.Y}
	tt.MoveTo(near)
	tt.Frame()
	if a.sidebarWidth != SidebarWidth {
		t.Fatalf("width near the guide = %g, want the default %g", a.sidebarWidth, SidebarWidth)
	}
	// While caught on the guide the label names it in the accent fill, and
	// the guide line stays dashed but thickens and brightens.
	want := fmt.Sprintf(S("sidebar.resizeDefault"), int(SidebarWidth))
	if !tt.HasText(want) {
		t.Fatalf("snapped guide label missing: %v", tt.Texts())
	}
	if !a.sidebarResizeSnapped() {
		t.Fatal("the snapped state is not reported while the seam sits on the guide")
	}
	// Leaving the band by one more point releases the snap and moves freely.
	far := ui.Point{X: start.X + 14, Y: start.Y}
	tt.MoveTo(far)
	tt.Frame()
	if a.sidebarWidth != SidebarWidth+14 {
		t.Fatalf("width outside the band = %g, want %g", a.sidebarWidth, SidebarWidth+14)
	}
	if a.sidebarResizeSnapped() {
		t.Fatal("the snapped state stayed on after leaving the band")
	}
	// Dragging back to the other side of the guide also catches.
	back := ui.Point{X: start.X - 5, Y: start.Y}
	tt.MoveTo(back)
	tt.Frame()
	if a.sidebarWidth != SidebarWidth {
		t.Fatalf("width 5 points left of the guide = %g, want the default %g", a.sidebarWidth, SidebarWidth)
	}
	release(back)
	if a.sidebarResizeSnapped() {
		t.Fatal("the snapped state outlived the drag")
	}
	if got := a.settings.Get().SidebarWidth; got != SidebarWidth {
		t.Fatalf("saved width after snapping = %g, want %g", got, SidebarWidth)
	}
	// A clamped default (a window where SidebarWidth would leave too little
	// room) is the guide's position, so the snap follows the clamp too.
	if got := snapSidebarWidth(SidebarWidth+4, 880); got != clampSidebarWidth(SidebarWidth, 880) {
		t.Fatalf("snap at 880 = %g, want the clamped default %g", got, clampSidebarWidth(SidebarWidth, 880))
	}
}
