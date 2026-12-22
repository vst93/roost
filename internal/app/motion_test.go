package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"testing"
	"time"
)

func TestMotionIsColourOnlyForThingsInTheFlow(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(func() {
		a.View()
		hover := colourTransition()
		if !hover.Colors {
			t.Error("colourTransition does not animate colours")
		}
		if hover.Position || hover.Size || hover.Width || hover.Height || hover.Shadow {
			t.Errorf("colourTransition animates geometry: %+v", hover)
		}
		if OverlayScale <= 0 || OverlayScale > 0.05 {
			t.Errorf("OverlayScale = %g, want a hair: more than 0 and no more than 5%%", OverlayScale)
		}
	}, 1240, 820)
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
}

func TestMotionDurations(t *testing.T) {
	if MotionDuration != 120*time.Millisecond {
		t.Errorf("MotionDuration = %v, want 120ms: a row that answers the pointer must arrive while the pointer is still there", MotionDuration)
	}
	if MotionOverlay != 180*time.Millisecond {
		t.Errorf("MotionOverlay = %v, want 180ms: a surface laid on the window may take longer than a row, but not much", MotionOverlay)
	}
	if MotionQuick >= MotionDuration {
		t.Errorf("MotionQuick = %v, want shorter than MotionDuration = %v", MotionQuick, MotionDuration)
	}
}

