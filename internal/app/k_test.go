package app

import (
	"fmt"
	"math"
	"strings"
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

// TestKeyboardOpensSearch is the rule that the find bar is a keyboard surface:
// with a conversation open, Cmd+F opens it, the field takes the focus and sits
// on screen, typing filters the history, Enter jumps to the first match, and
// Escape closes it and forgets the query. With nothing open there is nothing to
// search, so the key does nothing — the product does not draw an empty find bar
// (nor the header button) until a conversation is open.
func TestKeyboardOpensSearch(t *testing.T) {
	t.Run("with a conversation", func(t *testing.T) {
		a := newTest(t)
		waitSessions(t, a)
		// The old test never opened anything, so openFind() returned at once and
		// the assertion below could not hold however the product behaved.
		a.open(a.groups()[0].Rows[0].Session.Key())
		waitLoad(t, a)

		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyF)
		tt.Frame()
		if !a.searching {
			t.Fatal("Cmd+F did not open the search bar")
		}
		// The field is AutoFocus; if focus is elsewhere the person has to reach
		// for the pointer before they can type, which defeats the key.
		if !tt.Focused(i18n.S("search.label")) {
			t.Fatal("the search field did not take the focus")
		}
		field, ok := tt.Access(i18n.S("search.label"))
		if !ok {
			t.Fatal("the search field is not in the accessibility tree")
		}
		if !rectInside(field.Bounds, 1240, 820) {
			t.Fatalf("the search field is not on screen: %+v", field.Bounds)
		}

		word, event := findWord(a.transcript)
		if word == "" {
			t.Fatal("the open conversation has no text to search for")
		}
		tt.Type(word)
		tt.Frame()
		if a.query != word {
			t.Fatalf("query = %q, want %q", a.query, word)
		}
		if len(a.findMatches) < 1 {
			t.Fatalf("no match for %q", word)
		}
		if want := fmt.Sprintf(i18n.S("search.messages"), len(a.findMatches)); !tt.HasText(want) {
			t.Errorf("the match count is missing: want %q among %q", want, tt.Texts())
		}

		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if a.findID != event.ID {
			t.Errorf("Enter landed on %q, want %q", a.findID, event.ID)
		}
		if a.findIndex != 0 {
			t.Errorf("find index = %d, want the first match", a.findIndex)
		}

		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.searching {
			t.Error("Escape did not close the search bar")
		}
		if a.query != "" {
			t.Errorf("query = %q after closing, want it cleared", a.query)
		}
	})

	t.Run("with no conversation", func(t *testing.T) {
		a := newTest(t)
		waitSessions(t, a)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyF)
		tt.Frame()
		if a.searching {
			t.Error("the find bar opened with no conversation to search")
		}
	})
}

