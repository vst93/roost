package main

// M155-U2: the glass layers are painted, and they are readable.
//
// The contract (refactor-roost-ui.md §2.1–§2.2) has two halves that a screenshot
// cannot hold on its own: the numbers (alpha, radius, rim) and the contrast
// *after compositing* — a tint at 0.5 alpha over a surface is not the surface,
// and a palette that passes against #F2F2F2 can fail against what the screen
// actually shows. These tests hold both: the numbers as tokens, and the
// composited result as the thing body copy has to stay legible on.

import (
	"encoding/binary"
	"testing"

	"github.com/egoist/asuka/host/fake"
	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
)

// over composites a (with its own alpha) over b: what the screen shows where a
// glass layer covers a surface. Both are palette tokens, so both are RGBA.
func over(a, b ui.Color) ui.Color {
	ar, ag, ab, aa, aok := a.RGBA()
	br, bg, bb, _, bok := b.RGBA()
	if !aok || !bok {
		return b
	}
	t := float32(aa) / 255
	mix := func(x, y uint8) uint8 {
		return uint8(float32(x)*t + float32(y)*(1-t) + 0.5)
	}
	return ui.Color(ops.RGBA(mix(ar, br), mix(ag, bg), mix(ab, bb), 255))
}

// TestGlassCompositedContrast is §2.2 with the glass on: body, secondary and
// disabled text are measured against what the layer composites to, not against
// the raw surface token. This is the assertion that catches a palette whose
// steps are too close together for a translucent layer to sit on.
func TestGlassCompositedContrast(t *testing.T) {
	for _, tc := range palettes {
		// An L1 pane (panel step at glassPane's alpha) over the window, and an
		// L2 card (elevated step at glassCard's alpha) over that pane — the two
		// surfaces text is drawn on in this design.
		pane := over(tc.palette.Panel.Opacity(glassPane.Alpha), tc.palette.Bg)
		card := over(tc.palette.Elevated.Opacity(glassCard.Alpha), pane)
		// A liquid layer over the pane: the selected row and the send circle's
		// neighbours.
		liquid := over(tc.palette.Selected.Opacity(glassLiquid.Alpha), pane)

		for _, surface := range []struct {
			name  string
			color ui.Color
		}{{"L1 pane", pane}, {"L2 card", card}, {"L3 liquid", liquid}} {
			if got := contrastRatio(tc.palette.Text, surface.color); got < 7 {
				t.Errorf("%s: body text on the %s = %.2f:1, want ≥ 7:1", tc.id, surface.name, got)
			}
			if got := contrastRatio(tc.palette.Text2, surface.color); got < 4.5 {
				t.Errorf("%s: secondary text on the %s = %.2f:1, want ≥ 4.5:1", tc.id, surface.name, got)
			}
			if got := contrastRatio(tc.palette.Text3, surface.color); got < 3 {
				t.Errorf("%s: disabled text on the %s = %.2f:1, want ≥ 3:1", tc.id, surface.name, got)
			}
		}
	}
}

// TestGlassSurfacesStep is §2.2's "白/灰主题下玻璃浅色叠层不能发灰发脏" measured
// where it happens: the composited pane must be visibly apart from the window,
// and the composited card from the pane. A palette with steps 5 levels apart
// passes a test of the raw hexes and fails this one — which is what M155-U2
// found on white (255 / 250 / 242 composited to 255 / 252 / 247).
func TestGlassSurfacesStep(t *testing.T) {
	for _, tc := range palettes {
		pane := over(tc.palette.Panel.Opacity(glassPane.Alpha), tc.palette.Bg)
		card := over(tc.palette.Elevated.Opacity(glassCard.Alpha), pane)
		steps := []struct {
			name string
			a, b ui.Color
		}{
			{"window→pane", tc.palette.Bg, pane},
			{"pane→card", pane, card},
		}
		for _, step := range steps {
			ar, ag, ab, _, ok := step.a.RGBA()
			br, bg, bb, _, ok2 := step.b.RGBA()
			if !ok || !ok2 {
				t.Fatalf("%s: %s is not an RGBA color", tc.id, step.name)
			}
			diff := max(absDiff(ar, br), absDiff(ag, bg), absDiff(ab, bb))
			if diff < 4 {
				t.Errorf("%s: %s differs by %d levels after compositing, want ≥ 4", tc.id, step.name, diff)
			}
		}
	}
}

