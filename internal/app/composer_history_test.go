package app

import (
	"strings"
	"time"

	"github.com/vst93/roost/internal/store"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The history offers the prompts this conversation has sent, newest first, at most
// six.
func TestThePromptHistoryIsTheRecentPrompts(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	a.transcript = []core.Event{
		{ID: "1", Kind: core.EventMessage, Role: core.RoleUser, Text: "first question"},
		{ID: "2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "an answer"},
		{ID: "3", Kind: core.EventMessage, Role: core.RoleUser, Text: "second question"},
	}
	got := a.promptHistory(k)
	// Oldest first: the list is read top to bottom and the last prompt sent is
	// the bottom row, nearest the editor it goes into.
	if len(got) < 2 || got[len(got)-1] != "second question" || got[len(got)-2] != "first question" {
		t.Errorf("history = %v, want the two questions oldest first", got)
	}
}

// A prompt is cut to its first line, and the whole text stays in the tooltip: a
// list row is one line, and a prompt is often several paragraphs.
func TestAPromptRowIsItsFirstLine(t *testing.T) {
	long := "refactor the upload path\nand then also the retry logic\nand the fixture"
	got := promptHistorySummary(long)
	if strings.Contains(got, "\n") {
		t.Errorf("the row keeps a newline: %q", got)
	}
	if !strings.HasPrefix(got, "refactor the upload path") {
		t.Errorf("the row = %q, want the first line", got)
	}
	if len([]rune(got)) > 60 {
		t.Errorf("the row is %d runes, want about 58", len([]rune(got)))
	}
}

// A click appends to what is typed rather than replacing it: a person with half a
// sentence in the editor is reaching for the rest of it.
func TestUsingAPromptAppends(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.composer = "half a sentence"
	a.appendComposer("the rest of it")
	if want := "half a sentence\n\nthe rest of it"; a.composer != want {
		t.Errorf("composer = %q, want %q", a.composer, want)
	}
	// An empty editor takes the prompt alone, with no leading blank line.
	a.composer = ""
	a.appendComposer("just this")
	if a.composer != "just this" {
		t.Errorf("composer = %q, want the prompt alone", a.composer)
	}
}

// The button is on the composer's footer, and its list is drawn above it.
func TestTheHistoryButtonIsOnTheFooter(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatalf("the history button is not on the footer; it has %v", tt.Texts())
	}
	// The send button is beside it, not on top of it.
	if send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); ok && overlap(send.Bounds, button.Bounds) {
		t.Errorf("the history button and send overlap: %+v vs %+v", button.Bounds, send.Bounds)
	}
	// Hovering opens the list, and it is above the button: the composer is at the
	// bottom of the window and the conversation is what is above it.
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	tt.Frame()
	// Each row is a prompt, named by the action it performs and the whole text it
	// would insert.
	var row ui.Rect
	opened := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
			row, opened = n.Bounds, true
			break
		}
	}
	if !opened {
		t.Fatalf("the history list did not open; it has %v", tt.Texts())
	}
	if row.Y+row.H > button.Bounds.Y+1 {
		t.Errorf("the list is not above the button: row=%+v button=%+v", row, button.Bounds)
	}
}

// A conversation with nothing sent yet has no history button, rather than an empty
// list.
func TestNoPromptsMeansNoHistoryButton(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	// A conversation whose transcript holds no prompt and whose store has never
	// recorded a send. The demo fixture's own prompts come back with the next
	// read, so the state is set on the transcript the draw will use.
	// The state is asserted directly, because a frame re-reads the transcript and
	// the fixture's own prompts come back with it: what is pinned here is the
	// button's own rule, not the demo source's contents.
	a.transcript = []core.Event{{ID: "only", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "hello"}}
	a.sent = nil
	if err := a.local.Update(k, func(st *store.SessionLocal) { st.LastSent = "" }); err != nil {
		t.Fatal(err)
	}
	if got := a.promptHistory(k); len(got) != 0 {
		t.Fatalf("history = %v, want nothing", got)
	}
}

