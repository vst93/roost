package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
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
		{material{"barSurface", .34, .30, false, true}, func(p Palette) chromeGlass { return p.barSurface() }},
		// The track is the one material whose tint differs by theme: light mode
		// needs a darker tint than the glass shader will keep visible.
		{material{"segmentedTrack", .55, .26, false, true}, func(p Palette) chromeGlass { return p.segmentedTrack() }},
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
			if got != ui.Hex("#e9edf3") {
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
			if top != pal.Bg.Alpha(.72) || bottom != pal.Bg.Alpha(.50) {
				t.Errorf("light lens = %v → %v, want Bg@.72 → Bg@.50", top, bottom)
			}
			if top.A < 120 || bottom.A < 100 {
				t.Errorf("light lens fades to the canvas: %d → %d", top.A, bottom.A)
			}
			continue
		}
		if top != pal.Elevated.Alpha(.26) || bottom != pal.Bg.Alpha(.10) {
			t.Errorf("dark lens = %v → %v, want Elevated@.26 → Bg@.10", top, bottom)
		}
	}
}

// Radii are the documented four, and nothing else.
func TestGlassBaselineRadii(t *testing.T) {
	if RadiusPanel != 20 || RadiusCard != 14 || RadiusControl != 10 || RadiusPill != 999 {
		t.Fatalf("radii = %g/%g/%g/%g, want 20/14/10/999", RadiusPanel, RadiusCard, RadiusControl, RadiusPill)
	}
}
