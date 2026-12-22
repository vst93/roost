package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

// The frozen glass baseline, as a test.
//
// docs/GLASS.md records what the product's material system is; this pins the
// numbers it records. A change here is a product decision, not a refactor:
// update the document first, then this table, and say why in the commit.
func TestGlassBaselineMaterials(t *testing.T) {
	type material struct {
		name    string
		light   float32 // tint alpha in the light theme
		dark    float32 // tint alpha in the dark theme
		rim     bool    // paints its own rim over the shader's
		refract bool    // is liquid glass, not a flat fill
	}
	dark, light := Dark(), Light()
	for _, entry := range []struct {
		material material
		get      func(Palette) chromeGlass
	}{
		{material{"chrome", .28, .24, true, true}, func(p Palette) chromeGlass { return p.chrome() }},
		{material{"composerGlass", .62, .58, true, true}, func(p Palette) chromeGlass { return p.composerGlass() }},
		{material{"historyBar", .72, .68, true, true}, func(p Palette) chromeGlass { return p.historyGlass() }},
		{material{"primaryGlass", .92, .90, true, true}, func(p Palette) chromeGlass { return p.primaryGlass() }},
		{material{"stopGlass", .16, .24, true, true}, func(p Palette) chromeGlass { return p.stopGlass() }},
		{material{"barSurface", .34, .30, false, true}, func(p Palette) chromeGlass { return p.barSurface() }},
		{material{"segmentedTrack", .30, .26, false, true}, func(p Palette) chromeGlass { return p.segmentedTrack() }},
		{material{"controlGlass", .25, .21, false, false}, func(p Palette) chromeGlass { return p.controlGlass() }},
		{material{"popover", .68, .64, true, true}, func(p Palette) chromeGlass { return p.glassSurface(.68, .64) }},
		{material{"dialog", .78, .74, true, true}, func(p Palette) chromeGlass { return p.glassSurface(.78, .74) }},
	} {
		for _, theme := range []struct {
			name string
			pal  Palette
			want float32
		}{{"light", light, entry.material.light}, {"dark", dark, entry.material.dark}} {
			got := entry.get(theme.pal)
			if got.tint.A != uint8(theme.want*255+0.5) {
				t.Errorf("%s/%s: tint alpha %d, want %.2f", entry.material.name, theme.name, got.tint.A, theme.want)
			}
			if got.refract != entry.material.refract {
				t.Errorf("%s/%s: refract = %v, want %v", entry.material.name, theme.name, got.refract, entry.material.refract)
			}
			if hasRim := got.rim.A > 0; hasRim != entry.material.rim {
				t.Errorf("%s/%s: own rim = %v, want %v", entry.material.name, theme.name, hasRim, entry.material.rim)
			}
		}
	}
}

// The whole window is one background: the sidebar sits on the same canvas as
// the transcript, and the lens over it is what separates the two halves.
func TestGlassBaselineOneCanvas(t *testing.T) {
	for _, pal := range []Palette{Dark(), Light()} {
		if got := pal.conversationCanvas(); pal.isLight() {
			if got != s.Hex("#e9edf3") {
				t.Errorf("light canvas = %v, want the cool #e9edf3", got)
			}
		} else if got != pal.Panel {
			t.Errorf("dark canvas = %v, want Panel", got)
		}
	}
}

// The sidebar lens keeps its two tints and the inner hairline that gives it an
// edge over a uniform canvas. In light mode both ends stay light: a lens that
// faded to the canvas left the sidebar with no edge of its own.
func TestGlassBaselineSidebarLens(t *testing.T) {
	for _, pal := range []Palette{Dark(), Light()} {
		top, bottom := pal.lensTint()
		if pal.isLight() {
			if top != s.RGBA(0, 0, 0, .05) || bottom != s.RGBA(0, 0, 0, .03) {
				t.Errorf("light lens = %v → %v, want black@.05 → black@.03", top, bottom)
			}
			// The panel is a step darker than the chat canvas, never lighter:
			// white glass controls have to sit on something darker than they are.
			if colorLuma(top) >= colorLuma(pal.conversationCanvas()) {
				t.Errorf("light lens %v is not darker than the canvas %v", top, pal.conversationCanvas())
			}
			continue
		}
		if top != pal.Elevated.Alpha(.26) || bottom != pal.Bg.Alpha(.10) {
			t.Errorf("dark lens = %v → %v, want Elevated@.26 → Bg@.10", top, bottom)
		}
	}
}

// colorLuma is the perceived brightness of a palette colour, 0 to 255.
func colorLuma(c s.Color) int {
	return int(c.R)*299/1000 + int(c.G)*587/1000 + int(c.B)*114/1000
}

// Radii are the documented four, and nothing else.
func TestGlassBaselineRadii(t *testing.T) {
	if RadiusPanel != 20 || RadiusCard != 14 || RadiusControl != 10 || RadiusPill != 999 {
		t.Fatalf("radii = %g/%g/%g/%g, want 20/14/10/999", RadiusPanel, RadiusCard, RadiusControl, RadiusPill)
	}
}