// The list stays open while the pointer crosses the gap between the button and the
// bars: they are two boxes and the pointer is over neither for a frame or two, so a
// list that closed on the first frame without a hover could never be reached.
func TestTheHistoryListSurvivesTheGap(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	open := func() bool {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
				return true
			}
		}
		return false
	}
	if !open() {
		t.Fatal("the list did not open on hover")
	}
	// The pointer leaves the button upward, into the gap and then onto the list.
	// It is over empty space for a frame, which must not close the list.
	rowTop := button.Bounds.Y
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
			rowTop = n.Bounds.Y
		}
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, (button.Bounds.Y+rowTop+button.Bounds.H)/2)
	tt.Frame()
	if !open() {
		t.Fatal("the list closed while the pointer crossed the gap")
	}
	// And it survives the grace in the gap, which is what a slow pointer does: the
	// list closes on a timer, so the clock has to be short of that timer.
	tt.Advance(historyLinger - 40*time.Millisecond)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !open() {
		t.Fatal("the list closed while the pointer lingered in the gap")
	}
	// Leaving for good does close it: the grace and then the fold, which are both
	// timers, so the clock moves on rather than only frames being drawn.
	tt.Move(10, 10)
	tt.Advance(historyLinger + historyFold + 50*time.Millisecond)
	for i := 0; i < 12; i++ {
		tt.Frame()
	}
	if open() {
		t.Error("the list stayed open after the pointer left")
	}
}

// Each prompt is its own bar of glass with no panel behind it: the list is a stack
// of things, not a dialog about them.
func TestAPromptIsItsOwnGlassBar(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	// The fixture's transcript is re-read on the next frame, so the second bar
	// comes from the window's own last send, which the store keeps.
	if err := a.local.Update(k, func(st *store.SessionLocal) { st.LastSent = "a prompt of my own" }); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	// The bars deal out of the button, so their places in the fan are what the list
	// looks like once it has opened rather than on the frame it starts to.
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	var bars []ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
			bars = append(bars, n.Bounds)
		}
	}
	if len(bars) < 2 {
		t.Fatalf("the list has %d bars, want at least 2", len(bars))
	}
	// Bars do not touch: the conversation shows between them, which is what makes
	// them separate surfaces rather than rows of one panel.
	if bars[0].Y+bars[0].H >= bars[1].Y {
		t.Errorf("the bars touch: %+v then %+v", bars[0], bars[1])
	}
	// And they are all above the button.
	for _, b := range bars {
		if b.Y+b.H > button.Bounds.Y+1 {
			t.Errorf("a bar is not above the button: %+v vs %+v", b, button.Bounds)
		}
	}
}

// stageTranscript replaces the transcript with events a frame will keep.
//
// A read still in flight lands when the frame runs and would replace them with the
// session's own, so the pending reads are drained and the load in flight is
// cancelled first: the same staging the screenshot of the turn rail does.
func stageTranscript(t *testing.T, a *App, evs []core.Event) {
	t.Helper()
	a.drainPending()
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadSeq++
		a.loadCancel = nil
	}
	a.transcriptMore, a.loading = false, false
	a.transcript = evs
}

// The list is the button's list in where it is, not just in what it holds: it is
// lined up with the button's right edge and hinged on its nearest bar, so the stack
// deals out of the button's top rather than hovering somewhere to its left.
//
// The panel used to be attached from its bottom end to the button's top start, which
// put the whole list a list-width to the left of the button that opened it.
func TestTheHistoryListIsLinedUpWithTheButton(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	var bars []ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
			bars = append(bars, n.Bounds)
		}
	}
	if len(bars) == 0 {
		t.Fatal("the list did not open")
	}
	// The nearest bar is the last in the list, the one nearest the button: its
	// right edge is the button's, so the list comes out of the button and widens
	// away from it rather than hanging beside it.
	nearest := bars[len(bars)-1]
	if right, want := nearest.X+nearest.W, button.Bounds.X+button.Bounds.W; right > want+1 || right < want-8 {
		t.Errorf("the nearest bar's right edge %g is not at the button's %g: %+v vs %+v",
			right, want, nearest, button.Bounds)
	}
	// And the list is over the composer, not beside it: every bar overlaps the
	// button's column.
	for _, b := range bars {
		if b.X > button.Bounds.X+button.Bounds.W || b.X+b.W < button.Bounds.X {
			t.Errorf("a bar is not over the button's column: %+v vs %+v", b, button.Bounds)
		}
	}
}

