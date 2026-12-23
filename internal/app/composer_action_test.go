package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// Send and Stop are one button in one place: the turn's state changes what the
// glass marble does and how its liquid is coloured, not where it sits.
func TestSendAndStopShareOneActionButton(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	var key core.SessionKey
	for _, s := range a.client.Sessions() {
		if s.Status != core.StatusWorking && s.Pending == 0 {
			key = s.Key()
			break
		}
	}
	if key.ID == "" {
		t.Fatal("no quiet session in the fixture")
	}
	a.open(key)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("an idle session has no send action: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("an idle session also drew a stop action")
	}

	s, _ := a.client.Session(key)
	s.Status = core.StatusWorking
	a.client.Apply(core.Notice{Source: key.Source, Session: key.ID, SessionInfo: &s, Status: s.Status})
	tt.Frame()
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	stop, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop"))
	if !ok {
		t.Fatalf("a running turn has no stop action: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); ok {
		t.Fatal("a running turn drew send and stop at once")
	}
	if stop.Bounds != send.Bounds {
		t.Errorf("send and stop are in two places: send=%+v stop=%+v", send.Bounds, stop.Bounds)
	}
	// The stop state wears the destructive glass, not the send accent.
	img := tt.Image()
	px := img.RGBAAt(int(stop.Bounds.X+stop.Bounds.W/2), int(stop.Bounds.Y+3))
	if px.R <= px.B {
		t.Errorf("the stop action is not red-tinted: %v", px)
	}

	s.Status = core.StatusIdle
	a.client.Apply(core.Notice{Source: key.Source, Session: key.ID, SessionInfo: &s, Status: s.Status})
	tt.Frame()
	back, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("the action did not return to send: %v", tt.Texts())
	}
	if back.Bounds != send.Bounds {
		t.Errorf("send moved after a turn: before=%+v after=%+v", send.Bounds, back.Bounds)
	}
}

// The Send and Stop actions are tinted liquid glass, not flat discs: their
// glyphs stay readable on the material in both themes, and Stop keeps the
// danger colour in the ink and a light tint instead of painting a solid red
// circle.
func TestComposerActionGlassesKeepTheirGlyphContrast(t *testing.T) {
	over := func(fg, bg style.Color, alpha float32) style.Color {
		mix := func(a, b uint8) uint8 {
			return uint8(float32(a)*alpha + float32(b)*(1-alpha) + .5)
		}
		return style.RGB(mix(fg.R, bg.R), mix(fg.G, bg.G), mix(fg.B, bg.B))
	}
	for _, c := range []struct {
		name string
		pal  Palette
	}{{"dark", Dark()}, {"light", Light()}} {
		t.Run(c.name, func(t *testing.T) {
			composer := over(c.pal.composerGlass().tint, c.pal.conversationCanvas(), float32(c.pal.composerGlass().tint.A)/255)
			send := c.pal.primaryGlass()
			if !send.refract || send.tint.A >= 240 {
				t.Errorf("send glass is flat: %+v", send)
			}
			sendBG := over(send.tint, composer, float32(send.tint.A)/255)
			if r := focusContrastRatio(c.pal.OnAccent, sendBG); r < 4.5 {
				t.Errorf("send glyph contrast on glass %.2f, want >= 4.5", r)
			}
			stop := c.pal.stopGlass()
			if !stop.refract || stop.tint.A >= 128 {
				t.Errorf("stop glass is too solid: %+v", stop)
			}
			stopBG := over(stop.tint, composer, float32(stop.tint.A)/255)
			if r := focusContrastRatio(c.pal.stopInk(), stopBG); r < 3 {
				t.Errorf("stop glyph contrast on glass %.2f, want >= 3", r)
			}
			if c.pal.stopInk() != c.pal.Danger {
				t.Errorf("stop ink is %+v, want the danger token %+v", c.pal.stopInk(), c.pal.Danger)
			}
		})
	}
}

// The action button's liquid light keeps moving while it rests, and stops
// moving under Reduce Motion so the desktop's preference is honoured by the
// drawing as well as by transitions.
func TestComposerOrbLiquidMovesAndRestsUnderReduceMotion(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	var key core.SessionKey
	for _, s := range a.client.Sessions() {
		if s.Status != core.StatusWorking && s.Pending == 0 {
			key = s.Key()
			break
		}
	}
	if key.ID == "" {
		t.Fatal("no quiet session in the fixture")
	}
	a.open(key)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(S("composer.label")); err != nil {
		t.Fatal(err)
	}
	tt.Type("x")
	tt.Frame()
	tt.Advance(MotionOverlay)
	tt.Frame()
	send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("no send action for the orb: %v", tt.Texts())
	}
	moved := func(before, after *image.RGBA, r ui.Rect) int {
		n := 0
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				c1, c2 := before.RGBAAt(x, y), after.RGBAAt(x, y)
				d := abs(int(c1.R)-int(c2.R)) + abs(int(c1.G)-int(c2.G)) + abs(int(c1.B)-int(c2.B))
				if d > 12 {
					n++
				}
			}
		}
		return n
	}
	before := cloneImage(tt.Image())
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if moved(before, tt.Image(), send.Bounds) == 0 {
		t.Error("the liquid light in the action orb never moved")
	}

	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	still := cloneImage(tt.Image())
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if n := moved(still, tt.Image(), send.Bounds); n != 0 {
		t.Errorf("the orb moved %d pixels under Reduce Motion, want a still orb", n)
	}
}

