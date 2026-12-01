package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Motion's contract, as a test.
//
// The reference allows one kind of animation — 200 ms ease-out on colour — and
// forbids the rest: no sliding, no scaling. That restraint is the point, so it
// is checked: a transition that moves a control fails here even though it looks
// fine in a screenshot.
//
// The reduce-motion rule has a trap worth stating once. MyGo reads a zero
// Duration as "the default 200 ms" and a negative one as "no transition", so a
// system asking for less motion must be answered with a negative number. A zero
// would turn animation on for exactly the people who turned it off.

// TestMotionIsColourOnly: both transitions animate colours and ignore geometry.
func TestMotionIsColourOnly(t *testing.T) {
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
			t.Errorf("overlayTransition animates geometry: %+v", dialog)
		}
		// A dialog fades in, and comes from nowhere else: a scale or an offset
		// is the web modal idiom the reference rules out.
		if dialog.Enter == nil {
			t.Error("overlayTransition has no Enter; the dialog would pop")
		} else if dialog.Enter.Y != 0 || dialog.Enter.Scale != 0 || dialog.Enter.Collapse {
			t.Errorf("overlayTransition's Enter moves or scales the dialog: %+v", dialog.Enter)
		}
	}, 1240, 820)
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
}

// TestMotionDurations: 200 ms for state, the shorter one for the disclosure.
func TestMotionDurations(t *testing.T) {
	if MotionDuration != 200*time.Millisecond {
		t.Errorf("MotionDuration = %v, want the reference's 200ms", MotionDuration)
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