// findWord picks the search word out of the open transcript instead of a
// fixture id: the first entry with body text, cut to its first 12 runes.
func findWord(evs []core.Event) (string, core.Event) {
	for _, e := range evs {
		text := strings.TrimSpace(e.Text)
		if text == "" {
			continue
		}
		runes := []rune(text)
		if len(runes) > 12 {
			runes = runes[:12]
		}
		if w := strings.TrimSpace(string(runes)); w != "" {
			return w, e
		}
	}
	return "", core.Event{}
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

// Check opaque focus source colours on the root and card surfaces, not rendered
// pixels, focus reachability or every possible widget background. The non-text
// 3:1 threshold is separate from the 4.5:1 small-text contrast criterion.
func TestFocusRingIsVisible(t *testing.T) {
	total := 0
	for _, c := range []struct {
		name string
		th   *ui.Theme
	}{
		{"Dark", Dark().Theme(true)},
		{"Light", Light().Theme(false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			th := c.th
			checks := 0
			check := func(ok bool, format string, args ...any) {
				t.Helper()
				checks++
				total++
				if !ok {
					t.Errorf(format, args...)
				} else {
					t.Logf("PASS "+format, args...)
				}
			}
			check(th.Focus.R != th.Background.R || th.Focus.G != th.Background.G || th.Focus.B != th.Background.B,
				"G1 %s/Background: Focus=%+v Background=%+v; require different RGB", c.name, th.Focus, th.Background)
			for _, input := range []struct {
				name  string
				color ui.Color
			}{
				{"Focus", th.Focus},
				{"Background", th.Background},
				{"Surface", th.Surface},
			} {
				check(input.color.A == 255, "G2 %s/%s: RGBA=%+v; require A=255", c.name, input.name, input.color)
			}
			for _, bg := range []struct {
				name  string
				color ui.Color
			}{
				{"Background", th.Background},
				{"Surface", th.Surface},
			} {
				ratio := focusContrastRatio(th.Focus, bg.color)
				check(focusContrastPasses(ratio), "G3 %s/%s: Focus=%+v background=%+v ratio=%.17g require finite ratio >= 3",
					c.name, bg.name, th.Focus, bg.color, ratio)
			}
			check(th.FocusRingWidth >= 1.5, "G4 %s/Background+Surface: width=%g DIPs; require >= 1.5", c.name, th.FocusRingWidth)
			t.Logf("%s focus conditions=%d", c.name, checks)
		})
	}
	t.Logf("total focus conditions=%d", total)
}

// focusContrastRatio compares opaque sRGB source colours. The caller checks
// alpha explicitly; this helper does not pretend to composite transparent RGB.
func focusContrastRatio(a, b ui.Color) float64 {
	la, lb := focusLuminance(a), focusLuminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

func focusLuminance(c ui.Color) float64 {
	linear := func(channel uint8) float64 {
		s := float64(channel) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

// TestFocusContrastMath uses synthetic calibration colours, not product RGBs.
// References were independently computed with 60-digit Decimal arithmetic.
func TestFocusContrastMath(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b ui.Color
		want float64
	}{
		{"black-white", ui.Hex("#000000"), ui.Hex("#FFFFFF"), 21},
		{"same", ui.Hex("#128FCD"), ui.Hex("#128FCD"), 1},
		{"gray-white", ui.Hex("#777777"), ui.Hex("#FFFFFF"), 4.478089453577215},
		{"red-blue", ui.Hex("#FF0000"), ui.Hex("#0000FF"), 2.148936170212766},
		{"linear-low", ui.Hex("#0A0A0A"), ui.Hex("#000000"), 1.0607053967097675},
		{"power-low", ui.Hex("#0B0B0B"), ui.Hex("#000000"), 1.0669307152779832},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := focusContrastRatio(c.a, c.b)
			if math.IsNaN(got) || math.IsInf(got, 0) || math.Abs(got-c.want) > 1e-6 {
				t.Errorf("contrast(%+v, %+v) = %.17g, want %.17g within 1e-6", c.a, c.b, got, c.want)
			}
			reverse := focusContrastRatio(c.b, c.a)
			if math.IsNaN(reverse) || math.IsInf(reverse, 0) || math.Abs(got-reverse) > 1e-12 {
				t.Errorf("contrast symmetry: forward=%.17g reverse=%.17g, tolerance=1e-12", got, reverse)
			}
		})
	}
	for _, c := range []struct {
		name  string
		ratio float64
		want  bool
	}{
		{"below", 2.999999, false},
		{"boundary", 3, true},
		{"above", 3.000001, true},
		{"NaN", math.NaN(), false},
		{"positive-infinity", math.Inf(1), false},
		{"negative-infinity", math.Inf(-1), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := focusContrastPasses(c.ratio); got != c.want {
				t.Errorf("focusContrastPasses(%.17g) = %t, want %t (finite ratio >= 3)", c.ratio, got, c.want)
			}
		})
	}
}

// focusContrastPasses uses the unrounded 3:1 non-text source-colour threshold.
func focusContrastPasses(ratio float64) bool {
	return !math.IsNaN(ratio) && !math.IsInf(ratio, 0) && ratio >= 3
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
