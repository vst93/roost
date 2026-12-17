package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSearchFocusesSidebarWithShortcut(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !tt.Focused(S("header.search")) {
		t.Fatalf("sidebar search did not take the focus")
	}
}
func TestKeyboardOpensSettings(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if a.screen.Get() != ScreenSettings {
		t.Fatal("Cmd+, did not open settings")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.screen.Get() != ScreenChat {
		t.Fatal("Escape did not leave settings")
	}
}
func TestKeyboardOpensSearch(t *testing.T) {
	t.Run("with a conversation", func(t *testing.T) {
		a := newTest(t)
		waitSessions(t, a)
		a.open(a.groups()[0].Rows[0].Session.Key())
		waitLoad(t, a)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyF)
		tt.Frame()
		if !a.searching.Get() {
			t.Fatal("Cmd+F did not open the search bar")
		}
		if !tt.Focused(i18n.S("search.label")) {
			t.Fatal("the search field did not take the focus")
		}
		field, ok := tt.AccessNamed(i18n.S("search.label"))
		if !ok {
			t.Fatal("the search field is not in the accessibility tree")
		}
		if !rectInside(field.Bounds, 1240, 820) {
			t.Fatalf("the search field is not on screen: %+v", field.Bounds)
		}
		word, event := findWord(a.transcript.Get())
		if word == "" {
			t.Fatal("the open conversation has no text to search for")
		}
		tt.Type(word)
		tt.Frame()
		if a.query.Get() != word {
			t.Fatalf("query = %q, want %q", a.query.Get(), word)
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
		if a.searching.Get() {
			t.Error("Escape did not close the search bar")
		}
		if a.query.Get() != "" {
			t.Errorf("query = %q after closing, want it cleared", a.query.Get())
		}
	})
	t.Run("with no conversation", func(t *testing.T) {
		a := newTest(t)
		waitSessions(t, a)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyF)
		tt.Frame()
		if a.searching.Get() {
			t.Error("the find bar opened with no conversation to search")
		}
	})
}
func findWord(evs []core. // The keyboard paths, as a person without a pointer would walk them: every
	// primary action has to be reachable from the keyboard alone, and the focus
	// ring has to be somewhere visible when you get there.
	// Escape has to get you back out, or the keyboard path is a one-way door.
	// TestKeyboardOpensSearch is the rule that the find bar is a keyboard surface:
	// with a conversation open, Cmd+F opens it, the field takes the focus and sits
	// on screen, typing filters the history, Enter jumps to the first match, and
	// Escape closes it and forgets the query. With nothing open there is nothing to
	// search, so the key does nothing — the product does not draw an empty find bar
	// (nor the header button) until a conversation is open.
	// The old test never opened anything, so openFind() returned at once and
	// the assertion below could not hold however the product behaved.
	// The field is AutoFocus; if focus is elsewhere the person has to reach
	// for the pointer before they can type, which defeats the key.
	// findWord picks the search word out of the open transcript instead of a
	// fixture id: the first entry with body text, cut to its first 12 runes.
	// The keyboard hands the exact draft to a working runtime. Enter on its own
	// inserts a line break, and an accepted submission clears the draft.
	// Always press Tab at least once, even if App.open initially focused it.
	// Only Draft/Queue are business content here. Scroll/Unread/Follow may
	// change during layout. Local.All returns copies, including queue slices.
	// Missing and entirely empty records are equivalent for this projection.
	// The fixture reports the target as working. This test is about the keyboard path
	// and the draft's isolation, not about what a send during a turn does — that is
	// queued, and has its own test — so the turn is ended for this case.
	// Reopen only this test's temporary local.json, not the app's memory copy.
	// Check opaque focus source colours on the root and card surfaces, not rendered
	// pixels, focus reachability or every possible widget background. The non-text
	// 3:1 threshold is separate from the 4.5:1 small-text contrast criterion.
	// focusContrastRatio compares opaque sRGB source colours. The caller checks
	// alpha explicitly; this helper does not pretend to composite transparent RGB.
	// TestFocusContrastMath uses synthetic calibration colours, not product RGBs.
	// References were independently computed with 60-digit Decimal arithmetic.
	// focusContrastPasses uses the unrounded 3:1 non-text source-colour threshold.
	// Motion is a preference, not a decoration: with less motion asked for, every
	// transition in the app has to become an instant change.
	// The writing status is announced once while a reply is arriving, including
	// when the history already contains a partial reply and Reduce Motion is on.
	Event) (string, core.Event) {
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
	if !a.hasSel.Get() || a.selected.Get() != second {
		t.Fatalf("Cmd+2 opened %v, want %v", a.selected.Get(), second)
	}
}
func TestKeyboardSendsMessage(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	var candidates []core.SessionKey
	for _, session := range a.client.Sessions() {
		k := session.Key()
		if session.Status == core.StatusWorking && a.connected(k) && a.capsOf(k).Has(core.CapSend) && len(a.asksOf(k)) == 0 && !slices.Contains(candidates, k) {
			candidates = append(candidates, k)
		}
	}
	if len(candidates) < 2 {
		t.Fatalf("G0 target unavailable: eligible working keys=%v, want at least two distinct keys", candidates)
	}
	target, other := candidates[0], candidates[1]
	a.open(target)
	waitLoad(t, a)
	if a.loading.Get() || a.loadErr.Get() != nil {
		t.Fatalf("G0 target=%v loading=%t loadErr=%v, want loaded without error", target, a.loading.Get(), a.loadErr.Get())
	}
	checkBusy := func(gate string) {
		t.Helper()
		if !a.hasSel.Get() || a.selected.Get() != target {
			t.Fatalf("%s target=%v hasSel=%t selected=%v, want unchanged selection", gate, target, a.hasSel.Get(), a.selected.Get())
		}
		session, ok := a.client.Session(target)
		if !ok || session.Status != core.StatusWorking || !a.connected(target) || !a.capsOf(target).Has(core.CapSend) || len(a.asksOf(target)) != 0 || a.queueReady(target) {
			t.Fatalf("%s target=%v exists=%t status=%v connected=%t caps=%v asks=%d ready=%t, want working/connected/CapSend/no asks/not ready", gate, target, ok, session.Status, a.connected(target), a.capsOf(target), len(a.asksOf(target)), a.queueReady(target))
		}
		if err := a.local.Err(); err != nil {
			t.Fatalf("%s target=%v local.Err=%v, want nil", gate, target, err)
		}
	}
	checkBusy("G0")
	if st := a.local.Get(target); a.composer.Get() != "" || st.Draft != "" || len(st.Queue) != 0 {
		t.Fatalf("G0 target=%v composer=%q Draft=%q Queue=%q, want all empty", target, a.composer.Get(), st.Draft, st.Queue)
	}
	const otherDraft = "R9 keep other draft"
	const otherQueued = "R9 keep other queued"
	if err := a.local.Update(other, func(s *store.SessionLocal) {
		s.Draft, s.Queue = otherDraft, []string{otherQueued}
	}); err != nil {
		t.Fatalf("G0 target=%v other=%v sentinel Update error=%v, want nil", target, other, err)
	}
	checkSentinel := func(gate, where string, local *store.Local) {
		t.Helper()
		st := local.Get(other)
		if st.Draft != otherDraft || !slices.Equal(st.Queue, []string{otherQueued}) {
			t.Errorf("%s target=%v other=%v %s Draft=%q Queue=%q, want Draft=%q Queue=[%q]", gate, target, other, where, st.Draft, st.Queue, otherDraft, otherQueued)
		}
	}
	checkSentinel("G0", "memory after Update", a.local)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	reached, tabs := false, 0
	for tabs < 40 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		tabs++
		if tt.Focused(i18n.S("composer.label")) {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatalf("G1 target=%v Tab attempts=%d, want composer focus within 40", target, tabs)
	}
	field, ok := tt.AccessNamed(i18n.S("composer.label"))
	if !ok || !rectInside(field.Bounds, 1240, 820) {
		t.Fatalf("G1 target=%v composer access exists=%t bounds=%+v, want positive bounds inside 1240x820", target, ok, field.Bounds)
	}
	checkBusy("G1")
	checkSentinel("G4", "memory before input", a.local)
	type replyState struct {
		draft string
		queue []string
	}
	project := func(local *store.Local) map[core.SessionKey]replyState {
		out := make(map[core.SessionKey]replyState)
		for k, st := range local.All() {
			if k != target {
				out[k] = replyState{st.Draft, st.Queue}
			}
		}
		return out
	}
	before := project(a.local)
	checkIsolation := func(where string, local *store.Local) {
		t.Helper()
		after := project(local)
		keys := make(map[core.SessionKey]bool)
		for k := range before {
			keys[k] = true
		}
		for k := range after {
			keys[k] = true
		}
		for k := range keys {
			old, now := before[k], after[k]
			if old.draft != now.draft || !slices.Equal(old.queue, now.queue) {
				t.Errorf("G4 target=%v non-target=%v %s Draft=%q Queue=%q, want Draft=%q Queue=%q", target, k, where, now.draft, now.queue, old.draft, old.queue)
			}
		}
		checkSentinel("G4", where, local)
	}
	t.Logf("STATE G0/G1 target=%v other=%v working/not ready, Tab attempts=%d bounds=%+v; non-target snapshot keys=%d", target, other, tabs, field.Bounds, len(before))
	holdTurn := a.holdTurn
	a.holdTurn = func() bool {
		return false
	}
	defer func() {
		a.holdTurn = holdTurn
	}()
	const text = "  Keyboard · 草稿  \n\nkeep this line"
	tt.Type("  Keyboard · 草稿  ")
	tt.Key(0, ui.KeyEnter)
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("keep this line")
	tt.Frame()
	checkBusy("G2")
	st := a.local.Get(target)
	if a.composer.Get() != text || st.Draft != text || len(st.Queue) != 0 {
		t.Fatalf("G2 target=%v composer=%q Draft=%q Queue=%q, want exact composer/Draft=%q and empty Queue", target, a.composer.Get(), st.Draft, st.Queue, text)
	}
	checkIsolation("memory before submit", a.local)
	t.Logf("STATE G2 target=%v composer=Draft=%q Queue=%q", target, text, st.Queue)
	tt.Key(ui.Cmd, ui.KeyEnter)
	waitForApp(t, a, func() bool {
		return a.local.Get(target).LastSent == text
	})
	st = a.local.Get(target)
	if a.composer.Get() != "" || st.Draft != "" || st.DraftUnconfirmed || len(st.Queue) != 0 || st.QueueSending || a.draining[target] {
		t.Errorf("G3 target=%v composer=%q local=%+v, want a cleared editor and no pending delivery", target, a.composer.Get(), st)
	}
	checkIsolation("memory after Enter", a.local)
	disk := store.OpenLocal(filepath.Dir(a.local.Path()))
	if err := disk.Err(); err != nil {
		t.Fatalf("G3 target=%v reopened local error=%v, want nil", target, err)
	}
	persisted := disk.Get(target)
	if persisted.Draft != "" || persisted.DraftUnconfirmed || len(persisted.Queue) != 0 || persisted.LastSent != text {
		t.Errorf("G3 target=%v disk=%+v, want only the exact accepted text recorded", target, persisted)
	}
	checkIsolation("disk after Enter", disk)
}
func TestFocusRingIsVisible(t *testing.T) {
	total := 0
	for _, c := range []struct {
		name string
		th   *ui.Theme
	}{{"Dark", Dark().Theme(true)}, {"Light", Light().Theme(false)}} {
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
			check(th.Focus.R != th.Background.R || th.Focus.G != th.Background.G || th.Focus.B != th.Background.B, "G1 %s/Background: Focus=%+v Background=%+v; require different RGB", c.name, th.Focus, th.Background)
			for _, input := range []struct {
				name  string
				color style.Color
			}{{"Focus", th.Focus}, {"Background", th.Background}, {"Surface", th.Surface}} {
				check(input.color.A == 255, "G2 %s/%s: RGBA=%+v; require A=255", c.name, input.name, input.color)
			}
			for _, bg := range []struct {
				name  string
				color style.Color
			}{{"Background", th.Background}, {"Surface", th.Surface}} {
				ratio := focusContrastRatio(th.Focus, bg.color)
				check(focusContrastPasses(ratio), "G3 %s/%s: Focus=%+v background=%+v ratio=%.17g require finite ratio >= 3", c.name, bg.name, th.Focus, bg.color, ratio)
			}
			check(th.FocusRingWidth >= 1.5, "G4 %s/Background+Surface: width=%g DIPs; require >= 1.5", c.name, th.FocusRingWidth)
			t.Logf("%s focus conditions=%d", c.name, checks)
		})
	}
	t.Logf("total focus conditions=%d", total)
}
func focusContrastRatio(a, b style.Color) float64 {
	la, lb := focusLuminance(a), focusLuminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}