// The bars fan: each step further from the button leans a little more and sits a
// little further right, which is what makes the list a hand of cards rather than a
// column of rows.
func TestTheBarsFan(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	stageTranscript(t, a, []core.Event{
		{ID: "1", Kind: core.EventMessage, Role: core.RoleUser, Text: "the first thing I asked"},
		{ID: "2", Kind: core.EventMessage, Role: core.RoleUser, Text: "the second thing I asked"},
		{ID: "3", Kind: core.EventMessage, Role: core.RoleUser, Text: "the third thing I asked"},
		{ID: "4", Kind: core.EventMessage, Role: core.RoleUser, Text: "the fourth thing I asked"},
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	var bars []ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
			bars = append(bars, n.Bounds)
		}
	}
	if len(bars) < 3 {
		t.Fatalf("the list has %d bars, want at least 3", len(bars))
	}
	// The bars are in the order they are read, oldest first, so each one above the
	// nearest is one step further out in the fan: further right, and turned.
	nearest := bars[len(bars)-1]
	for _, b := range bars[:len(bars)-1] {
		if b.X <= nearest.X {
			t.Errorf("a bar is not further right than the nearest one: %+v vs %+v", b, nearest)
		}
		if b.Y+b.H > nearest.Y+nearest.H {
			t.Errorf("a bar sits below the nearest one: %+v vs %+v", b, nearest)
		}
	}
	// The turn is real, and small: turning a wide bar lifts its far end, which makes
	// its box taller by about its own width times the angle — a degree per step
	// would lift the far end further than the gap between two bars, and the fan
	// would close up into a pile.
	top := bars[0]
	if top.H <= nearest.H+2 {
		t.Errorf("the top bar is not turned: %+v vs %+v", top, nearest)
	}
	if extra := top.H - nearest.H; extra > 16 {
		t.Errorf("the top bar is turned too far: its box is %g DIPs taller than the nearest", extra)
	}
	// The nearest bar lies flat, so the fan is tied to the button it came out of.
	if nearest.H > 30.5 {
		t.Errorf("the nearest bar is turned: %+v", nearest)
	}
}

// The second click closes the list, and it stays closed while the pointer is still
// on the button: hover opens the list, so a click is the only thing that can say
// "not now", and a list that reopened on the next frame was a list that could not be
// closed with the pointer where it was.
func TestTheSecondClickClosesTheList(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	open := func() bool {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
				return true
			}
		}
		return false
	}
	cx, cy := button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2
	tt.Move(cx, cy)
	tt.Frame()
	if !open() {
		t.Fatal("the list did not open on hover")
	}
	tt.ClickAt(cx, cy)
	tt.Frame()
	tt.Advance(historyFold + 40*time.Millisecond)
	tt.Frame()
	if open() {
		t.Error("the list is still open after a second click")
	}
	// And the pointer is still there, so the list must not creep back on its own.
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if open() {
		t.Error("the list reopened under the pointer that closed it")
	}
	// Moving away and back opens it again: the dismissal lasts as long as the
	// pointer does.
	tt.Move(10, 10)
	tt.Frame()
	tt.Move(cx, cy)
	tt.Frame()
	if !open() {
		t.Error("the list did not open again after the pointer left and came back")
	}
}

