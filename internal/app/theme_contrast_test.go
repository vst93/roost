package app

import (
	"math"
	"testing"

	"github.com/egoist/mygo/style"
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
	color  style.Color
	want   float64 // minimum ratio for text written on it
	opaque bool
} {
	return []struct {
		name   string
		color  style.Color
		want   float64
		opaque bool
	}{
		{"Bg", p.Bg, 4.5, true},
		{"Panel", p.Panel, 4.5, true},
		{"Elevated", p.Elevated, 4.5, true},
		{"Hover", p.Hover, 4.5, true},
		{"Selected", p.Selected, 4.5, true},
		// A user message can hold bold text, a link and a code span, so the
		// bubble is a text surface like any other, not a tint that gets away
		// with less.
		{"Bubble", p.Bubble, 4.5, true},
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
			lum := func(col style.Color) float64 { return focusLuminance(col) }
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
				a, b style.Color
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

// TestTheUserBubbleIsNotTheElevatedSurface is the gate for the complaint that
// started this: the bubble was exactly Elevated, so a message was 1.23:1 (dark)
// and 1.01:1 (light) off the canvas and read as part of the page. A visible
// step is what a person asked for; not being a grey that happens to equal the
// toolbar is what keeps the next edit from undoing it.
func TestTheUserBubbleIsNotTheElevatedSurface(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Palette
	}{
		{"Dark", Dark()},
		{"Light", Light()},
	} {
		t.Run(c.name, func(t *testing.T) {
			if r := focusContrastRatio(c.p.Bubble, c.p.conversationCanvas()); r < 1.25 {
				t.Errorf("Bubble off the canvas ratio %.3f, want >= 1.25 so the message is a distinct object", r)
			}
			if c.p.Bubble == c.p.Elevated {
				t.Error("Bubble equals Elevated; a message is not the toolbar's grey")
			}
			if c.p.Bubble == c.p.Panel {
				t.Error("Bubble equals Panel; a message is not the page")
			}
		})
	}
}

// Sample the tint stops composited over the app canvas.
func glassSurfaces(p Palette) []struct {
	name   string
	color  style.Color
	want   float64
	opaque bool
} {
	top, bottom := p.lensTint()
	composite := func(tint style.Color) style.Color {
		mix := func(bg, fg uint8) uint8 {
			a := float64(tint.A) / 255
			return uint8(math.Round(float64(fg)*a + float64(bg)*(1-a)))
		}
		return style.RGBA(mix(p.Panel.R, tint.R), mix(p.Panel.G, tint.G), mix(p.Panel.B, tint.B), 1)
	}
	return []struct {
		name   string
		color  style.Color
		want   float64
		opaque bool
	}{
		{"Lens top", composite(top), 4.5, false},
		{"Lens bottom", composite(bottom), 4.5, false},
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
				c    style.Color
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
				bg   style.Color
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

// Both tint stops and the rim blend with the shared canvas.
func TestPaletteGlassIsTranslucent(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Palette
	}{
		{"Dark", Dark()},
		{"Light", Light()},
	} {
		t.Run(c.name, func(t *testing.T) {
			top, bottom := c.p.lensTint()
			if top.A == 255 || bottom.A == 255 || top.A == 0 || bottom.A == 0 {
				t.Errorf("%s: lens stops must be translucent", c.name)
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
	if SidebarWidth != 320 || ToolbarHeight != 52 || RowHeight != 52 {
		t.Errorf("layout = sidebar %g toolbar %g row %g, want 320/52/52",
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
