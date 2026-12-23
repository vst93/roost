package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The focused pane is lit glass, not a drawn outline: its top lip catches a
// highlight far brighter than a resting pane's hairline, the unfocused half is
// veiled back a step, and hovering the unfocused half previews the focus part
// way before a click moves it.
func TestSplitFocusLightsTheFocusedPaneAndHoverPreviewsIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		pal  Palette
	}{{"dark", Dark()}, {"light", Light()}} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestNoSource(t)
			t.Cleanup(a.client.Close)
			a.pal = tc.pal
			a.theme = tc.pal.Theme(!tc.pal.isLight())
			attachSplitScreenFixture(t, a)
			a.setInventory(inventoryHerdr)
			k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
			a.open(k)
			waitLoad(t, a)
			a.openTerminal()
			waitTerminal(t, a)
			ref, _ := a.client.Session(k)
			a.splitPane(ref, adapter.SplitDown)
			waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
			if a.term == nil || a.term.key.ID != "w1:p2" {
				t.Fatalf("focused pane = %+v, want w1:p2", a.term)
			}
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if effects := tt.StaticEffects(); len(effects) > 0 {
				t.Fatalf("effects that read no signal: %v", effects)
			}

			b := a.splitAreas["s1"].Bounds()
			if b.W <= 0 || b.H <= 0 {
				t.Fatalf("split bounds = %+v, want a laid-out deck", b)
			}
			paneH := (b.H - Space4) / 2
			topY := b.Y
			bottomY := b.Y + paneH + Space4
			x := b.X + b.W*.72
			topMid := ui.Point{X: x, Y: topY + paneH*.72}
			bottomMid := ui.Point{X: x, Y: bottomY + paneH*.72}

			image := tt.Image()
			brightness := func(x, y int) int {
				c := image.RGBAAt(x, y)
				return (int(c.R) + int(c.G) + int(c.B)) / 3
			}
			// The focused lower pane is not veiled; the resting upper one is.
			activeMid := brightness(int(bottomMid.X), int(bottomMid.Y))
			restMid := brightness(int(topMid.X), int(topMid.Y))
			if activeMid <= restMid {
				t.Fatalf("focused pane interior %d is not brighter than resting pane %d", activeMid, restMid)
			}

			// The focused pane's lit rim: the brightest pixel across its top
			// lip must beat the resting pane's hairline.
			rimMax := func(top float32) int {
				best := 0
				for y := int(top) - 1; y <= int(top)+6; y++ {
					if y < 0 || y >= 820 {
						continue
					}
					if v := brightness(int(x), y); v > best {
						best = v
					}
				}
				return best
			}
			activeRim := rimMax(bottomY)
			restRim := rimMax(topY)
			if activeRim <= restRim+4 {
				t.Fatalf("focused rim %d does not read above resting rim %d", activeRim, restRim)
			}
			// The side rim is dimmer than the lit top lip: the light is a
			// gradient around the glass, not one flat outline.
			side := 0
			for px := int(b.X); px <= int(b.X)+4; px++ {
				if v := brightness(px, int(bottomY+paneH*.4)); v > side {
					side = v
				}
			}
			if side >= activeRim {
				t.Fatalf("focused side rim %d is as bright as the top lip %d: the rim is flat", side, activeRim)
			}

			// Hovering the resting half brings it partway up without changing
			// which pane holds the keyboard.
			tt.MoveTo(topMid)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			image = tt.Image()
			hovered := brightness(int(topMid.X), int(topMid.Y))
			if hovered <= restMid+1 {
				t.Fatalf("hovered pane did not come forward: %d -> %d", restMid, hovered)
			}
			if hovered >= activeMid {
				t.Fatalf("hovered pane %d equals the focused pane %d: hover is not a preview", hovered, activeMid)
			}
			if a.term == nil || a.term.key.ID != "w1:p2" {
				t.Fatalf("hover moved focus to %+v", a.term)
			}
			tt.MoveTo(ui.Point{X: 10, Y: 10})
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			image = tt.Image()
			if got := brightness(int(topMid.X), int(topMid.Y)); got > restMid+2 {
				t.Fatalf("hovered pane stayed lit after the pointer left: %d vs %d", got, restMid)
			}

			// Clicking moves the light to the upper pane and veils the old one.
			tt.ClickAt(topMid)
			a.drainPending()
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if a.term == nil || a.term.key.ID != "w1:p1" {
				t.Fatalf("clicking the upper pane focused %+v", a.term)
			}
			image = tt.Image()
			if got := brightness(int(topMid.X), int(topMid.Y)); got <= brightness(int(bottomMid.X), int(bottomMid.Y)) {
				t.Fatalf("after clicking, old focus is not veiled: top %d, bottom %d", got, brightness(int(bottomMid.X), int(bottomMid.Y)))
			}
		})
	}
}

// The resting/focused glass values are separate facts: the accent bloom is a
// shadow, not the border, and the rim light is strongest at the top.
func TestPaneFocusGlassTokens(t *testing.T) {
	for _, p := range []Palette{Dark(), Light()} {
		if p.paneFocusVeil(1).A != 0 {
			t.Errorf("focused pane still veiled: %+v", p.paneFocusVeil(1))
		}
		if p.paneFocusVeil(0).A == 0 {
			t.Error("resting pane has no veil")
		}
		if p.paneFocusVeil(paneHoverFocus).A >= p.paneFocusVeil(0).A {
			t.Error("hover does not clear any of the veil")
		}
		if len(p.paneFocusShadow(true, false)) == 0 {
			t.Error("focused pane casts no shadow")
		}
		if len(p.paneFocusShadow(false, false)) != 0 {
			t.Error("resting pane casts a shadow")
		}
		rim := p.paneFocusRim(1)
		if len(rim.Stops) < 3 {
			t.Fatalf("rim has %d stops, want a gradient", len(rim.Stops))
		}
		top, bottom := rim.Stops[0].Color, rim.Stops[len(rim.Stops)-1].Color
		if top.A <= bottom.A {
			t.Errorf("top lip alpha %d not brighter than bottom %d", top.A, bottom.A)
		}
		if bottom.B <= bottom.R {
			t.Errorf("bottom lip has no accent cool tint: %+v", bottom)
		}
	}
}