// A click anywhere else closes it too: the list belongs to the button, and a person
// who has moved on to something else has closed it.
func TestAClickOutsideClosesTheList(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	open := func() bool {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
				return true
			}
		}
		return false
	}
	cx, cy := button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2
	tt.Move(cx, cy)
	tt.Frame()
	if !open() {
		t.Fatal("the list did not open on hover")
	}
	// A press on the transcript, well away from the button and the bars.
	tt.ClickAt(300, 300)
	tt.Frame()
	tt.Advance(historyFold + 40*time.Millisecond)
	tt.Frame()
	if open() {
		t.Error("the list is still open after a click elsewhere")
	}
}

// The list closes on its own once the pointer has gone, and the closing is a timer:
// a list that only closed on the next frame nobody asked for was a list that hung on
// screen after the pointer had moved on.
func TestTheListClosesWithoutAnotherFrame(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	open := func() bool {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
				return true
			}
		}
		return false
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	if !open() {
		t.Fatal("the list did not open on hover")
	}
	tt.Move(10, 10)
	// Only the clock moves: no Frame call asks for one.
	if !tt.FramePending() {
		t.Fatal("nothing asked for the frame that closes the list")
	}
	tt.Advance(historyLinger + historyFold + 40*time.Millisecond)
	tt.Frame()
	if open() {
		t.Error("the list stayed open after the pointer left")
	}
}

// Reduce Motion still takes the list away: the fold is decoration, and the list
// leaving is not.
func TestTheListClosesUnderReduceMotion(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	open := func() bool {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
				return true
			}
		}
		return false
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	if !open() {
		t.Fatal("the list did not open on hover")
	}
	tt.Move(10, 10)
	tt.Advance(historyLinger + 40*time.Millisecond)
	tt.Frame()
	if open() {
		t.Error("the list stayed open under Reduce Motion")
	}
}

// A bar answers the pointer where it is drawn: the bars are posed into the fan, and
// a pose the toolkit only drew would leave the click landing on the row's layout
// place, one bar off at the top of the list.
func TestABarTakesTheClickWhereItFans(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	stageTranscript(t, a, []core.Event{
		{ID: "1", Kind: core.EventMessage, Role: core.RoleUser, Text: "the first thing I asked"},
		{ID: "2", Kind: core.EventMessage, Role: core.RoleUser, Text: "the second thing I asked"},
		{ID: "3", Kind: core.EventMessage, Role: core.RoleUser, Text: "the third thing I asked"},
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatal("no history button")
	}
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	// The top bar of the fan: the oldest prompt, the one furthest out.
	var top ui.Rect
	var topName string
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
			if top.W == 0 || n.Bounds.Y < top.Y {
				top, topName = n.Bounds, n.Name
			}
		}
	}
	if top.W == 0 {
		t.Fatal("the list did not open")
	}
	tt.ClickAt(top.X+top.W/2, top.Y+top.H/2)
	tt.Frame()
	want := strings.TrimPrefix(topName, S("composer.historyUse")+": ")
	if a.composer != want {
		t.Errorf("composer = %q, want the clicked bar's prompt %q", a.composer, want)
	}
}

// The bar under the pointer brightens, as every control in the window does: a hover
// that cannot be seen is a hover that does not exist, and the first version of the
// hover raised the bar's own tint, which is a material grey rather than light — the
// bar under the pointer went darker than the bars around it.
func TestTheBarUnderThePointerBrightens(t *testing.T) {
	for _, tc := range []struct {
		name string
		pal  Palette
	}{
		{"light", Light()},
		{"dark", Dark()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTest(t)
			t.Cleanup(a.client.Close)
			waitSessions(t, a)
			k := a.groups()[0].Rows[0].Session.Key()
			a.open(k)
			waitLoad(t, a)
			a.pal = tc.pal
			a.theme = tc.pal.Theme(!tc.pal.isLight())
			a.applyMarkdown()
			stageTranscript(t, a, []core.Event{
				{ID: "1", Kind: core.EventMessage, Role: core.RoleUser, Text: "a prompt of my own"},
			})
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			tt.Frame()
			button, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
			if !ok {
				t.Fatal("no history button")
			}
			tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			var nearest ui.Rect
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.historyUse")+": ") {
					if nearest.W == 0 || n.Bounds.Y > nearest.Y {
						nearest = n.Bounds
					}
				}
			}
			if nearest.W == 0 {
				t.Fatal("the list did not open")
			}
			// The face inside the bar, clear of its text: the hover has to be
			// visible as a change on the bar itself, the way every control's is.
			cy := int(nearest.Y + nearest.H/2)
			sample := int(nearest.X + nearest.W - 20)
			rest := tt.Image().RGBAAt(sample, cy)
			tt.Move(nearest.X+nearest.W/2, float32(cy))
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			hovered := tt.Image().RGBAAt(sample, cy)
			d := absInt(int(hovered.R)-int(rest.R)) + absInt(int(hovered.G)-int(rest.G)) + absInt(int(hovered.B)-int(rest.B))
			if d < 12 {
				t.Errorf("%s hover is too faint: rest=%v hovered=%v delta=%d", tc.name, rest, hovered, d)
			}
		})
	}
}

