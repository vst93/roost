package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"image"
	"testing"
	"time"
)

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

func frameWith(t *testing.T, a *App, shows bool, w, h int) *image.RGBA {
	t.Helper()
	tt := ui.NewTester(a.View, float32(w), float32(h))
	tt.SetVibrancy(shows)
	tt.Frame()
	return tt.Image()
}

func TestSidebarAndTranscriptShareOneBackground(t *testing.T) {
	for _, palette := range // opaqueShare is the fraction of pixels in r that are fully opaque.
	// frameWith renders the window with the material on or off and returns its
	// pixels.
	// The window is one surface. The sidebar and the transcript share a background,
	// and the lens over the sidebar is what separates the two halves.
	// The narrow layout shows one pane at a time, and a full-screen list on the
	// material would put the desktop behind rows of session titles: it stays opaque
	// either way.
	// A selected row paints its own surface over the material: the material is the
	// backdrop, not a reason to lose the one row the person is reading.
	// The accessible label carries the session's identity precisely so the row
	// can be located without guessing at coordinates.
	// The accessible label is the production one, so a change to it cannot make
	// this gate silently look for a row that no longer exists.
	// Inside the row, the selection tint is a surface and must be opaque.
	// The settings workspace also covers the window material.
	// The form's own half, clear of the sidebar and of the header.
	// The header is a bar of glass laid over the transcript, and the transcript
	// scrolls under it.
	//
	// Two things have to hold at once, and only the pair makes the bar a bar: it
	// paints its own material (so the prose under it is frosted, not sliced), and
	// the pane behind it really does reach the top of the window (so there is
	// something under it to frost). A header back in the flow would pass the first
	// and fail the second, and would look exactly like the banded layout this
	// replaces.
	// The bar's own box: found by its action, then grown to the bar.
	// The bar starts at Space8 and pads its own content; the action's top edge
	// is a few points below that and well above where a bar in the flow would
	// put it.
	// Inside the bar's own box, the surface is not the flat panel grey: the
	// material painted there. The sample is inside the bar and clear of its
	// text — Space8 from the top and Space8 from the sidebar, which is the bar's
	// own left edge plus its padding — because above the bar is the scroll
	// edge, whose whole job is to fade to the background at the window's top
	// and would fail this by design.
	// The transcript is one pane that starts at the top of the window, so its rows
	// can be scrolled under the floating header. The old layout gave it a 52-point
	// band above it that nothing could ever scroll into.
	// The topmost content of the pane, whatever the scroll position: what is
	// being measured is where the pane itself begins, not where its rows do.
	// A control inside the window is still liquid glass: it refracts its backdrop
	// like every other floating surface, and it adds no rim of its own on top of
	// the one the shader lights. Both halves matter — painting a flat fill removed
	// the glass, and a Border drew a second line around the first.
	// The shared chrome keeps its rim: a pane floating over moving content
	// needs the lit edge that a control inside a bar does not.
	[]Palette{Dark(), Light()} {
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

func TestNarrowLayoutIsOpaqueWithAMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.hasSel.Set(false)
	for _, shows := range []bool{false, true} {
		img := frameWith(t, a, shows, 640, 820)
		if got := opaqueShare(img, image.Rect(0, 0, 640, 820)); got != 1 {
			t.Errorf("vibrancy=%v: narrow layout opaque share %.3f, want 1", shows, got)
		}
	}
}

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
	sidebarRow, ok := a.rowFor(s.Key())
	if !ok {
		t.Fatalf("the open session %q is not in the sidebar", s.ID)
	}
	label := sidebarRowLabel(sidebarRow, a.sourceName(s.Source))
	row, found := tt.AccessByRole(ui.RoleButton, label)
	if !found {
		t.Fatalf("selected row %q not found", label)
	}
	if row.Bounds.W <= 0 || row.Bounds.H <= 0 {
		t.Fatalf("selected row rect %+v, want a positive size", row.Bounds)
	}
	r := image.Rect(int(row.Bounds.X+4), int(row.Bounds.Y+4), int(row.Bounds.X+row.Bounds.W-4), int(row.Bounds.Y+row.Bounds.H-4))
	if r.Empty() {
		t.Fatalf("selected row %+v too small to sample", row.Bounds)
	}
	if got := opaqueShare(tt.Image(), r); got < 0.95 {
		t.Errorf("selected row opaque share %.3f, want >= 0.95: the selection is a surface, not a hint", got)
	}
}

func TestSettingsIsOpaqueOverTheMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	for _, shows := range []bool{false, true} {
		tt := ui.NewTester(a.View, 1240, 820)
		tt.SetVibrancy(shows)
		tt.Frame()
		region := image.Rect(300, 80, 1200, 780)
		if got := opaqueShare(tt.Image(), region); got != 1 {
			t.Errorf("vibrancy=%v: settings form opaque share %.3f, want 1 — the form must sit on a surface, not on the desktop", shows, got)
		}
	}
}

func TestHeaderFloatsOverTheTranscript(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	moreInfo, ok := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll"))
	if !ok {
		t.Fatal("the header has no search button")
	}
	if moreInfo.Bounds.Y > Space8+Space12 {
		t.Errorf("the header's action starts at y=%g, want it inside the floating bar that starts at y=%g", moreInfo.Bounds.Y, Space8)
	}
	img := tt.Image()
	x, y := int(a.sidebarWidth+Space8)+4, int(Space8+ToolbarHeight/2)
	canvas := a.pal.conversationCanvas()
	if p := img.RGBAAt(x, y); p.R == canvas.R && p.G == canvas.G && p.B == canvas.B {
		t.Errorf("inside the header bar at (%d,%d) is the flat panel grey %v: the header is not floating over the pane", x, y, p)
	}
}

func TestGlassControlsRemainVisibleInBothThemes(t *testing.T) {
	for _, tc := range []struct {
		name string
		pal  Palette
		dark bool
	}{{"dark", Dark(), true}, {"light", Light(), false}} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.open(a.groups()[0].Rows[0].Session.Key())
			waitLoad(t, a)
			a.pal = tc.pal
			a.theme = tc.pal.Theme(tc.dark)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			button, ok := tt.Find(S("header.settings"))
			if !ok {
				t.Fatal("settings glass button missing")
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
		t.Errorf("the topmost content starts at y=%g, below the %g toolbar band: the pane still begins under the header instead of at the window's top", top, ToolbarHeight)
	}
}

func TestHeaderSurfacesStayGlassWithoutASecondRim(t *testing.T) {
	for _, palette := range []Palette{Dark(), Light()} {
		for name, surface := range map[string]chromeGlass{"bar": palette.barSurface(), "segmented": palette.segmentedTrack()} {
			if !surface.refract {
				t.Errorf("%v: the %s is a flat fill, not glass", palette.isLight(), name)
			}
			if surface.rim.A != 0 {
				t.Errorf("%v: the %s adds its own rim over the shader's", palette.isLight(), name)
			}
			if surface.tint.A == 0 {
				t.Errorf("%v: the %s has no tint", palette.isLight(), name)
			}
		}
		if palette.chrome().rim.A == 0 || !palette.chrome().refract {
			t.Errorf("%v: floating chrome lost its glass or its rim", palette.isLight())
		}
	}
}

// The shader lights the rim along its light direction, so in dark mode a
// glass pane whose own rim was skipped had dark, almost black ends on the
// sides: the pane looked cut off there. The material's own rim now draws on
// both ends in dark mode too, so the edge stays a light line all the way round.
func TestDarkGlassRimLightsBothEnds(t *testing.T) {
	for name, surface := range map[string]chromeGlass{
		"tasks window": Dark().tasksWindowGlass(),
		"composer":     Dark().composerGlass(),
		"dialog":       Dark().glassSurface(.78, .74),
	} {
		t.Run(name, func(t *testing.T) {
			pal := Dark()
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(pal.Theme(true))
				c.Root().Style(s.Background(pal.conversationCanvas()))
				ui.Box().Style(
					s.Position(s.Absolute), s.Left(40), s.Top(30),
					s.Width(240), s.Height(120), s.Radius(RadiusPanel),
				).Material(surface)
			}, 320, 200)
			tt.Frame()
			img := tt.Image()
			midY := 90
			outside := luma(img.RGBAAt(20, midY))
			inside := luma(img.RGBAAt(80, midY))
			left, right := luma(img.RGBAAt(40, midY)), luma(img.RGBAAt(279, midY))
			if left < inside+8 || left < outside+8 {
				t.Errorf("dark %s left end is not lit: edge=%d inside=%d outside=%d", name, left, inside, outside)
			}
			if right < inside+8 || right < outside+8 {
				t.Errorf("dark %s right end is not lit: edge=%d inside=%d outside=%d", name, right, inside, outside)
			}
		})
	}
}

func luma(c interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) int {
	r, g, b, _ := c.RGBA()
	return int(r>>8)*299/1000 + int(g>>8)*587/1000 + int(b>>8)*114/1000
}
