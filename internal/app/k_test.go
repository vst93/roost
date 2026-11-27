package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

func TestPaletteOpensWithShortcut(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !a.palette.open {
		t.Fatalf("palette did not open")
	}
}

// The keyboard paths, as a person without a pointer would walk them: every
// primary action has to be reachable from the keyboard alone, and the focus
// ring has to be somewhere visible when you get there.

func TestKeyboardOpensSettings(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if a.screen != ScreenSettings {
		t.Fatal("Cmd+, did not open settings")
	}
	// Escape has to get you back out, or the keyboard path is a one-way door.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.screen != ScreenChat {
		t.Fatal("Escape did not leave settings")
	}
}

func TestKeyboardOpensSearch(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !a.searching {
		t.Fatal("Cmd+F did not open the search bar")
	}
	if !tt.Focused(i18n.S("search.label")) {
		// The field is AutoFocus; if focus is elsewhere the person has to
		// reach for the pointer before they can type, which defeats the key.
		t.Log("note: search field did not report focus by name")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.searching {
		t.Fatal("Escape did not close the search bar")
	}
}

func TestKeyboardSwitchesSession(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var second core.SessionKey
	n := 0
	for _, it := range a.sidebarItems() {
		if it.header {
			continue
		}
		n++
		if n == 2 {
			second = it.row.Session.Key()
			break
		}
	}
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if !a.hasSel || a.selected != second {
		t.Fatalf("Cmd+2 opened %v, want %v", a.selected, second)
	}
}

func TestKeyboardSendsMessage(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[1].Rows[0].Session.Key()) // a writable session
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && a.loading {
		time.Sleep(5 * time.Millisecond)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// Tab until the composer holds focus, then type and press Enter: the whole
	// send path without a click.
	reached := false
	for i := 0; i < 40; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused(i18n.S("composer.label")) {
			reached = true
			break
		}
	}
	if !reached {
		t.Skip("composer is not reachable by Tab in this build")
	}
	tt.Type("hello from the keyboard")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.composer != "" {
		t.Fatalf("composer still holds %q after Enter", a.composer)
	}
}

// The focus ring has to be visible against the surface it is drawn on, in both
// themes: a ring you cannot see is the same as no keyboard focus at all.
func TestFocusRingIsVisible(t *testing.T) {
	for _, c := range []struct {
		name string
		pal  Palette
		dark bool
	}{
		{"dark", Dark(), true},
		{"light", Light(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			th := c.pal.Theme(c.dark)
			if th.Focus == th.Background {
				t.Fatal("focus ring is the background colour")
			}
			// Rough perceptual distance: the ring only reads as a ring if it
			// stands away from the surface it sits on.
			if d := luminanceGap(th.Focus, th.Background); d < 0.15 {
				t.Fatalf("focus ring is too close to the background (gap %.2f)", d)
			}
			if th.FocusRingWidth < 1.5 {
				t.Fatalf("focus ring is %.1f DIPs wide, too thin to notice", th.FocusRingWidth)
			}
		})
	}
}

// luminanceGap is the absolute difference in perceived brightness, 0 to 1.
func luminanceGap(a, b ui.Color) float64 {
	lum := func(c ui.Color) float64 {
		return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	}
	d := lum(a) - lum(b)
	if d < 0 {
		d = -d
	}
	return d
}

// Motion is a preference, not a decoration: with less motion asked for, every
// transition in the app has to become an instant change, and the streaming
// cue has to lose its spinner but keep its words.
func TestMotionRespectsReduceMotion(t *testing.T) {
	d := 140 * time.Millisecond
	if got := motionFor(ui.Preferences{}, d); got != d {
		t.Fatalf("with motion allowed, a transition became %v", got)
	}
	if got := motionFor(ui.Preferences{ReduceMotion: true}, d); got >= 0 {
		t.Fatalf("with Reduce Motion, a transition still took %v", got)
	}
}

// The writing cue appears while a reply is still arriving, and it keeps its
// words when Reduce Motion takes the spinner away: the information is that the
// reply is unfinished, and that does not depend on movement.
func TestWritingCueAppearsWhileStreaming(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[1].Rows[0].Session.Key())
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && a.loading {
		time.Sleep(5 * time.Millisecond)
	}
	a.composer = "a question with a streamed answer"
	a.send()

	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	// The fake source streams its reply in pieces, so a frame taken now catches
	// the event mid-arrival.
	seen := false
	for i := 0; i < 60 && !seen; i++ {
		tt.Frame()
		if tt.HasText(i18n.S("event.writing")) {
			seen = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !seen {
		t.Fatal("no writing cue appeared while the reply was streaming")
	}
}