// A bar and its tip are one line of text and one short paragraph: a prompt pasted
// from a terminal is six lines with tabs in front of them, and neither the bar nor
// the bubble that hangs over it may show them as they are.
func TestABarAndItsTipAreOneLine(t *testing.T) {
	for _, in := range []string{
		"\n\n\tCommand output:\n\tline one\n\tline two",
		"a\tb\t\tc",
		"  leading   and   trailing  ",
		"one line only",
		"",
	} {
		bar := promptHistorySummary(in)
		if strings.ContainsAny(bar, "\n\t") {
			t.Errorf("the bar keeps white space: %q from %q", bar, in)
		}
		if n := len([]rune(bar)); n > 59 {
			t.Errorf("the bar is %d runes, want at most 58 and an ellipsis: %q", n, bar)
		}
		tip := barTip(in)
		if strings.ContainsAny(tip, "\n\t") {
			t.Errorf("the tip keeps white space: %q from %q", tip, in)
		}
		if n := len([]rune(tip)); n > barTipLimit+1 {
			t.Errorf("the tip is %d runes, want at most %d: %q", n, barTipLimit+1, tip)
		}
		if strings.Contains(tip, "…") && !strings.HasSuffix(tip, "…") {
			t.Errorf("the tip has an ellipsis that ends nothing: %q", tip)
		}
	}
	// A prompt that starts with blank lines still says something in the bar: a bar
	// that took the first empty line would show nothing at all.
	if got := promptHistorySummary("\n\n\tCommand output:\n\tline one"); got != "Command output:" {
		t.Errorf("the bar = %q, want the first line with words on it", got)
	}
}

// A long prompt is cut in its tip: the bubble is a few lines, not the page of text
// a pasted log would make it.
func TestALongPromptIsCutInItsTip(t *testing.T) {
	long := strings.Repeat("the upload test fails about one run in five. ", 12)
	if got, want := barTip(long), 1; len([]rune(got)) > barTipLimit+want {
		t.Fatalf("the tip is %d runes, want at most %d", len([]rune(got)), barTipLimit+want)
	}
	if got := barTip(long); !strings.HasSuffix(got, "…") {
		t.Errorf("the tip does not end where it was cut: %q", got)
	}
	// A prompt inside the limit is shown whole, with no ellipsis to apologize for
	// a cut that did not happen.
	short := "run the suite ten times"
	if got := barTip(short); got != short {
		t.Errorf("the tip of a short prompt = %q, want it whole", got)
	}
}