func focusLuminance(c style.Color) float64 {
	linear := func(channel uint8) float64 {
		s := float64(channel) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}
func TestFocusContrastMath(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b style.Color
		want float64
	}{{"black-white", style.Hex("#000000"), style.Hex("#FFFFFF"), 21}, {"same", style.Hex("#128FCD"), style.Hex("#128FCD"), 1}, {"gray-white", style.Hex("#777777"), style.Hex("#FFFFFF"), 4.478089453577215}, {"red-blue", style.Hex("#FF0000"), style.Hex("#0000FF"), 2.148936170212766}, {"linear-low", style.Hex("#0A0A0A"), style.Hex("#000000"), 1.0607053967097675}, {"power-low", style.Hex("#0B0B0B"), style.Hex("#000000"), 1.0669307152779832}} {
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
	}{{"below", 2.999999, false}, {"boundary", 3, true}, {"above", 3.000001, true}, {"NaN", math.NaN(), false}, {"positive-infinity", math.Inf(1), false}, {"negative-infinity", math.Inf(-1), false}} {
		t.Run(c.name, func(t *testing.T) {
			if got := focusContrastPasses(c.ratio); got != c.want {
				t.Errorf("focusContrastPasses(%.17g) = %t, want %t (finite ratio >= 3)", c.ratio, got, c.want)
			}
		})
	}
}
func focusContrastPasses(ratio float64) bool {
	return !math.IsNaN(ratio) && !math.IsInf(ratio, 0) && ratio >= 3
}
func TestMotionRespectsReduceMotion(t *testing.T) {
	d := 140 * time.Millisecond
	if got := motionFor(ui.Preferences{}, d); got != d {
		t.Fatalf("with motion allowed, a transition became %v", got)
	}
	if got := motionFor(ui.Preferences{ReduceMotion: true}, d); got >= 0 {
		t.Fatalf("with Reduce Motion, a transition still took %v", got)
	}
}
func TestWritingCueAppearsWhileStreaming(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "demo", ID: "s2"})
	waitLoad(t, a)
	a.transcript.Set(append(a.transcript.Get(), core.Event{ID: "partial-reply", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "A reply in progress", Streaming: true}))
	a.preview.Set(&core.Event{Kind: core.EventMessage, Role: core.RoleAssistant, Text: "The live excerpt", Streaming: true})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	assertCue := func() {
		t.Helper()
		tt.Frame()
		var statuses []string
		for _, node := range tt.AccessAll() {
			if node.Role == ui.RoleStatus && (node.Name == S("event.writing") || node.Name == S("event.processing")) {
				statuses = append(statuses, node.Name)
			}
		}
		if !slices.Equal(statuses, []string{S("event.writing")}) {
			t.Fatalf("got writing statuses %q, want a single streaming cue", statuses)
		}
	}
	assertCue()
	a.clearPreview()
	assertCue()
}
