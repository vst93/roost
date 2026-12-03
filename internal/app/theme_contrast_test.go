package app

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The palette's promise, as a test rather than a comment: the window is built
// from exactly three depths of grey, and every colour that is written as text
// is readable on every surface it can land on.
//
// The surfaces are not just Bg/Panel/Elevated: a row's hover and selected
// states are the *lightest* backgrounds text sits on, and the selected row is
// a blue tint, which is where a status colour is easiest to lose. Checking
// only the base surfaces would let a colour pass here and be unreadable in the
// one row a person is looking at.

// threeDepths are the surfaces, lightest last: a palette that adds a fourth
// depth (or removes one) fails the distinctness check below, which is what
// keeps the scale from drifting back into a pile of ad-hoc greys.
func surfaces(p Palette) []struct {
	name   string
	color  ui.Color
	want   float64 // minimum ratio for text written on it
	opaque bool
} {
	return []struct {
		name   string
		color  ui.Color
		want   float64
		opaque bool
	}{
		{"Bg", p.Bg, 4.5, true},
		{"Panel", p.Panel, 4.5, true},
		{"Elevated", p.Elevated, 4.5, true},
		{"Hover", p.Hover, 4.5, true},
		{"Selected", p.Selected, 4.5, true},
	}
}

// TestPaletteSurfacesAreThreeDistinctDepths pins the scale: Bg < Panel <
// Elevated in luminance, each clearly apart, and Hover/Selected derived from
// them rather than invented. Three steps is the whole point of the material;
// a fourth makes the window look like a web page with nested cards.
func TestPaletteSurfacesAreThreeDistinctDepths(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Palette
	}{
		{"Dark", Dark()},
		{"Light", Light()},
	} {
		t.Run(c.name, func(t *testing.T) {
			lum := func(col ui.Color) float64 { return focusLuminance(col) }
			bg, panel, elevated := lum(c.p.Bg), lum(c.p.Panel), lum(c.p.Elevated)
			if c.name == "Dark" {
				if !(bg < panel && panel < elevated) {
					t.Fatalf("depths not increasing: Bg=%g Panel=%g Elevated=%g", bg, panel, elevated)
				}
			} else {
				if !(bg > panel && panel > elevated) {
					t.Fatalf("depths not decreasing: Bg=%g Panel=%g Elevated=%g", bg, panel, elevated)
				}
			}
			// Each step must be visible without a border: a ratio of 1.05 is
			// about the smallest difference the eye reliably reads on a flat
			// surface.
			for _, step := range []struct {
				name string
				a, b ui.Color
			}{
				{"Bg-Panel", c.p.Bg, c.p.Panel},
				{"Panel-Elevated", c.p.Panel, c.p.Elevated},
			} {
				if r := focusContrastRatio(step.a, step.b); r < 1.05 {
					t.Errorf("%s: %s ratio %.3f, want >= 1.05 so the step is visible", c.name, step.name, r)
				}
			}
			// Hover and Selected are opaque and must differ from the surface
			// they sit on, or a row's state is invisible.
			if c.p.Hover == c.p.Panel {
				t.Errorf("%s: Hover equals Panel", c.name)
			}
			if c.p.Selected == c.p.Panel {
				t.Errorf("%s: Selected equals Panel", c.name)
			}
			if c.p.Hairline == c.p.Bg || c.p.Hairline == c.p.Elevated {
				t.Errorf("%s: Hairline does not separate the depths", c.name)
			}
		})
	}
}

// glassSurfaces are the two extremes the sidebar's material can composite
// over: a white desktop (lightest, where dark palette text is hardest to read)
// and a black one (darkest, where light palette text is). The material is 80%
// opaque, so what a person actually reads is Glass over the desktop, not Glass
// itself — checking the base colour alone would say nothing about the screen.
func glassSurfaces(p Palette) []struct {
	name   string
	color  ui.Color
	want   float64
	opaque bool
} {
	composite := func(backdrop uint8) ui.Color {
		mix := func(fg, bg uint8) uint8 {
			a := float64(p.Glass.A) / 255
			return uint8(math.Round(float64(fg)*a + float64(bg)*(1-a)))
		}
		return ui.RGBA(mix(p.Glass.R, backdrop), mix(p.Glass.G, backdrop), mix(p.Glass.B, backdrop), 255)
	}
	return []struct {
		name   string
		color  ui.Color
		want   float64
		opaque bool
	}{
		{"Glass over white", composite(255), 4.5, false},
		{"Glass over black", composite(0), 4.5, false},
	}
}

