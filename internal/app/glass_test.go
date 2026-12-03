package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The window's material is the one place where a rendering decision is made by
// the platform rather than by the palette, and getting it wrong is not subtle:
// the sidebar either floats on the frosted desktop or paints the panel grey,
// and the content half must never go translucent.
//
// These tests count opaque pixels over whole regions rather than sampling one
// point. A point lands in the middle of a glyph as often as in a background —
// an early version of this test read a letter's antialiasing and reported the
// sidebar as opaque when the glass was working perfectly.

// sidebarRegion and contentRegion are the areas each half of the desktop layout
// owns, clear of the 1px divider and of the header.
var (
	sidebarRegion = image.Rect(0, 0, int(SidebarWidth-2), 820)
	contentRegion = image.Rect(int(SidebarWidth), 0, 1200, 820)
)

// alphaShare is the fraction of pixels in r whose alpha is exactly a. It is the
// check the sidebar needs: a panel painted with pal.Glass has most of its area
// at pal.Glass.A, while a hole has 0 there and an opaque panel has none either.
// Counting "not fully opaque" was true of all three, which is why removing the
// background line from the sidebar left every test green.
func alphaShare(img *image.RGBA, r image.Rectangle, a uint8) float64 {
	total, got := 0, 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			total++
			if img.RGBAAt(x, y).A == a {
				got++
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(got) / float64(total)
}

// opaqueShare is the fraction of pixels in r that are fully opaque.
func opaqueShare(img *image.RGBA, r image.Rectangle) float64 {
	total, opaque := 0, 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			total++
			if img.RGBAAt(x, y).A == 255 {
				opaque++
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(opaque) / float64(total)
}

// frameWith renders the window with the material on or off and returns its
// pixels.
func frameWith(t *testing.T, a *App, shows bool, w, h int) *image.RGBA {
	t.Helper()
	tt := ui.NewTester(a.View, w, h)
	tt.SetVibrancy(shows)
	tt.Frame()
	return tt.Image()
}

// With no material — Linux, Windows before 11 22H2, and every tester default —
// both halves are painted, so the window is fully opaque.
func TestNoVibrancyPaintsBothHalves(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	img := frameWith(t, a, false, 1240, 820)
	if got := opaqueShare(img, sidebarRegion); got != 1 {
		t.Errorf("sidebar opaque share %.3f, want 1 without a material (every pixel painted)", got)
	}
	if got := opaqueShare(img, contentRegion); got != 1 {
		t.Errorf("content opaque share %.3f, want 1 without a material", got)
	}
}

// With a material the sidebar paints a tinted lens, so the
// frosted desktop reads through it, and rows and controls paint over that.
//
// The check is the glass's own alpha, not "not fully opaque". A sidebar that
// paints nothing at all is also not fully opaque, so the weaker assertion passed
// for the one state the criterion forbids — an unpainted hole — and deleting the
// background line from `sidebar` left every test in the tree green.
func TestVibrancyLetsTheSidebarFloatAndKeepsContentOpaque(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	img := frameWith(t, a, true, 1240, 820)
	glass := alphaShare(img, sidebarRegion, a.pal.Glass.A)
	if glass < 0.3 {
		t.Errorf("sidebar: %.3f of its pixels are lens tint (alpha %d), want >= 0.3 — the pane is not painted",
			glass, a.pal.Glass.A)
	}
	// The rest of the sidebar is rows, text and controls, painted on top.
	if glass <= 0 || glass >= 1 {
		t.Errorf("sidebar: %.3f of its pixels are the glass alone; want the rows and controls painted over it", glass)
	}
	// Whatever it paints, nothing in the sidebar is the content's grey by
	// accident: the two halves must not collapse into one surface.
	if got := opaqueShare(img, contentRegion); got != 1 {
		t.Errorf("content opaque share %.3f, want 1 over the material: the transcript must stay opaque", got)
	}

	// Without a material there is no glass anywhere: every pixel is painted.
	off := frameWith(t, a, false, 1240, 820)
	if got := alphaShare(off, sidebarRegion, a.pal.Glass.A); got != 0 {
		t.Errorf("sidebar without a material: %.3f of its pixels are the glass alpha %d; the fallback must be opaque",
			got, a.pal.Glass.A)
	}
}

// The material must not change what the content half looks like. The sidebar
// floats; the transcript does not.
func TestMaterialDoesNotChangeTheContentHalf(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	off := frameWith(t, a, false, 1240, 820)
	on := frameWith(t, a, true, 1240, 820)
	for _, p := range []image.Point{{500, 300}, {900, 400}, {1100, 600}} {
		if off.RGBAAt(p.X, p.Y) != on.RGBAAt(p.X, p.Y) {
			t.Errorf("content pixel %v: without material %v, with material %v; the transcript belongs to the opaque half",
				p, off.RGBAAt(p.X, p.Y), on.RGBAAt(p.X, p.Y))
		}
	}
}

// The narrow layout shows one pane at a time, and a full-screen list on the
// material would put the desktop behind rows of session titles: it stays opaque
// either way.
func TestNarrowLayoutIsOpaqueWithAMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.hasSel = false

	for _, shows := range []bool{false, true} {
		img := frameWith(t, a, shows, 640, 820)
		if got := opaqueShare(img, image.Rect(0, 0, 640, 820)); got != 1 {
			t.Errorf("vibrancy=%v: narrow layout opaque share %.3f, want 1", shows, got)
		}
	}
}

// A selected row paints its own surface over the material: the material is the
// backdrop, not a reason to lose the one row the person is reading.
func TestSelectedRowPaintsOverTheMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetVibrancy(true)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	s, ok := a.session()
	if !ok {
		t.Fatal("no session open")
	}
	// The accessible label carries the session's identity precisely so the row
	// can be located without guessing at coordinates.
	label := a.sessionTitle(s) + " · " + a.sourceName(s.Source) + " · " + string(s.Source) + " / " + s.ID
	row, found := tt.AccessByRole(ui.RoleButton, label)
	if !found {
		t.Fatalf("selected row %q not found", label)
	}
	if row.Bounds.W <= 0 || row.Bounds.H <= 0 {
		t.Fatalf("selected row rect %+v, want a positive size", row.Bounds)
	}
	// Inside the row, the selection tint is a surface and must be opaque.
	r := image.Rect(int(row.Bounds.X+4), int(row.Bounds.Y+4),
		int(row.Bounds.X+row.Bounds.W-4), int(row.Bounds.Y+row.Bounds.H-4))
	if r.Empty() {
		t.Fatalf("selected row %+v too small to sample", row.Bounds)
	}
	if got := opaqueShare(tt.Image(), r); got < 0.95 {
		t.Errorf("selected row opaque share %.3f, want >= 0.95: the selection is a surface, not a hint", got)
	}
}

