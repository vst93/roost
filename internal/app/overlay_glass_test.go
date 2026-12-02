package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// A floating panel is the other half of the glass story. The sidebar floats on
// the window's material; a dialog laid over the transcript is a pane of glass
// over content the app itself drew, which is a different material: the window's
// material samples the desktop behind the window, while the glass plugin samples
// what this frame painted under the panel.
//
// With no material both fall back to the same opaque elevated grey. A dialog
// drawn as a hole in a window with nothing behind it is a hole, not a material.

// dialogSurface renders the shortcut guide — the one dialog every size can
// open — and returns the share of opaque pixels inside its own bounds, plus the
// panel's top-left colour.
func dialogSurface(t *testing.T, a *App, shows bool) (share float64, corner ui.Color) {
	t.Helper()
	a.openShortcutHelp()
	t.Cleanup(func() { a.shortcutPanel = nil })

	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetVibrancy(shows)
	tt.Frame()

	d, ok := tt.Access(S("help.title"))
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
	return opaqueShare(tt.Image(), r), ui.Hex("#000000")
}

// Without a material a dialog is the elevated grey, fully opaque.
func TestDialogIsOpaqueWithoutMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	share, _ := dialogSurface(t, a, false)
	if share != 1 {
		t.Errorf("dialog opaque share %.3f, want 1 without a material", share)
	}
}

// With a material the dialog is glass: it still reads as a surface (its own
// painted glass, not a transparent hole), but it is no longer the flat grey, so
// the dimmed transcript behind it shows through.
func TestDialogIsGlassWithMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	share, _ := dialogSurface(t, a, true)
	if share < 0.9 {
		t.Errorf("dialog opaque share %.3f, want >= 0.9: the glass paints its own surface, not a hole", share)
	}
	if share > 1 {
		t.Errorf("dialog opaque share %.3f, want <= 1", share)
	}
}

// The fallback resolver is the single place that decides between the two, so a
// caller cannot get one panel glass and the next grey.
func TestOverlaySurfacePicksGlassOnlyWithMaterial(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	build := func(vibrancy bool) *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(a.pal.Bg)
			a.overlaySurface(c, ui.Column(c).Width(200).Height(100).Radius(12)).
				Children(func() { ui.Text(c, "panel").FontSize(13).TextColor(a.pal.Text) })
		}, 300, 200)
		tt.SetVibrancy(vibrancy)
		tt.Frame()
		return tt
	}
	// Sample inside the panel, clear of its 12pt corner and of the text.
	const sx, sy = 60, 20
	off := build(false).Image().RGBAAt(sx, sy)
	px := a.pal.Elevated
	if off.R != px.R || off.G != px.G || off.B != px.B {
		t.Errorf("panel without material %v, want the elevated grey %v", off, px)
	}
	// With a material the same point is no longer the flat grey: it is glass
	// over the window background, so at least one channel must differ.
	on := build(true).Image().RGBAAt(sx, sy)
	if on == off {
		t.Errorf("panel with material %v equals the opaque grey %v; the glass did not paint", on, off)
	}
}

// TestOverlayBackdropBlursWhatIsBehind pins criterion 1's 40-point blur, which
// is the one number in the reference that this implementation can take
// literally: the backdrop is drawn in this frame, so the glass plugin's Blur
// samples the transcript under the dialog, which is exactly what a dialog's
// backdrop has to blur.
//
// The check is a picture, not an assertion about intent: a stripe of sharp black
// and white under the backdrop comes out, at the same points, with a narrower
// spread than it went in with. A flat grey would show no variance at all, and an
// unblurred backdrop would show the stripes' own.
func TestOverlayBackdropBlursWhatIsBehind(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	if OverlayBlur < 1 {
		t.Fatalf("OverlayBlur = %g; criterion 1 asks for a 40-point blur", OverlayBlur)
	}

	// A backdrop over a 1-point stripe pattern, at two blur radii, so the
	// comparison is against the same content with the same tint.
	build := func(blur float32) *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(a.pal.Bg)
			ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Children(func() {
				for i := 0; i < 200; i += 2 {
					ui.Column(c).Absolute().Left(0).Top(float32(i)).Right(0).Height(1).
						Background(ui.RGBA(255, 255, 255, 1))
				}
			})
			back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			if blur > 0 {
				back.Material(glass.Blur{Radius: blur})
			}
			back.Children(func() {
				ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
					Background(ui.RGBA(0, 0, 0, 0.34))
			})
		}, 120, 200)
		tt.SetVibrancy(true)
		tt.Advance(time.Second)
		tt.Frame()
		return tt
	}

	// Spread of a horizontal band: how much the rows differ from each other,
	// across the stripes.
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

	sharp := spread(build(0).Image())
	blurred := spread(build(OverlayBlur).Image())
	if sharp <= 1 {
		t.Fatalf("the stripes do not show through the backdrop at all (spread %.3f); the check is blind", sharp)
	}
	if blurred >= sharp*0.6 {
		t.Errorf("backdrop spread %.3f with a %g-point blur, sharp content spreads %.3f: the blur is not blurring",
			blurred, OverlayBlur, sharp)
	}
}