func TestReduceMotionTurnsTransitionsOff(t *testing.T) {
	reduce := ui.Preferences{ReduceMotion: true}
	for _, c := range // Motion's contract, as a test.
	//
	// Two speeds and one boundary. State changes animate colour and nothing else,
	// at MotionDuration. A surface that floats — a dialog, the palette — also
	// scales by OverlayScale as it arrives, because a panel that only fades reads
	// as a photograph being developed rather than as a thing laid on the window.
	// Everything in the flow — rows, text, the toolbar — moves nothing: text that
	// slides or grows is a web page imitating a desktop app.
	//
	// The reduce-motion rule has a trap worth stating once, and a second one that
	// cost a shipped crash. A Transition reads a negative Duration as "no
	// transition", and MyGo reads a zero one as its 200 ms default — so for a
	// Transition, less motion means negative, never zero. An Animation is the other
	// way round: `AnimatePose` panics on a negative Duration, and a zero one is a
	// spring, which is motion. The two are not interchangeable, which is what
	// TestDialogsOpenUnderReduceMotion exists to keep true.
	// TestMotionIsColourOnlyForThingsInTheFlow: a state change animates colours and
	// ignores geometry, and the overlay's one exception is a scale of two percent
	// that only a floating surface takes.
	// Build the view so c has the frame's preferences, then make the two
	// transitions the interface makes.
	// The overlay is not a Transition at all: it is a Pose, because an
	// Enter never fires for a dialog (see overlaySurface). The bound on its
	// scale is asserted here, where it is a token, and the pose itself is
	// measured on screen by TestOverlayScalesAsItArrives.
	// TestMotionDurations: 120 ms for state, 180 for a surface arriving, and the
	// disclosure the shortest of the three.
	//
	// MotionDuration used to be 200 and the quick one shorter than it. At 200 a row
	// was still arriving after the cursor had moved on, and a list of them read as
	// sluggish rather than as calm. The numbers are asserted rather than bounded
	// because each one was chosen against a specific complaint, and a quiet drift
	// back to 200 is exactly what this gate exists to stop.
	// TestReduceMotionTurnsTransitionsOff is the preference applied: with less
	// motion asked for, both transitions become instant — and instant means a
	// negative duration, not zero, because zero is MyGo's default 200 ms.
	// And with the preference off, the durations are the tokens unchanged.
	// TestHoverTransitionReachesTheRow: the session row's colour really is animated,
	// not merely animated in a helper. The row is found through its accessible name.
	// Hover the first row and step the clock forward. A row with a colour
	// transition reaches its hover colour over the duration; the assertion is
	// that the frame changes at all between hover and settle, which only an
	// animated colour can do.
	// The hover colour applies: the row is a different colour once settled.
	// And it is animated rather than switched: the frame right after the pointer
	// arrives is not yet the settled colour. This is the difference between a
	// transition and a repaint, which is the whole point of the task.
	// The overlay's scale is real on screen, not just in the struct.
	//
	// It is not a Transition's Enter, and that is why this gate exists. An Enter
	// only fires when an element appears inside a parent the frame before showed;
	// a dialog is built from nothing — overlay, backdrop and panel in one frame —
	// so the Enter never ran and every dialog in this window popped in at full
	// size with no transition at all. The panel comes in from a Pose instead, and
	// this reads the pose: the panel's box on the frame it appears is smaller than
	// its box once it has settled, by about OverlayScale.
	// And it is a hair, not a zoom: the panel must not come in visibly small.
	// Every dialog opens under Reduce Motion without taking the window down.
	//
	// This is the gate for a crash that shipped. `motion()` returns a negative
	// duration for less motion — a Transition's convention — and the dialog's
	// arrival was handed that number straight into `AnimatePose`, which panics on
	// it. With Reduce Motion on, the first dialog a person opened killed the
	// window, and nothing caught it: `TestReduceMotionTurnsTransitionsOff` only
	// calls `motionFor` in isolation, and the one Reduce Motion screenshot has no
	// dialog on screen, so `overlaySurface` never ran on that path at all.
	//
	// A gate has to open the thing. This opens every dialog the app has, in both
	// preference states, and a panic is the failure.
	// Each dialog in its own window: one of them may legitimately
	// take over the frame, and the next must start from the chat.
	// And with the setting flipped while it is already up.
	[]struct {
		name string
		got  time.Duration
	}{{"MotionDuration", motionFor(reduce, MotionDuration)}, {"MotionQuick", motionFor(reduce, MotionQuick)}, {"MotionOverlay", motionFor(reduce, MotionOverlay)}} {
		if c.got >= 0 {
			t.Errorf("%s under Reduce Motion = %v, want negative (MyGo reads 0 as its default 200ms)", c.name, c.got)
		}
	}
	for _, c := range []struct {
		name string
		got  time.Duration
		want time.Duration
	}{{"MotionDuration", motionFor(ui.Preferences{}, MotionDuration), MotionDuration}, {"MotionQuick", motionFor(ui.Preferences{}, MotionQuick), MotionQuick}, {"MotionOverlay", motionFor(ui.Preferences{}, MotionOverlay), MotionOverlay}} {
		if c.got != c.want {
			t.Errorf("%s with motion allowed = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestHoverTransitionReachesTheRow(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	rows := r12Rows(tt)
	if len(rows) == 0 {
		t.Fatal("no session rows to hover")
	}
	before := cloneImage(tt.Image())
	tt.MoveTo(ui.Point{X: rows[0].X + rows[0].W/2, Y: rows[0].Y + rows[0].H/2})
	tt.Frame()
	mid := cloneImage(tt.Image())
	tt.Advance(MotionDuration * 2)
	tt.Frame()
	settled := cloneImage(tt.Image())
	if changedRatio(before, settled, 4) == 0 {
		t.Fatal("hovering a session row changed nothing; the hover colour never applied")
	}
	if changedRatio(mid, settled, 4) == 0 {
		t.Error("the hover colour arrived in one frame; the row has no working transition")
	}
}

func TestOverlayScalesAsItArrives(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.openNewChat()
	tt.Frame()
	first, ok := tt.AccessNamed(S("new.title"))
	if !ok || first.Bounds.W <= 0 {
		t.Fatal("the new chat dialog did not open")
	}
	tt.Advance(MotionOverlay * 3)
	tt.Frame()
	settled, ok := tt.AccessNamed(S("new.title"))
	if !ok || settled.Bounds.W <= 0 {
		t.Fatal("the new chat dialog closed while settling")
	}
	if first.Bounds.W >= settled.Bounds.W {
		t.Errorf("the dialog is %g wide on its first frame and %g once settled: it appeared at full size, so it has no arrival", first.Bounds.W, settled.Bounds.W)
	}
	if ratio := first.Bounds.W / settled.Bounds.W; ratio < 1-3*OverlayScale {
		t.Errorf("the dialog starts at %.3f of its width, want no less than %.3f: that is a zoom, not a settle", ratio, 1-3*OverlayScale)
	}
}

func TestDialogsOpenUnderReduceMotion(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduce=%v", reduce), func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.open(a.groups()[0].Rows[0].Session.Key())
			waitLoad(t, a)
			open := map[string]func(){"shortcut guide": a.openShortcutHelp, "new chat": a.openNewChat, "requests": a.openRequests, "queues": a.openQueues, "drafts": a.openDrafts, "local title": func() {
				a.openLocalTitle(a.selected.Get())
			}}
			for name, fn := range open {
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Fatalf("%s: opening it under Reduce Motion %v panicked: %v", name, reduce, r)
						}
					}()
					tt := ui.NewTester(a.View, 1240, 820)
					tt.SetPreferences(ui.Preferences{ReduceMotion: reduce})
					tt.Frame()
					fn()
					tt.Frame()
					tt.Advance(MotionOverlay * 2)
					tt.Frame()
					tt.SetPreferences(ui.Preferences{ReduceMotion: !reduce})
					tt.Frame()
					tt.Advance(MotionOverlay * 2)
					tt.Frame()
				}()
			}
		})
	}
}

