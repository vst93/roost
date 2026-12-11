package app

import (
	"image"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// checkShotGeometry complements the text gates: a frame can contain the right
// words yet leave an unpainted strip or move the composer away from the bottom.
// Only the streaming composer is constrained in the accessibility tree; nodes
// clipped by transcript/settings scrollers are legitimately outside the frame.
func checkShotGeometry(t *testing.T, scene string, tt *ui.Tester, pal Palette, w, h int) {
	t.Helper()
	checks := 0
	check := func(gate string, ok bool, format string, args ...any) {
		t.Helper()
		checks++
		if !ok {
			t.Errorf("%s: %s: "+format, append([]any{scene, gate}, args...)...)
		}
	}

	img := tt.Image()
	bounds := img.Bounds()
	check("G1.1", bounds == image.Rect(0, 0, w, h), "frame=%v, want %v", bounds, image.Rect(0, 0, w, h))

	// Compare exported RGB channels, not ui.Color structs (which carry private
	// color-space data). The background set comes from this scene's palette.
	backgrounds := [...]s.Color{pal.Bg, pal.Panel, pal.Elevated, pal.Hover, pal.Selected}
	black, bottomBlack, content := 0, 0, 0
	const bottomRows = 40
	// Inspect every pixel, including single-pixel black bands: no sampling.
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			p := img.RGBAAt(x, y)
			// An unpainted pixel is opaque black. A translucent one is painted:
			// the seam between the sidebar and the content is `Stroke`, which is
			// white at 10% in dark mode and black at 8% in light, and reading
			// only its RGB called a correctly drawn seam an unpainted frame.
			isBlack := p.R == 0 && p.G == 0 && p.B == 0 && p.A == 255
			if isBlack {
				black++
			}
			if y < h-bottomRows || y >= h {
				continue
			}
			if isBlack {
				bottomBlack++
			}
			isBackground := false
			for _, bg := range backgrounds {
				if p.R == bg.R && p.G == bg.G && p.B == bg.B {
					isBackground = true
					break
				}
			}
			if !isBackground {
				content++
			}
		}
	}
	check("G1.2", black == 0, "frame has %d pure-black pixels, want 0", black)
	check("G1.3", bottomBlack == 0, "bottom %d rows have %d pure-black pixels, want 0", bottomRows, bottomBlack)
	// These empty scenes intentionally have no bottom controls. The pixel
	// checks above still catch an unpainted strip in their backgrounds.
	switch scene {
	case "no-source-dark", "connected-empty-dark", "connecting-source-dark":
	default:
		check("G1.4", content >= 100, "bottom %d rows have %d non-background pixels, want >= 100", bottomRows, content)
	}

	if scene == "streaming-dark" || scene == "streaming-still" {
		check("G2.1", content >= 1000, "bottom %d rows have %d non-background pixels, want >= 1000", bottomRows, content)
		composer, ok := tt.AccessNamed(S("composer.label"))
		check("G2.2", ok, "composer %q exists=%t, want true", S("composer.label"), ok)
		r := composer.Bounds
		check("G2.3", r.W > 0 && r.H > 0 && r.X >= 0 && r.Y >= 0 && r.X+r.W <= float32(w) && r.Y+r.H <= float32(h),
			"composer rect=%+v, want positive size completely inside %dx%d", r, w, h)
		gap := float32(h) - (r.Y + r.H)
		check("G2.4", gap <= 80, "composer bottom=%g, window height=%d, gap=%g, want <= 80", r.Y+r.H, h, gap)
		t.Logf("%s: composer rect=%+v bottom=%g gap=%g", scene, r, r.Y+r.H, gap)
	}
	// This reports the checks actually executed, not a replacement for them.
	t.Logf("%s: geometry checks=%d frame=%v black=%d bottom-black=%d bottom-content=%d",
		scene, checks, bounds, black, bottomBlack, content)
}
