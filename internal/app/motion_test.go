package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Motion's contract, as a test.
//
// Two speeds and one boundary. State changes animate colour and nothing else,
// at MotionDuration. A surface that floats — a dialog, the palette — also
// scales by OverlayScale as it arrives, because a panel that only fades reads
// as a photograph being developed rather than as a thing laid on the window.
// Everything in the flow — rows, text, the toolbar — moves nothing: text that
// slides or grows is a web page imitating a desktop app.
//
// The reduce-motion rule has a trap worth stating once. MyGo reads a zero
// Duration as "the default 200 ms" and a negative one as "no transition", so a
// system asking for less motion must be answered with a negative number. A zero
// would turn animation on for exactly the people who turned it off.

// TestMotionIsColourOnlyForThingsInTheFlow: a state change animates colours and
// ignores geometry, and the overlay's one exception is a scale of two percent
// that only a floating surface takes.
func TestMotionIsColourOnlyForThingsInTheFlow(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	tt := ui.NewTester(func(c *ui.Context) {
		// Build the view so c has the frame's preferences, then make the two
		// transitions the interface makes.
		a.View(c)
		hover := colourTransition(c)
		if !hover.Colors {
			t.Error("colourTransition does not animate colours")
		}
		if hover.Position || hover.Size || hover.Width || hover.Height || hover.Shadows {
			t.Errorf("colourTransition animates geometry: %+v", hover)
		}

		dialog := overlayTransition(c)
		if !dialog.Colors {
			t.Error("overlayTransition does not animate colours")
		}
		if dialog.Position || dialog.Size || dialog.Width || dialog.Height {
			t.Errorf("overlayTransition animates the panel's box: %+v", dialog)
		}
		// A dialog fades in and scales by OverlayScale, and comes from nowhere
		// else: no offset, no collapse. The scale is the only geometric thing
		// any surface in this window does, and it is bounded so it cannot grow
		// into a bounce.
		if dialog.Enter == nil {
			t.Error("overlayTransition has no Enter; the dialog would pop")
		} else {
			if dialog.Enter.Y != 0 || dialog.Enter.X != 0 || dialog.Enter.Collapse {
				t.Errorf("overlayTransition's Enter moves or collapses the dialog: %+v", dialog.Enter)
			}
			want := 1 - OverlayScale
			if dialog.Enter.Scale != want {
				t.Errorf("overlayTransition's Enter scale = %g, want %g", dialog.Enter.Scale, want)
			}
		}
		if OverlayScale <= 0 || OverlayScale > 0.05 {
			t.Errorf("OverlayScale = %g, want a hair: more than 0 and no more than 5%%", OverlayScale)
		}
	}, 1240, 820)
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
}

// TestMotionDurations: 120 ms for state, 180 for a surface arriving, and the
// disclosure the shortest of the three.
//
// MotionDuration used to be 200 and the quick one shorter than it. At 200 a row
// was still arriving after the cursor had moved on, and a list of them read as
// sluggish rather than as calm. The numbers are asserted rather than bounded
// because each one was chosen against a specific complaint, and a quiet drift
// back to 200 is exactly what this gate exists to stop.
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

// TestReduceMotionTurnsTransitionsOff is the preference applied: with less
// motion asked for, both transitions become instant — and instant means a
// negative duration, not zero, because zero is MyGo's default 200 ms.
func TestReduceMotionTurnsTransitionsOff(t *testing.T) {
	reduce := ui.Preferences{ReduceMotion: true}
	for _, c := range []struct {
		name string
		got  time.Duration
	}{
		{"MotionDuration", motionFor(reduce, MotionDuration)},
		{"MotionQuick", motionFor(reduce, MotionQuick)},
		{"MotionOverlay", motionFor(reduce, MotionOverlay)},
	} {
		if c.got >= 0 {
			t.Errorf("%s under Reduce Motion = %v, want negative (MyGo reads 0 as its default 200ms)", c.name, c.got)
		}
	}

	// And with the preference off, the durations are the tokens unchanged.
	for _, c := range []struct {
		name string
		got  time.Duration
		want time.Duration
	}{
		{"MotionDuration", motionFor(ui.Preferences{}, MotionDuration), MotionDuration},
		{"MotionQuick", motionFor(ui.Preferences{}, MotionQuick), MotionQuick},
		{"MotionOverlay", motionFor(ui.Preferences{}, MotionOverlay), MotionOverlay},
	} {
		if c.got != c.want {
			t.Errorf("%s with motion allowed = %v, want %v", c.name, c.got, c.want)
		}
	}
}

// TestHoverTransitionReachesTheRow: the session row's colour really is animated,
// not merely animated in a helper. The row is found through its accessible name.
func TestHoverTransitionReachesTheRow(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	rows := r12Rows(tt)
	if len(rows) == 0 {
		t.Fatal("no session rows to hover")
	}

	// Hover the first row and step the clock forward. A row with a colour
	// transition reaches its hover colour over the duration; the assertion is
	// that the frame changes at all between hover and settle, which only an
	// animated colour can do.
	before := cloneImage(tt.Image())
	tt.Move(rows[0].X+rows[0].W/2, rows[0].Y+rows[0].H/2)
	tt.Frame()
	mid := cloneImage(tt.Image())
	tt.Advance(MotionDuration * 2)
	tt.Frame()
	settled := cloneImage(tt.Image())

	// The hover colour applies: the row is a different colour once settled.
	if changedRatio(before, settled, 4) == 0 {
		t.Fatal("hovering a session row changed nothing; the hover colour never applied")
	}
	// And it is animated rather than switched: the frame right after the pointer
	// arrives is not yet the settled colour. This is the difference between a
	// transition and a repaint, which is the whole point of the task.
	if changedRatio(mid, settled, 4) == 0 {
		t.Error("the hover colour arrived in one frame; the row has no working transition")
	}
}

// The overlay's scale is real on screen, not just in the struct.
//
// It is not a Transition's Enter, and that is why this gate exists. An Enter
// only fires when an element appears inside a parent the frame before showed;
// a dialog is built from nothing — overlay, backdrop and panel in one frame —
// so the Enter never ran and every dialog in this window popped in at full
// size with no transition at all. The panel comes in from a Pose instead, and
// this reads the pose: the panel's box on the frame it appears is smaller than
// its box once it has settled, by about OverlayScale.
func TestOverlayScalesAsItArrives(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.openPalette()
	tt.Frame()
	first, ok := tt.Access(S("palette.title"))
	if !ok || first.Bounds.W <= 0 {
		t.Fatal("the palette did not open")
	}
	tt.Advance(MotionOverlay * 3)
	tt.Frame()
	settled, ok := tt.Access(S("palette.title"))
	if !ok || settled.Bounds.W <= 0 {
		t.Fatal("the palette closed while settling")
	}
	if first.Bounds.W >= settled.Bounds.W {
		t.Errorf("the palette is %g wide on its first frame and %g once settled: it appeared at full size, so it has no arrival",
			first.Bounds.W, settled.Bounds.W)
	}
	// And it is a hair, not a zoom: the panel must not come in visibly small.
	if ratio := first.Bounds.W / settled.Bounds.W; ratio < 1-3*OverlayScale {
		t.Errorf("the palette starts at %.3f of its width, want no less than %.3f: that is a zoom, not a settle",
			ratio, 1-3*OverlayScale)
	}
}
