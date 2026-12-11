package app

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A floating panel is the other half of the glass story. The sidebar floats on
// the window's material; a dialog laid over the transcript is a pane of glass
// over content the app itself drew, which is a different material: the window's
// material samples the desktop behind the window, while the glass plugin samples
// what this frame painted under the panel.
//
// That difference is why the two take different gates. The sidebar needs the
// window's material and is opaque without it — a hole onto a desktop is a hole.
// A dialog samples this frame, which the plugin draws with its own shaders on
// every platform, so it is glass everywhere; gating it on the window's material
// is what left Linux and pre-22H2 Windows with flat grey rectangles.

// dialogSurface renders the shortcut guide — the one dialog every size can
// open — and returns the share of opaque pixels inside its own bounds, plus the
// panel's top-left colour.
func dialogSurface(t *testing.T, a *App, shows bool) (share float64, corner s.Color) {
	t.Helper()
	a.openShortcutHelp()
	t.Cleanup(func() { a.shortcutPanel = nil })

	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetVibrancy(shows)
	tt.Frame()

	d, ok := tt.AccessNamed(S("help.title"))
	if !ok {
		t.Fatalf("shortcut guide dialog %q not found", S("help.title"))
	}
	b := d.Bounds
	if b.W <= 0 || b.H <= 0 {
		t.Fatalf("dialog rect %+v, want a positive size", b)
	}
	r := image.Rect(int(b.X)+20, int(b.Y)+20, int(b.X+b.W)-20, int(b.Y+b.H)-20)
	if r.Empty() {
		t.Fatalf("dialog %+v too small to sample", b)
	}
	return opaqueShare(tt.Image(), r), s.Hex("#000000")
}

// A dialog is a surface everywhere, never a hole: its glass paints its own
// frost over the dimmed transcript, so the panel still reads as a thing laid on
// the window rather than as a window cut out of it. This holds whether or not
// the window has a material of the platform's, because the glass here samples
// this frame and not the desktop.
func TestDialogIsASurfaceEverywhere(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	for _, material := range []bool{false, true} {
		share, _ := dialogSurface(t, a, material)
		if share < 0.9 {
			t.Errorf("dialog opaque share %.3f with window material %v, want >= 0.9: the glass paints its own surface, not a hole", share, material)
		}
		if share > 1 {
			t.Errorf("dialog opaque share %.3f, want <= 1", share)
		}
	}
}

// Every dialog takes its surface from one function, and that function always
// answers glass. It used to answer "glass only where the window has a material,
// the elevated grey otherwise", which meant the majority of the platforms this
// binary ships to never saw the material at all.
func TestOverlaySurfaceIsGlassWithOrWithoutAWindowMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	build := func(vibrancy bool) *ui.Tester {
		tt := ui.NewTester(func() {
			c := ui.Current()
			// TODO(mygo 1.0): .Background(a.pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			c.Root().Style(s.Background(a.pal.Bg))
			a.overlaySurface(ui.Column().Style(s.Width(200), s.Height(100), s.Radius(12))).
				Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("panel").Style(s.FontSize(13), s.TextColor(a.pal.Text))
				})
		}, 300, 200)
		tt.SetVibrancy(vibrancy)
		tt.Frame()
		return tt
	}
	// Sample inside the panel, clear of its 12pt corner and of the text.
	const sx, sy = 60, 20
	flat := a.pal.Elevated
	for _, material := range []bool{false, true} {
		got := build(material).Image().RGBAAt(sx, sy)
		if got.R == flat.R && got.G == flat.G && got.B == flat.B {
			t.Errorf("panel with window material %v is the flat elevated grey %v: the glass did not paint", material, got)
		}
	}
}

// TestOverlayBackdropBlursWhatIsBehind pins criterion 1's 40-point blur on the
// path the app takes: a.overlayBack, the layer every one of the twelve dialogs
// sits on.
//
// The first version of this test built its own `glass.Blur` and measured that,
// so removing the blur from `overlayBack` left it green — the same "gate that
// does not touch the thing it names" the review had already caught once. This
// one draws stripes, then asks the app for the backdrop over them, and reads the
// pixels: the stripes must come out blurred.
//
// The control is the stripes themselves, with no backdrop over them. It used to
// be the same backdrop on a window with no material, which was a plain scrim —
// but the backdrop is now blurred on every platform, so that control would have
// measured a blur against a blur and passed whatever happened. The stripes
// alone are the only honest thing to compare against.
func TestOverlayBackdropBlursWhatIsBehind(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	if OverlayBlur < 1 {
		t.Fatalf("OverlayBlur = %g; criterion 1 asks for a 40-point blur", OverlayBlur)
	}

	// Sharp content: 1-point white stripes on the window's own background,
	// with the app's own backdrop over them or not.
	build := func(withBackdrop bool) *ui.Tester {
		tt := ui.NewTester(func() {
			c := ui.Current()
			// TODO(mygo 1.0): .Background(a.pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			c.Root().Style(s.Background(a.pal.Bg))
			for i := 0; i < 200; i += 2 {
				ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Top(float32(i)), s.Right(0), s.Height(1), s.Background(s.RGBA(255, 255, 255, 1)))
			}
			if withBackdrop {
				// The app's own backdrop, unmodified: this is what the dialogs use.
				a.overlayBack()
			}
		}, 120, 200)
		tt.Advance(time.Second)
		tt.Frame()
		return tt
	}

	// Spread of a horizontal band: how much the rows differ from each other
	// across the stripes. A blur pulls them together; a scrim scales them but
	// keeps them apart.
	spread := func(img image.Image) float64 {
		var lo, hi float64 = 1e9, -1e9
		for y := 40; y < 140; y++ {
			sum := 0.0
			for x := 20; x < 100; x++ {
				r, _, _, _ := img.At(x, y).RGBA()
				sum += float64(r >> 8)
			}
			mean := sum / 80
			if mean < lo {
				lo = mean
			}
			if mean > hi {
				hi = mean
			}
		}
		return hi - lo
	}

	sharp := spread(build(false).Image())
	blurred := spread(build(true).Image())
	if sharp <= 1 {
		t.Fatalf("the stripes do not show at all (spread %.3f); the check is blind", sharp)
	}
	if blurred >= sharp*0.6 {
		t.Errorf("backdrop spread %.3f over a %g-point blur, the bare stripes spread %.3f: overlayBack is not blurring",
			blurred, OverlayBlur, sharp)
	}
}