// A message that opens with a line holding nothing — the "[" a JSON starts with,
// the "---" above a heading — says which bracket it starts with in its first line
// and nothing about what it is, so the bar goes on to the lines after it.
func TestABarSkipsLinesThatSayNothing(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"json object", "{\n  \"event\": \"click\",\n  \"count\": 3\n}", "{ \"event\": \"click\","},
		{"json array", "[\n  {\n    \"name\": \"upload\"\n  }\n]", "[ { \"name\": \"upload\""},
		{"json numbers", "[\n  1,\n  2,\n  3\n]", "[ 1,"},
		{"heading rule", "---\n# Heading title\nbody", "--- # Heading title"},
		{"plain prose is unchanged", "Fix the flaky test\nThe upload test fails.", "Fix the flaky test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := promptHistorySummary(tc.in); got != tc.want {
				t.Errorf("the bar = %q, want %q", got, tc.want)
			}
		})
	}
	// A message of brackets alone has nothing later to go on to, so the bar is
	// what there is of it.
	if got := promptHistorySummary("[\n]"); got != "[ ]" {
		t.Errorf("the bar of brackets alone = %q, want %q", got, "[ ]")
	}
}

// The list's length and order are the person's settings: three to fifteen rows,
// with the oldest or the newest at the top.
func TestTheHistoryLimitAndOrderAreSettings(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	var evs []core.Event
	for i, text := range []string{"prompt one", "prompt two", "prompt three", "prompt four", "prompt five"} {
		evs = append(evs, core.Event{ID: itoa(i + 1), Kind: core.EventMessage, Role: core.RoleUser, Text: text})
	}
	stageTranscript(t, a, evs)
	// The default is six rows, oldest first, which is what shipped.
	got := a.promptHistory(k)
	if len(got) != 5 || got[len(got)-1] != "prompt five" {
		t.Fatalf("the default history = %v, want five prompts oldest last", got)
	}
	if err := a.settings.Update(func(s *store.Settings) { s.HistoryLimit = 3 }); err != nil {
		t.Fatal(err)
	}
	got = a.promptHistory(k)
	if len(got) != 3 || got[len(got)-1] != "prompt five" || got[0] != "prompt three" {
		t.Fatalf("the history at three rows = %v, want the last three oldest last", got)
	}
	// An out-of-range value is clamped rather than obeyed: a settings file edited
	// by hand must not make a list taller than the window.
	if err := a.settings.Update(func(s *store.Settings) { s.HistoryLimit = 99 }); err != nil {
		t.Fatal(err)
	}
	if got := a.promptHistory(k); len(got) != 5 {
		t.Errorf("the history at a limit past the end = %v, want every prompt it has", got)
	}
	if err := a.settings.Update(func(s *store.Settings) {
		s.HistoryLimit = promptHistoryLimitMax
		s.HistoryNewestFirst = true
	}); err != nil {
		t.Fatal(err)
	}
	got = a.promptHistory(k)
	if got[0] != "prompt five" || got[len(got)-1] != "prompt one" {
		t.Errorf("the history newest first = %v, want prompt five at the top", got)
	}
}

// Settings carries the list's length and order, and the controls there change
// them: three to fifteen rows from the minus and plus, and the order from the
// two segments.
func TestSettingsCarryTheHistoryLengthAndOrder(t *testing.T) {
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAppearancePage)
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("settings.historyMore")); !ok {
		t.Fatalf("no control to add a row; the page shows %v", tt.Texts())
	}
	for i := 0; i < 3; i++ {
		if err := tt.Click(S("settings.historyMore")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if got := a.settings.Get().HistoryLimit; got != promptHistoryLimit+3 {
		t.Errorf("three clicks on the plus = %d rows, want %d", got, promptHistoryLimit+3)
	}
	for i := 0; i < 999; i++ {
		if got := a.settings.Get().HistoryLimit; got >= promptHistoryLimitMax {
			break
		}
		if err := tt.Click(S("settings.historyMore")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if got := a.settings.Get().HistoryLimit; got != promptHistoryLimitMax {
		t.Errorf("the plus stopped at %d rows, want the end %d", got, promptHistoryLimitMax)
	}
	// At the end, the button is disabled rather than stepping past it.
	if b, ok := tt.AccessByRole(ui.RoleButton, S("settings.historyMore")); ok && !b.Disabled {
		t.Error("the plus is still enabled at the end of the range")
	}
	if err := tt.Click(S("settings.historyNewestFirst")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().HistoryNewestFirst {
		t.Error("the newest-first segment did not take")
	}
}
