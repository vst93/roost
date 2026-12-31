package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func desktopTasksZoomApp(t *testing.T) *App {
	t.Helper()
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list:   []tasks.Task{{ID: "t1", Title: "Alpha", State: tasks.StateReview}},
	}
	return a
}

// The desktop Tasks entry grows into the floating window from the button's
// own box, hides while the window is open, and comes back as the window
// shrinks into the bottom-left corner again.
func TestDesktopTasksWindowZoomsFromEntryAndBack(t *testing.T) {
	a := desktopTasksZoomApp(t)
	const w, h = 1240, 820
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	entry, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
	if !ok {
		t.Fatal("desktop tasks entry missing")
	}
	tt.ClickAt(ui.Point{X: entry.Bounds.X + entry.Bounds.W/2, Y: entry.Bounds.Y + entry.Bounds.H/2})
	if !a.tasks.open {
		t.Fatal("clicking the entry did not open the tasks window")
	}
	if !tt.Animating() {
		t.Fatal("opening the desktop tasks window did not start its zoom")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title")); ok {
		t.Fatal("tasks entry stayed visible while the window was open")
	}
	start, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("tasks window missing after opening")
	}
	if start.Bounds.W >= float32(w)*0.9-10 {
		t.Fatalf("window opened at full size %v instead of zooming from the entry", start.Bounds)
	}
	if start.Bounds.X > entry.Bounds.X+40 {
		t.Fatalf("window started at x=%.1f, not growing from the entry at x=%.1f", start.Bounds.X, entry.Bounds.X)
	}
	if d := absF32(start.Bounds.Y + start.Bounds.H - (entry.Bounds.Y + entry.Bounds.H)); d > 12 {
		t.Fatalf("window started at bottom %.1f, away from the entry bottom %.1f", start.Bounds.Y+start.Bounds.H, entry.Bounds.Y+entry.Bounds.H)
	}
	if start.Bounds.Y < float32(h)*0.3 {
		t.Fatalf("window started at y=%.1f, already near its resting top", start.Bounds.Y)
	}
	// The zoom scales a light schematic, not the real page: the board's cards
	// and controls are built only once the motion settles.
	if tt.HasText("Alpha") {
		t.Fatal("the real Tasks page was built while the window was still zooming")
	}
	if _, ok := tt.AccessNamed(S("tasks.close")); ok {
		t.Fatal("the real Tasks controls were built while the window was still zooming")
	}
	if !tt.HasText(S("tasks.title")) {
		t.Fatal("the zoom schematic lost the Tasks title")
	}
	tt.Advance(tasksZoomDuration / 3)
	mid, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("tasks window missing halfway open")
	}
	if mid.Bounds.W <= start.Bounds.W || mid.Bounds.W >= float32(w)*0.9 {
		t.Fatalf("window width halfway = %.1f, between %.1f and %.1f expected", mid.Bounds.W, start.Bounds.W, float32(w)*0.9)
	}
	tt.Advance(tasksZoomDuration)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the opening zoom never settled")
	}
	final, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("tasks window missing after settling")
	}
	if want := float32(w) * 0.9; absF32(final.Bounds.W-want) > 4 {
		t.Fatalf("window width = %.1f, want %.1f", final.Bounds.W, want)
	}
	if !tt.HasText("Alpha") {
		t.Fatal("the real Tasks page did not arrive once the zoom settled")
	}

	openImg := cloneImage(tt.Image())
	a.closeTasks()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("closing the desktop tasks window did not start its zoom-back")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title")); !ok {
		t.Fatal("tasks entry did not come back when the window closed")
	}
	tt.Advance(100 * time.Millisecond)
	midImg := cloneImage(tt.Image())
	if midImg.RGBAAt(w/2, h/2) == openImg.RGBAAt(w/2, h/2) {
		t.Error("the closing window still covered the centre of the screen halfway back")
	}
	tt.Advance(tasksZoomDuration)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the closing zoom never settled")
	}
	closedImg := cloneImage(tt.Image())
	if p := (image.Pt(150, 700)); midImg.RGBAAt(p.X, p.Y) == closedImg.RGBAAt(p.X, p.Y) {
		t.Error("the closing window no longer covered the bottom-left corner on its way back")
	}
}

// The zoom pose scales the window down to the entry's box, so a fixed
// RadiusPanel would shrink to a hairline and leave the first and last frames
// looking square. The radius is divided by the pose's scale to keep a visible
// rounded corner on screen throughout, easing from the entry's pill radius to
// RadiusPanel, and never exceeding the window's own half short side.
func TestTasksZoomRadiusCompensatesForPoseScale(t *testing.T) {
	from := ui.Rect{X: Space12, Y: 744, W: 110, H: 32}
	x0, y0, pw, ph := float32(60), float32(40), float32(1116), float32(738)
	for _, progress := range []float32{0, .05, .25, .5, .75, .95, 1} {
		pose := tasksZoomTransform(progress, from, x0, y0, pw, ph)
		r := tasksZoomRadius(progress, from, x0, y0, pw, ph)
		onScreen := r * min(pose.ScaleX, pose.ScaleY)
		if onScreen < from.H/2-.01 {
			t.Errorf("progress %.2f: on-screen corner radius %.2f, want at least the entry pill %.2f", progress, onScreen, from.H/2)
		}
		if half := min(pw, ph) / 2; r > half+.01 {
			t.Errorf("progress %.2f: local radius %.2f exceeds half the short side %.2f", progress, r, half)
		}
	}
	if r := tasksZoomRadius(1, from, x0, y0, pw, ph); abs32(r-RadiusPanel) > .01 {
		t.Fatalf("resting radius = %.2f, want RadiusPanel %.2f", r, RadiusPanel)
	}
	if r := tasksZoomRadius(0, from, x0, y0, pw, ph); r < min(pw, ph)/2-.01 {
		t.Fatalf("entry radius = %.2f, want the window's pill radius %.2f", r, min(pw, ph)/2)
	}
}

// With Reduce Motion the window is present at once instead of zooming.
func TestDesktopTasksWindowSkipsZoomUnderReduceMotion(t *testing.T) {
	a := desktopTasksZoomApp(t)
	const w, h = 1240, 820
	tt := ui.NewTester(a.View, w, h)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	entry, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
	if !ok {
		t.Fatal("desktop tasks entry missing")
	}
	tt.ClickAt(ui.Point{X: entry.Bounds.X + entry.Bounds.W/2, Y: entry.Bounds.Y + entry.Bounds.H/2})
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the desktop tasks window zoomed under Reduce Motion")
	}
	dialog, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("tasks window missing under Reduce Motion")
	}
	if want := float32(w) * 0.9; absF32(dialog.Bounds.W-want) > 4 {
		t.Fatalf("window width = %.1f, want %.1f", dialog.Bounds.W, want)
	}
	a.closeTasks()
	tt.Frame()
	if tt.Animating() {
		t.Fatal("closing the desktop tasks window animated under Reduce Motion")
	}
}