// Running and waiting sessions breathe in the header too, with the same
// continuous language as the sidebar LED matrix; steady states stay still.
func TestHeaderStatusPulsePeriods(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	for _, c := range []struct {
		status core.Status
		want   time.Duration
	}{
		{core.StatusWorking, 1300 * time.Millisecond},
		{core.StatusBlocked, 2100 * time.Millisecond},
		{core.StatusIdle, 0},
		{core.StatusDone, 0},
	} {
		if got := a.headerStatusPulse(core.Session{Source: "demo", ID: "s1", Status: c.status}); got != c.want {
			t.Errorf("%s pulse = %v, want %v", c.status, got, c.want)
		}
	}
	// The dot changes its light over a cycle while it breathes, and rests
	// under Reduce Motion.
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Background(style.RGB(0, 0, 0)), style.Width(20), style.Height(20)).Children(func() {
			a.statusDot(a.pal.Working, 16, "", 1300*time.Millisecond)
		})
	}, 40, 40)
	tt.Frame()
	first := cloneImage(tt.Image())
	tt.Advance(650 * time.Millisecond)
	tt.Frame()
	if changedRatio(first, tt.Image(), 2) == 0 {
		t.Error("a breathing status dot did not change over its cycle")
	}
	tt.SetReduceMotion(true)
	tt.Frame()
	still := cloneImage(tt.Image())
	tt.Advance(650 * time.Millisecond)
	tt.Frame()
	if changedRatio(still, tt.Image(), 2) != 0 {
		t.Error("a breathing status dot moved under Reduce Motion")
	}
}

// A toast rises and fades in, then settles; under Reduce Motion it appears
// at once.
func TestToastAnimatesIn(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.toast("hello-motion")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("a new toast appeared without its arrival transition")
	}
	first := cloneImage(tt.Image())
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the toast arrival never settled")
	}
	if changedRatio(first, tt.Image(), 4) == 0 {
		t.Fatal("the toast looked identical on arrival and at rest")
	}
	r := newTest(t)
	waitSessions(t, r)
	reduced := ui.NewTester(r.View, 1240, 820)
	reduced.SetPreferences(ui.Preferences{ReduceMotion: true})
	reduced.Frame()
	r.toast("hello-reduced")
	reduced.Frame()
	if reduced.Animating() {
		t.Fatal("a toast animated under Reduce Motion")
	}
}

// Moving between settings pages cross-fades the new page inside the same
// workspace instead of replacing its contents between two frames. Reduce
// Motion swaps the page at once without starting at zero opacity.
func TestSettingsPageSwitchCrossFades(t *testing.T) {
	for _, phone := range []bool{false, true} {
		for _, reduce := range []bool{false, true} {
			name := "desktop"
			if phone {
				name = "phone"
			}
			if reduce {
				name += "-reduce"
			}
			t.Run(name, func(t *testing.T) {
				var a *App
				w, h := float32(1240), float32(820)
				if phone {
					a = phoneApp(t, "ios")
					w, h = 390, 844
				} else {
					a = newTest(t)
					waitSessions(t, a)
				}
				tt := ui.NewTester(a.View, w, h)
				a.openSettings()
				if reduce {
					tt.SetPreferences(ui.Preferences{ReduceMotion: true})
				}
				tt.Frame()
				for i := 0; i < 20 && tt.Animating(); i++ {
					tt.Advance(MotionOverlay)
					tt.Frame()
				}
				a.showPreferences(settingsTerminalPage)
				tt.Frame()
				if !tt.HasText(S("settings.terminalFontSize")) {
					t.Fatalf("terminal settings page did not appear: %v", tt.Texts())
				}
				if reduce && tt.Animating() {
					t.Fatal("the page still animated under Reduce Motion")
				}
				if !reduce && !tt.Animating() {
					t.Fatal("switching settings pages skipped its transition")
				}
				tt.Advance(MotionQuick * 2)
				tt.Frame()
				if tt.Animating() {
					t.Fatal("the settings page transition never settled")
				}
			})
		}
	}
}

