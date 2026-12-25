package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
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
		rest, focused := p.paneFocusRimColor(0), p.paneFocusRimColor(1)
		if focused.A <= rest.A {
			t.Errorf("focused rim alpha %d not above resting %d", focused.A, rest.A)
		}
		for _, sh := range p.paneFocusShadow(true, false) {
			if sh.Blur > 12 {
				t.Errorf("focused shadow blur %g, want a tight lift so the focus glide stays cheap", sh.Blur)
			}
		}
	}
	if paneFocusDuration >= MotionDuration {
		t.Errorf("pane focus duration %v is not quicker than MotionDuration %v", paneFocusDuration, MotionDuration)
	}
}

// A split screen shows the cursor only in the pane that holds the keyboard:
// the other pane keeps its terminal state but swaps in a no-op cursor painter,
// so its cursor neither draws nor schedules a blink. Selecting it swaps the
// real cursor back.
func TestUnselectedSplitPaneHidesItsTerminalCursor(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	p1 := a.terms[k]
	if p1 == nil || p1.native == nil || !p1.native.cursorAllowed {
		t.Fatalf("single terminal pane does not allow its cursor: %+v", p1)
	}
	ref, _ := a.client.Session(k)
	a.splitPane(ref, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt.Frame()
	tt.Frame()
	k2 := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	p1, p2 := a.terms[k], a.terms[k2]
	if p1 == nil || p1.native == nil || p2 == nil || p2.native == nil {
		t.Fatal("split panes do not have native terminals")
	}
	if p1.native.cursorAllowed {
		t.Fatal("unselected split pane allows and paints its cursor")
	}
	if !p2.native.cursorAllowed {
		t.Fatal("selected split pane hid its cursor")
	}
	a.focusTermPane(p1)
	tt.Frame()
	tt.Frame()
	if !p1.native.cursorAllowed {
		t.Fatal("selecting the first pane did not restore its cursor")
	}
	if p2.native.cursorAllowed {
		t.Fatal("old pane kept its cursor after focus moved")
	}
}

// The terminal page offers the split focus style, defaults to liquid glass,
// and saves the original line-border style when chosen.
func TestTerminalSettingsChooseSplitFocusStyle(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsTerminalPage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find(S("settings.splitPaneFocus")); !ok {
		t.Fatalf("the terminal page has no split focus choice: %v", tt.Texts())
	}
	glass, ok := tt.AccessByRole(ui.RoleRadio, S("settings.splitPaneGlass"))
	if !ok || !glass.Checked {
		t.Fatalf("liquid glass is not the selected default: %+v", glass)
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, S("settings.splitPaneBorder")); !ok {
		t.Fatalf("the line border option is missing: %v", tt.Texts())
	}
	if err := tt.Click(S("settings.splitPaneBorder")); err != nil {
		t.Fatalf("choose line border: %v", err)
	}
	tt.Frame()
	if got := a.settings.Get().SplitPaneFocus; got != store.SplitPaneFocusBorder {
		t.Fatalf("split focus setting = %q, want border", got)
	}
	if err := tt.Click(S("settings.splitPaneGlass")); err != nil {
		t.Fatalf("choose liquid glass: %v", err)
	}
	tt.Frame()
	if got := a.settings.Get().SplitPaneFocus; got != store.SplitPaneFocusGlass {
		t.Fatalf("split focus setting = %q, want glass", got)
	}
}

// A phone's split screen is a card deck with its own focus treatment, so the
// desktop split focus style choice is not shown there; the terminal settings
// that still apply to the phone terminal stay.
func TestPhoneTerminalSettingsOmitSplitFocusStyle(t *testing.T) {
	a := phoneSettingsPageFixture(t, settingsTerminalPage)
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	if _, ok := tt.Find(S("settings.splitPaneFocus")); ok {
		t.Fatal("phone Terminal offers the desktop-only split focus style choice")
	}
	for _, label := range []string{S("settings.terminalCursor"), S("settings.terminalFontSize"), S("settings.terminalPadding"), S("settings.terminalCopyOnSelect")} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("phone Terminal lost %q", label)
		}
	}
	tt.Close()
}

// The original line-border style stays flat: no veil on the resting half and
// no hover preview, only the accent/hairline outline changing with focus.
func TestSplitFocusLineBorderStyleStaysFlat(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.setSettings(func(s *store.Settings) {
		s.SplitPaneFocus = store.SplitPaneFocusBorder
	})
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
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	b := a.splitAreas["s1"].Bounds()
	paneH := (b.H - Space4) / 2
	x := b.X + b.W*.72
	topMid := ui.Point{X: x, Y: b.Y + paneH*.72}
	bottomMid := ui.Point{X: x, Y: b.Y + paneH + Space4 + paneH*.72}
	image := tt.Image()
	at := func(p ui.Point) int {
		c := image.RGBAAt(int(p.X), int(p.Y))
		return (int(c.R) + int(c.G) + int(c.B)) / 3
	}
	top, bottom := at(topMid), at(bottomMid)
	if top != bottom {
		t.Fatalf("line style veils a pane: top %d, bottom %d", top, bottom)
	}
	tt.MoveTo(topMid)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	image = tt.Image()
	if got := at(topMid); got != top {
		t.Fatalf("line style hovered the resting pane: %d -> %d", top, got)
	}
	tt.ClickAt(topMid)
	a.drainPending()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.term == nil || a.term.key.ID != "w1:p1" {
		t.Fatalf("clicking the upper pane focused %+v", a.term)
	}
	image = tt.Image()
	if got := at(topMid); got != top {
		t.Fatalf("line style changed the pane surface on focus: %d -> %d", top, got)
	}
	// Switching back to liquid glass takes effect without reopening the split.
	a.setSettings(func(s *store.Settings) {
		s.SplitPaneFocus = store.SplitPaneFocusGlass
	})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	image = tt.Image()
	if at(topMid) <= at(bottomMid) {
		t.Fatalf("switching back to glass did not veil the resting pane: top %d, bottom %d", at(topMid), at(bottomMid))
	}
}
