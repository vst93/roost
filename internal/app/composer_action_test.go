package app

import (
	"image"
	"os"
	"path/filepath"
	"strings"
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
		if idle.arrow < .99 || stop.arrow > .01 {
			t.Errorf("Send/Stop glyph shape is wrong: idle arrow=%.2f stop arrow=%.2f", idle.arrow, stop.arrow)
		}
		if idle.glyph.A == 0 || disabled.glyph.A == 0 || disabled.glyph.A >= idle.glyph.A {
			t.Errorf("disabled Send hides its glyph or is louder than enabled: idle=%+v disabled=%+v", idle.glyph, disabled.glyph)
		}
		if idle.hint == 0 || idle.cadence == 0 || disabled.hint != 0 || disabled.cadence != 0 {
			t.Errorf("glyph guidance motion is wrong: idle hint=%.2f cadence=%.2f disabled hint=%.2f cadence=%.2f",
				idle.hint, idle.cadence, disabled.hint, disabled.cadence)
		}
		if stop.glyph.A == 0 || diff(stop.glyph.R, stop.glyph.B) > 16 || diff(stop.glyph.G, stop.glyph.B) > 16 {
			t.Errorf("Stop glyph is not neutral stone ink: %+v", stop.glyph)
		}
		if stop.hint == 0 || stop.cadence == 0 || busy.hint == 0 || busy.cadence == 0 {
			t.Errorf("Stop/busy glyph has no motion hint: stop=%+v busy=%+v", stop, busy)
		}
		if stopping.glyph.A >= stop.glyph.A {
			t.Errorf("Stopping glyph is not quieter than Stop: stopping=%+v stop=%+v", stopping.glyph, stop.glyph)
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

// A running turn only shows Stop while the editor is empty. Once the person
// writes a follow-up (or attaches something), the same action button becomes
// Send and queues the message instead of ending the turn behind their back.
func TestRunningTurnWithDraftSendsToQueueInsteadOfStop(t *testing.T) {
	a, k, src := r32App(t)
	t.Cleanup(func() { a.client.Close() })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); !ok {
		t.Fatalf("an empty running turn has no Stop: %v", tt.Texts())
	}

	// Whitespace is not a message: Stop stays available.
	a.composer.Set("   ")
	a.refresh()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); !ok {
		t.Fatalf("whitespace hid Stop: %v", tt.Texts())
	}

	a.composer.Set("follow-up")
	a.refresh()
	tt.Frame()
	send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok || send.Disabled {
		t.Fatalf("a running turn with a draft has no enabled Send: %+v (%v)", send, tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("a drafted follow-up still offered Stop at the action button")
	}
	if !strings.Contains(send.Description, S("composer.queueHint")) {
		t.Errorf("the queueing Send does not explain that delivery waits: %q", send.Description)
	}
	if err := tt.Click(S("composer.send")); err != nil {
		t.Fatalf("clicking queue Send: %v", err)
	}
	if got := a.queuedOf(k); len(got) != 1 || got[0].text != "follow-up" {
		t.Fatalf("the follow-up was not queued: %+v", got)
	}
	if a.composer.Get() != "" {
		t.Errorf("the editor kept %q after queueing", a.composer.Get())
	}
	if a.stopInFlight(k) || src.count() != 0 {
		t.Fatal("sending the follow-up interrupted the running turn")
	}

	// The send empties the editor, so the button becomes Stop again. A quick
	// second click is swallowed: a double click on Send must not stop the turn.
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); !ok {
		t.Fatalf("the emptied running composer did not return to Stop: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.stop")); err != nil {
		t.Fatalf("clicking Stop during the switch guard: %v", err)
	}
	tt.Frame()
	if a.stopInFlight(k) || src.count() != 0 {
		t.Fatal("the second click of a Send double click reached Stop")
	}

	// Once the guard has passed, a deliberate Stop works.
	time.Sleep(composerSwitchGuard + 25*time.Millisecond)
	if err := tt.Click(S("composer.stop")); err != nil {
		t.Fatalf("clicking Stop after the guard: %v", err)
	}
	waitForApp(t, a, func() bool { return a.stopInFlight(k) })
	if src.count() != 1 {
		t.Fatalf("the runtime was asked to stop %d time(s), want 1", src.count())
	}
	close(src.release)
	waitForApp(t, a, func() bool { return !a.stopInFlight(k) })
}

// In-flight sends and interrupts own the action button before any turn state:
// it stays a disabled Sending/Stopping indicator rather than turning into Stop
// over work that has not settled.
func TestComposerBusyStatesTakePriorityOverDraftAndStop(t *testing.T) {
	a, k, src := r32App(t)
	t.Cleanup(func() { a.client.Close() })
	tt := ui.NewTester(a.View, 1240, 820)
	a.composer.Set("draft")
	a.draining = map[core.SessionKey]bool{k: true}
	a.refresh()
	tt.Frame()
	sending, ok := tt.AccessByRole(ui.RoleButton, S("composer.sending"))
	if !ok || !sending.Disabled {
		t.Fatalf("a send in flight is not a disabled Sending action: %+v (%v)", sending, tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("Stop appeared over a send still in flight")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); ok {
		t.Fatal("Send appeared over a send still in flight")
	}
	delete(a.draining, k)
	a.refresh()
	tt.Frame()
	if send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); !ok || send.Disabled {
		t.Fatalf("Send did not return after the send settled: %+v", send)
	}

	// While a stop request is in flight the button stays Stopping even with a
	// draft, so there is never a second Stop to press.
	a.stopTurn()
	tt.Frame()
	stopping, ok := tt.AccessByRole(ui.RoleButton, S("composer.stopping"))
	if !ok || !stopping.Disabled {
		t.Fatalf("a pending stop is not a disabled Stopping action: %+v (%v)", stopping, tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("Stop stayed pressable while stopping")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); ok {
		t.Fatal("Send replaced the Stopping indicator")
	}
	// The keyboard submit path respects the same lock instead of queueing a
	// draft into a queue that the stop paused.
	a.send()
	if len(a.queuedOf(k)) != 0 || a.composer.Get() != "draft" {
		t.Fatal("a submit during an in-flight stop queued or cleared the draft")
	}
	close(src.release)
	waitForApp(t, a, func() bool { return !a.stopInFlight(k) })
}

// Attachments are content too: a running turn with only a file attached offers
// queueing Send, not Stop.
func TestRunningTurnWithAttachmentOffersQueueSend(t *testing.T) {
	a, k, _ := r32App(t)
	t.Cleanup(func() { a.client.Close() })
	file := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(file, []byte("# notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.addAttachmentPaths(k, []string{file})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok || send.Disabled {
		t.Fatalf("an attached follow-up has no enabled Send: %+v (%v)", send, tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("an attached follow-up still offered Stop")
	}
	if err := tt.Click(S("composer.send")); err != nil {
		t.Fatalf("clicking queue Send: %v", err)
	}
	if got := a.queuedOf(k); len(got) != 1 || len(got[0].attachments) != 1 {
		t.Fatalf("the attachment follow-up was not queued: %+v", got)
	}
}