// Every screen that is not the sidebar paints its own surface, including when
// the window has a material.
//
// The settings page did not. With a material on, the root draws nothing so the
// sidebar can float on the desktop — and settings was the one screen that never
// painted a column of its own, so its form sat directly on the desktop showing
// through the window and every label came out washed to the point of being
// unreadable. No picture had ever been taken with the material on, so nobody
// had seen it; the `settings-dark-glass` scene is that picture now, and this is
// the gate that keeps it honest.
func TestSettingsIsOpaqueOverTheMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()

	for _, shows := range []bool{false, true} {
		tt := ui.NewTester(a.View, 1240, 820)
		tt.SetVibrancy(shows)
		tt.Frame()
		// The form's own half, clear of the sidebar and of the header.
		region := image.Rect(300, 80, 1200, 780)
		if got := opaqueShare(tt.Image(), region); got != 1 {
			t.Errorf("vibrancy=%v: settings form opaque share %.3f, want 1 — the form must sit on a surface, not on the desktop",
				shows, got)
		}
	}
}

// The header is a bar of glass laid over the transcript, and the transcript
// scrolls under it.
//
// Two things have to hold at once, and only the pair makes the bar a bar: it
// paints its own material (so the prose under it is frosted, not sliced), and
// the pane behind it really does reach the top of the window (so there is
// something under it to frost). A header back in the flow would pass the first
// and fail the second, and would look exactly like the banded layout this
// replaces.
func TestHeaderFloatsOverTheTranscript(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The bar's own box: found by its action, then grown to the bar.
	more, ok := tt.Find(S("header.more"))
	if !ok {
		t.Fatal("the header has no more button")
	}
	// The bar starts at Space8 and pads its own content; the action's top edge
	// is a few points below that and well above where a bar in the flow would
	// put it.
	if more.Y > Space8+Space12 {
		t.Errorf("the header's action starts at y=%g, want it inside the floating bar that starts at y=%g", more.Y, Space8)
	}

	// Inside the bar's own box, the surface is not the flat panel grey: the
	// material painted there. The sample is inside the bar and clear of its
	// text — Space8 from the top and Space8 from the sidebar, which is the bar's
	// own left edge plus its padding — because above the bar is the scroll
	// edge, whose whole job is to fade to the background at the window's top
	// and would fail this by design.
	img := tt.Image()
	x, y := int(a.sidebarWidth+Space8)+4, int(Space8+ToolbarHeight/2)
	if p := img.RGBAAt(x, y); p.R == a.pal.Panel.R && p.G == a.pal.Panel.G && p.B == a.pal.Panel.B {
		t.Errorf("inside the header bar at (%d,%d) is the flat panel grey %v: the header is not floating over the pane", x, y, p)
	}
}

// The transcript is one pane that starts at the top of the window, so its rows
// can be scrolled under the floating header. The old layout gave it a 52-point
// band above it that nothing could ever scroll into.
func TestTranscriptStartsUnderTheHeader(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The topmost content of the pane, whatever the scroll position: what is
	// being measured is where the pane itself begins, not where its rows do.
	var top float32 = -1
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if b.X < a.sidebarWidth || b.W <= 0 || b.H <= 0 {
			continue
		}
		if top < 0 || b.Y < top {
			top = b.Y
		}
	}
	if top < 0 {
		t.Fatal("no transcript rows in the accessibility tree")
	}
	if top >= ToolbarHeight {
		t.Errorf("the topmost content starts at y=%g, below the %g toolbar band: the pane still begins under the header instead of at the window's top",
			top, ToolbarHeight)
	}
}