// TestPaletteTextContrast is the readability gate: body text, secondary text,
// tertiary text and every status colour, measured on all five surfaces.
func TestPaletteTextContrast(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Palette
	}{
		{"Dark", Dark()},
		{"Light", Light()},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Opaque surfaces and the material's two extremes together: the
			// sidebar carries status sentences on glass, so passing on the
			// three greys alone would leave the one surface a person stares at
			// unmeasured.
			surfs := append(surfaces(c.p), glassSurfaces(c.p)...)
			for _, col := range []struct {
				name string
				c    ui.Color
			}{
				{"Text", c.p.Text},
				{"Text2", c.p.Text2},
				{"Text3", c.p.Text3},
				{"Working", c.p.Working},
				{"Blocked", c.p.Blocked},
				{"Done", c.p.Done},
				{"AccentText", c.p.AccentText},
			} {
				for _, s := range surfs {
					ratio := focusContrastRatio(col.c, s.color)
					if math.IsNaN(ratio) || ratio < s.want {
						t.Errorf("%s: %s on %s ratio %.3f, want >= %.1f", c.name, col.name, s.name, ratio, s.want)
					}
				}
			}
			// Unknown is a 6pt dot and never a sentence, so it is held to the
			// non-text 3:1 threshold instead.
			for _, s := range surfs {
				if ratio := focusContrastRatio(c.p.Unknown, s.color); ratio < 3.0 {
					t.Errorf("%s: Unknown dot on %s ratio %.3f, want >= 3.0", c.name, s.name, ratio)
				}
			}
			// The one primary action carries white label text on AccentFill,
			// and keeps it under the pointer: AccentHover is a fill, not a
			// 1px mark, so it is held to the text floor too.
			for _, s := range []struct {
				name string
				bg   ui.Color
			}{
				{"AccentFill", c.p.AccentFill},
				{"AccentHover", c.p.AccentHover},
			} {
				if ratio := focusContrastRatio(c.p.OnAccent, s.bg); ratio < 4.5 {
					t.Errorf("%s: OnAccent on %s ratio %.3f, want >= 4.5", c.name, s.name, ratio)
				}
			}
			// Accent is a graphic (selection, links, a 1px mark), so 3:1.
			for _, s := range surfs {
				if ratio := focusContrastRatio(c.p.Accent, s.color); ratio < 3.0 {
					t.Errorf("%s: Accent on %s ratio %.3f, want >= 3.0", c.name, s.name, ratio)
				}
			}
		})
	}
}

// TestPaletteGlassIsTranslucent pins the material: the sidebar and overlays
// are drawn at 80% over whatever is behind them, and the stroke that separates
// them is a translucent 1px line rather than a solid grey.
func TestPaletteGlassIsTranslucent(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Palette
	}{
		{"Dark", Dark()},
		{"Light", Light()},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.p.Glass.A == 255 {
				t.Errorf("%s: Glass is opaque (%d); want a translucent material", c.name, c.p.Glass.A)
			}
			if c.p.Glass.A < 200 {
				t.Errorf("%s: Glass alpha %d is so low the window behind it reads as noise", c.name, c.p.Glass.A)
			}
			if c.p.Stroke.A == 255 {
				t.Errorf("%s: Stroke is opaque (%d); the 1px separator must composite", c.name, c.p.Stroke.A)
			}
			if c.p.Stroke.A < 20 || c.p.Stroke.A > 40 {
				t.Errorf("%s: Stroke alpha %d outside the 8%%–12%% band", c.name, c.p.Stroke.A)
			}
		})
	}
}

// TestPaletteTokensMatchSpec guards the numbers the brief fixed, so a later
// change cannot quietly return the window to 8px radii and 13.5px type.
func TestPaletteTokensMatchSpec(t *testing.T) {
	// Softer than the first brief's 14/10/6: a 6-point corner on a 44-point
	// row is a rectangle with a nick taken out of it, and 10/14/20 is the
	// scale where a corner reads as a corner rather than as a defect.
	if RadiusPanel != 20 || RadiusCard != 14 || RadiusControl != 10 || RadiusPill != 999 {
		t.Errorf("radii = panel %g card %g control %g pill %g, want 20/14/10/999",
			RadiusPanel, RadiusCard, RadiusControl, RadiusPill)
	}
	if SidebarWidth != 320 || ToolbarHeight != 52 || RowHeight != 64 {
		t.Errorf("layout = sidebar %g toolbar %g row %g, want 320/52/64",
			SidebarWidth, ToolbarHeight, RowHeight)
	}
	if FontBody != 15 || FontBodySm != 13 || FontLabel != 11 {
		t.Errorf("type = body %g sm %g label %g, want 15/13/11", FontBody, FontBodySm, FontLabel)
	}
}

// TestTypeScaleAndTracking pins criterion 3's numbers: a serif display scale of
// 24/32/40 and two trackings, closed on the display sizes and open on the
// uppercase labels. The tracking has to be a function of the size — an em is
// proportional, so a fixed DIP offset would be -0.01em at 40 and -0.024em at 17.
func TestTypeScaleAndTracking(t *testing.T) {
	for _, c := range []struct {
		name string
		got  float32
		want float32
	}{
		{"FontTitle", FontTitle, 24},
		{"FontHeading", FontHeading, 32},
		{"FontDisplay", FontDisplay, 40},
	} {
		if c.got != c.want {
			t.Errorf("%s = %g, want %g", c.name, c.got, c.want)
		}
	}
	if !(FontSubhead < FontTitle && FontTitle < FontHeading && FontHeading < FontDisplay) {
		t.Errorf("serif scale is not ascending: %g/%g/%g/%g",
			FontSubhead, FontTitle, FontHeading, FontDisplay)
	}
	// -0.01em at the display sizes: a 40pt heading loses 0.4 points of tracking.
	for _, size := range []float32{FontTitle, FontHeading, FontDisplay} {
		want := -0.01 * size
		if got := Tracking(size); math.Abs(float64(got-want)) > 0.001 {
			t.Errorf("Tracking(%g) = %g, want %g", size, got, want)
		}
	}
	// +0.02em on an uppercase label: 11pt opens by 0.22 points.
	if got, want := TrackingLabel(FontLabel), float32(0.02*FontLabel); math.Abs(float64(got-want)) > 0.001 {
		t.Errorf("TrackingLabel(%g) = %g, want %g", FontLabel, got, want)
	}
	if Tracking(40) >= 0 || TrackingLabel(11) <= 0 {
		t.Error("display tracking must tighten and label tracking must open")
	}
}
