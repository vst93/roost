package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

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

// The window is one surface. The sidebar and the transcript share a background,
// and the lens over the sidebar is what separates the two halves.
func TestSidebarAndTranscriptShareOneBackground(t *testing.T) {
	for _, palette := range []Palette{Dark(), Light()} {
		a := newTest(t)
		waitSessions(t, a)
		a.pal = palette
		a.theme = palette.Theme(!palette.isLight())
		for _, shows := range []bool{false, true} {
			img := frameWith(t, a, shows, 1240, 820)
			left := img.RGBAAt(int(SidebarWidth)-1, 620)
			right := img.RGBAAt(900, 620)
			canvas := palette.conversationCanvas()
			if left != right || left.R != canvas.R || left.G != canvas.G || left.B != canvas.B || left.A != 255 {
				t.Fatalf("the two halves are not one background: %+v and %+v, want %+v", left, right, canvas)
			}
			if palette.isLight() && (canvas.R >= palette.Bg.R || int(canvas.B)-int(canvas.R) <= int(palette.Bg.B)-int(palette.Bg.R)) {
				t.Fatalf("light canvas lost its cool tint against the window: %+v", canvas)
			}
			if img.RGBAAt(160, 120) == left && img.RGBAAt(160, 710) == left {
				t.Fatal("sidebar lens did not tint its backdrop")
			}
			if got := opaqueShare(img, img.Bounds()); got != 1 {
				t.Fatalf("window canvas is not opaque: %.3f", got)
			}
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

// The settings workspace also covers the window material.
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
	canvas := a.pal.conversationCanvas()
	if p := img.RGBAAt(x, y); p.R == canvas.R && p.G == canvas.G && p.B == canvas.B {
		t.Errorf("inside the header bar at (%d,%d) is the flat panel grey %v: the header is not floating over the pane", x, y, p)
	}
}

// The transcript is one pane that starts at the top of the window, so its rows
// can be scrolled under the floating header. The old layout gave it a 52-point
// band above it that nothing could ever scroll into.
func TestGlassControlsRemainVisibleInBothThemes(t *testing.T) {
	for _, tc := range []struct {
		name string
		pal  Palette
		dark bool
	}{
		{"dark", Dark(), true},
		{"light", Light(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.open(a.groups()[0].Rows[0].Session.Key())
			waitLoad(t, a)
			a.pal, a.theme = tc.pal, tc.pal.Theme(tc.dark)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			button, ok := tt.Find(S("header.search"))
			if !ok {
				t.Fatal("header search button missing")
			}
			img := tt.Image()
			x := int(button.X + button.W/2)
			y := int(button.Y + 3)
			inside := img.RGBAAt(x, y)
			outside := img.RGBAAt(max(0, int(button.X)-3), int(button.Y+button.H/2))
			delta := absInt(int(inside.R)-int(outside.R)) + absInt(int(inside.G)-int(outside.G)) + absInt(int(inside.B)-int(outside.B))
			if delta < 6 {
				t.Errorf("%s glass control is indistinguishable from its toolbar: inside=%v outside=%v delta=%d", tc.name, inside, outside, delta)
			}
		})
	}
}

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

// A control inside the window carries no outline of its own. The header's
// toolbar, its action cluster and the segmented controls used to paint the
// glass shader's rim, which read as a stray box around each of them.
func TestHeaderSurfacesHaveNoStrayOutline(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	for _, palette := range []Palette{Dark(), Light()} {
		a.pal = palette
		a.theme = palette.Theme(!palette.isLight())
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		img := tt.Image()
		canvas := palette.conversationCanvas()
		// A pixel just inside the top edge of the header bar: the bar's fill,
		// not a lit line between it and the transcript.
		for _, name := range []string{S("header.search"), S("header.more")} {
			r, ok := tt.Find(name)
			if !ok {
				t.Fatalf("%v: %q missing", palette.isLight(), name)
			}
			// The bar's surface at the action's own height, left of the glyph.
			x := int(r.X - Space12)
			y := int(r.Y + r.H/2)
			got := img.RGBAAt(x, y)
			delta := absInt(int(got.R)-int(canvas.R)) + absInt(int(got.G)-int(canvas.G)) + absInt(int(got.B)-int(canvas.B))
			if delta < 4 {
				t.Errorf("%v: the bar behind %q is the canvas itself (%v vs %v)", palette.isLight(), name, got, canvas)
			}
			// And the topmost row of that bar is the bar's own fill, not a
			// brighter rim line.
			top := img.RGBAAt(x, int(r.Y-Space4))
			if luma(top) > luma(got)+10 {
				t.Errorf("%v: a rim line sits above %q: %v over %v", palette.isLight(), name, top, got)
			}
		}
	}
}

func luma(c interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) int {
	r, g, b, _ := c.RGBA()
	return int(r>>8)*299/1000 + int(g>>8)*587/1000 + int(b>>8)*114/1000
}
