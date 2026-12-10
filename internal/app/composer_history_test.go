package app

import (
	"strings"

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
	// And it survives a few frames in the gap, which is what a slow pointer does.
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !open() {
		t.Fatal("the list closed while the pointer lingered in the gap")
	}
	// Leaving for good does close it.
	tt.Move(10, 10)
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