// TestGlassFillIsAGradientWithTheLayersNumbers: a layer's fill carries its
// alpha (so what is behind shows through), the rim is lighter than the body and
// the shade darker, and the layers differ from each other — a card that paints
// exactly like a pane is not a second layer.
func TestGlassFillIsAGradientWithTheLayersNumbers(t *testing.T) {
	for _, tc := range palettes {
		for _, layer := range []struct {
			name  string
			glass Glass
			tint  ui.Color
		}{
			{"L1 pane", glassPane, tc.palette.Panel},
			{"L2 card", glassCard, tc.palette.Elevated},
			{"L3 liquid", glassLiquid, tc.palette.Selected},
		} {
			g := layer.glass.fill(layer.tint)
			if g == nil || len(g.Colors) < 3 {
				t.Fatalf("%s: no gradient", layer.name)
			}
			if len(g.Locations) != len(g.Colors) {
				t.Fatalf("%s: %d colors, %d locations", layer.name, len(g.Colors), len(g.Locations))
			}
			// Every stop keeps the layer's alpha: a fully opaque stop would hide
			// what is behind the glass at that part of the layer.
			for i, c := range g.Colors {
				if a := c.Alpha(); a > uint8(layer.glass.Alpha*255)+1 {
					t.Errorf("%s: stop %d has alpha %d, want ≤ %d", layer.name, i, a,
						uint8(layer.glass.Alpha*255)+1)
				}
			}
			// The rim is the lightest stop and the last one the darkest.
			rim, body, low := relativeLuminance(g.Colors[0]), relativeLuminance(g.Colors[1]), relativeLuminance(g.Colors[len(g.Colors)-1])
			if rim <= body {
				t.Errorf("%s: the rim (%.4f) is not lighter than the body (%.4f)", layer.name, rim, body)
			}
			if low >= body {
				t.Errorf("%s: the bottom shade (%.4f) is not darker than the body (%.4f)", layer.name, low, body)
			}
			// It runs top to bottom: a gradient along x would light a column,
			// not an edge.
			if g.Start.Y == g.End.Y {
				t.Errorf("%s: the gradient is not vertical", layer.name)
			}
		}
	}
}

// TestLiquidFillBrightensWhenPressed is §1's "按下时的折射位移（不位移布局，只改
// 高光/亮度）": the pressed fill is brighter at the rim than the resting one, and
// the two are different gradients (so the style really changes).
func TestLiquidFillBrightensWhenPressed(t *testing.T) {
	for _, tc := range palettes {
		rest := liquidFill(glassLiquid, tc.palette.Accent, 1, false)
		down := liquidFill(glassLiquid, tc.palette.Accent, 1, true)
		if relativeLuminance(down.Colors[0]) <= relativeLuminance(rest.Colors[0]) {
			t.Errorf("%s: pressing does not brighten the rim", tc.id)
		}
		// The body lifts too (the control looks lit from within), but it never
		// becomes the label's color: the glyph has to stay readable on it.
		body := down.Colors[1]
		if relativeLuminance(body) <= relativeLuminance(rest.Colors[1]) {
			t.Errorf("%s: pressing does not lift the body", tc.id)
		}
		if got := contrastRatio(tc.palette.OnAccent, body); got < 4.5 {
			t.Errorf("%s: the label on a pressed control = %.2f:1, want ≥ 4.5:1", tc.id, got)
		}
	}
}

// TestGlassLayersAreOnTheScreen is the wiring: the window's panes and cards
// really wear the layers (a token nothing paints is a token that does not
// exist). The sidebar is an L1 pane with the pane's alpha in its fill; the
// composer is an L2 card; the send circle is an L3 fill with a gradient.
func TestGlassLayersAreOnTheScreen(t *testing.T) {
	t.Cleanup(func() { theme = blackPalette })
	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(appConfig{src: fixture()})
		return s.root()
	}, uitest.Platform(ui.PlatformMacOS))
	a.Settle()
	// Pick a session: the send circle has no fill at all while there is no
	// target (a disabled control is the hover step, no gradient).
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	// The sidebar's pane: the column that holds the session list. Found by
	// walking the tree for a view whose gradient's first stop is the pane rim.
	if !hasGradientMatching(t, a, glassPane, theme.Panel) {
		t.Errorf("no view is filled with the L1 pane's glass")
	}
	if !hasGradientMatching(t, a, glassCard, theme.Elevated) {
		t.Errorf("no view is filled with the L2 card's glass")
	}

	// The send circle: a round control whose fill is the liquid layer.
	circle := a.Get(sendLabel)
	g := decodeGradient(t, circle)
	if g == nil {
		t.Fatalf("the send circle has no glass fill")
	}
	if len(g) < 3 {
		t.Fatalf("the send circle's fill has %d stops", len(g))
	}
}

// hasGradientMatching reports whether any view's gradient is the given layer's
// fill over the given tint.
func hasGradientMatching(t *testing.T, a *uitest.App, layer Glass, tint ui.Color) bool {
	t.Helper()
	want := layer.fill(tint)
	for _, v := range a.All(ops.KindView) {
		got := decodeGradient(t, v)
		if got == nil || len(got) != len(want.Colors) {
			continue
		}
		same := true
		for i := range got {
			if got[i] != want.Colors[i] {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

// decodeGradient reads a view's PropGradient back into its colors: the prop is
// a count, then per stop a u64 color and an f32 location, then the line's four
// f32. It returns nil when the view has no gradient.
func decodeGradient(t *testing.T, v *fake.View) []ui.Color {
	t.Helper()
	raw := v.Props[ops.PropGradient].Bytes
	if len(raw) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(raw))
	if count == 0 {
		return nil
	}
	out := make([]ui.Color, 0, count)
	for i := 0; i < count; i++ {
		at := 4 + i*12
		if len(raw) < at+12 {
			t.Fatalf("a gradient's %d stops do not fit in %d bytes", count, len(raw))
		}
		out = append(out, ui.Color(binary.LittleEndian.Uint64(raw[at:])))
	}
	return out
}