// The liquid marble rests as quiet, translucent grey-white smoke, and once a
// turn runs its inner blocks shuffle through the palette while the swirl
// quickens. Every state stays translucent rather than becoming a solid disc.
func TestComposerOrbColoursAndMotionFollowState(t *testing.T) {
	check := func(pal Palette) {
		t.Helper()
		idle := pal.orbTone(composerActionSend, true, false, false)
		disabled := pal.orbTone(composerActionSend, false, false, false)
		busy := pal.orbTone(composerActionSend, false, true, false)
		stop := pal.orbTone(composerActionStop, true, false, false)
		stopping := pal.orbTone(composerActionStopping, false, false, true)
		if disabled.spin >= idle.spin || disabled.flow >= idle.flow {
			t.Errorf("disabled Send is not the slowest: disabled=%+v idle=%+v", disabled, idle)
		}
		if stop.spin <= idle.spin*2 || stop.flow <= idle.flow*1.5 {
			t.Errorf("a running turn does not quicken the orb: idle spin=%.3f flow=%.2f, stop spin=%.3f flow=%.2f",
				idle.spin, idle.flow, stop.spin, stop.flow)
		}
		if busy.spin <= idle.spin || stopping.spin < stop.spin || stopping.flow < stop.flow {
			t.Errorf("in-flight states do not speed up: idle=%+v busy=%+v stop=%+v stopping=%+v", idle, busy, stop, stopping)
		}
		for name, tone := range map[string]orbTone{"idle": idle, "busy": busy, "stop": stop} {
			seen := map[style.Color]bool{tone.base: true}
			for _, h := range tone.hues {
				seen[h] = true
			}
			if len(seen) < 4 {
				t.Errorf("%s orb has %d hues, want a multi-colour liquid", name, len(seen))
			}
		}
		diff := func(a, b uint8) int {
			if a > b {
				return int(a - b)
			}
			return int(b - a)
		}
		if diff(idle.base.R, idle.base.B) > 16 || diff(idle.base.G, idle.base.B) > 16 {
			t.Errorf("resting Send is not grey-white: %+v", idle.base)
		}
		if idle.shuffle != 0 || disabled.shuffle != 0 {
			t.Errorf("a resting orb should keep fixed hues: idle=%v disabled=%v", idle.shuffle, disabled.shuffle)
		}
		for name, tone := range map[string]orbTone{"busy": busy, "stop": stop, "stopping": stopping} {
			if tone.shuffle <= 0 {
				t.Errorf("%s orb does not shuffle its inner colours", name)
			}
			if tone.body > .22 || tone.edge > .24 || tone.dim > .16 {
				t.Errorf("%s orb is too solid: body=%.2f edge=%.2f dim=%.2f", name, tone.body, tone.edge, tone.dim)
			}
		}
		if idle.body > .30 || idle.edge > .34 || idle.dim > .20 {
			t.Errorf("the resting orb is not translucent enough: body=%.2f edge=%.2f dim=%.2f", idle.body, idle.edge, idle.dim)
		}
		if stop.base.R <= stop.base.B {
			t.Errorf("Stop is not a warm light hue: %+v", stop.base)
		}
		seenIdx := map[int]bool{}
		for slot := int64(0); slot < 6; slot++ {
			seenIdx[orbSparkIndex(0, slot, len(idle.sparks))] = true
		}
		if len(seenIdx) < 3 {
			t.Errorf("blob colour beats barely change: %v", seenIdx)
		}
	}
	t.Run("dark", func(t *testing.T) { check(Dark()) })
	t.Run("light", func(t *testing.T) { check(Light()) })
}

// Hovering the marble answers with more than a cursor: the orb lifts a
// little and its liquid lights up with the extra hover glow.
func TestComposerOrbHoverLightsAndLifts(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	var key core.SessionKey
	for _, s := range a.client.Sessions() {
		if s.Status != core.StatusWorking && s.Pending == 0 {
			key = s.Key()
			break
		}
	}
	if key.ID == "" {
		t.Fatal("no quiet session in the fixture")
	}
	a.open(key)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(S("composer.label")); err != nil {
		t.Fatal(err)
	}
	tt.Type("x")
	tt.Frame()
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	before, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("no send orb: %v", tt.Texts())
	}
	luma := func(b ui.Rect) float32 {
		img := tt.Image()
		cx, cy := b.X+b.W/2, b.Y+b.H/2
		r := min(b.W, b.H) / 2 * .78
		var sum, n float32
		for y := int(cy - r); y <= int(cy+r); y++ {
			for x := int(cx - r); x <= int(cx+r); x++ {
				dx, dy := float32(x)-cx, float32(y)-cy
				if dx*dx+dy*dy > r*r {
					continue
				}
				c := img.RGBAAt(x, y)
				sum += .299*float32(c.R) + .587*float32(c.G) + .114*float32(c.B)
				n++
			}
		}
		return sum / max(n, 1)
	}
	dim := luma(before.Bounds)
	tt.MoveTo(ui.Point{X: before.Bounds.X + before.Bounds.W/2, Y: before.Bounds.Y + before.Bounds.H/2})
	tt.Frame()
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	after, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		t.Fatalf("send orb vanished on hover: %v", tt.Texts())
	}
	if after.Bounds.W <= before.Bounds.W || after.Bounds.H <= before.Bounds.H {
		t.Errorf("the orb did not lift on hover: before=%+v after=%+v", before.Bounds, after.Bounds)
	}
	if lit := luma(after.Bounds); lit <= dim+1.5 {
		t.Errorf("hover added no light: mean luma %.1f -> %.1f", dim, lit)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