// A panel that opens beside its anchor scales and fades in, then settles;
// Reduce Motion opens it in place without a moving frame.
func TestAnchorPanelsEnterAndRespectReduceMotion(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for i := 0; i < 20 && tt.Animating(); i++ {
		tt.Advance(MotionOverlay)
		tt.Frame()
	}
	tt.Click(S("sidebar.filtersLabel"))
	tt.Frame()
	if !tt.HasText(S("sidebar.filtersShort")) {
		t.Fatalf("the filter panel did not open: %v", tt.Texts())
	}
	if !tt.Animating() {
		t.Fatal("the filter panel skipped its opening transition")
	}
	tt.Advance(MotionQuick * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the filter panel opening never settled")
	}
	tt.Click(S("sidebar.filtersLabel"))
	tt.Frame()
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Click(S("sidebar.filtersLabel"))
	tt.Frame()
	if !tt.HasText(S("sidebar.filtersShort")) {
		t.Fatal("the filter panel is missing under Reduce Motion")
	}
	if tt.Animating() {
		t.Fatal("the filter panel animated under Reduce Motion")
	}
}

// Expanding a tool or thinking row fades its body in; folding it again lets
// the body fade out instead of vanishing between frames.
func TestDisclosureBodiesFadeInAndOut(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		name := "motion"
		if reduce {
			name = "reduce"
		}
		t.Run(name, func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.hasSel.Set(true)
			a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
			a.folded = map[string]bool{}
			ev := core.Event{ID: "e1", Kind: core.EventThinking, Text: "unique body line"}
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(a.theme)
				ui.Dynamic(func() {
					a.rev.Get()
					a.foldedRow(ev, 600)
				})
			}, 720, 800)
			if reduce {
				tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			}
			tt.Frame()
			if tt.HasText("unique body line") {
				t.Fatal("a closed disclosure drew its body")
			}
			a.folded["e1"] = true
			a.rev.Set(a.rev.Peek() + 1)
			tt.Frame()
			if !tt.HasText("unique body line") {
				t.Fatal("opening the disclosure drew no body")
			}
			if reduce && tt.Animating() {
				t.Fatal("opening the disclosure animated under Reduce Motion")
			}
			if !reduce && !tt.Animating() {
				t.Fatal("opening the disclosure skipped its entry")
			}
			tt.Advance(MotionQuick * 2)
			tt.Frame()
			a.folded["e1"] = false
			a.rev.Set(a.rev.Peek() + 1)
			tt.Frame()
			if reduce && tt.Animating() {
				t.Fatal("folding the disclosure animated under Reduce Motion")
			}
			if !reduce && !tt.Animating() {
				t.Fatal("folding the disclosure skipped its exit")
			}
			tt.Advance(MotionQuick * 2)
			tt.Frame()
			if tt.Animating() {
				t.Fatal("the disclosure exit never settled")
			}
			if tt.HasText("unique body line") {
				t.Fatal("the folded body stayed in the tree")
			}
		})
	}
}

// The settings navigation stays mounted while pages change, so its selected
// background and ink cross-fade to the new destination instead of snapping.
func TestSettingsNavigationSelectionCrossFades(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.settingsPage = settingsAppearancePage
	tt := ui.NewTester(func() {
		ui.DynamicOn(func() string { return "settings-nav" }, func(_ string) {
			ui.Column().Children(func() {
				a.settingsNavButton("Terminal", "terminal", func() bool { return a.settingsPage == settingsTerminalPage })
			})
		})
	}, 300, 120)
	tt.Frame()
	a.settingsPage = settingsTerminalPage
	a.rev.Set(a.rev.Peek() + 1)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("the selected settings destination changed without a transition")
	}
	tt.Advance(MotionDuration * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the settings selection transition never settled")
	}
	btn, ok := tt.AccessByRole(ui.RoleButton, "Terminal")
	if !ok {
		t.Fatal("the settings navigation button disappeared")
	}
	if !btn.Selected {
		t.Error("the new settings destination is not marked selected")
	}
}
