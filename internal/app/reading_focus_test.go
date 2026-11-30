package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

type focusFixture struct{ groupFixture }

func (focusFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapApprove | core.CapInterrupt
}
func (focusFixture) Send(context.Context, core.SendRequest) error {
	panic("reading layout must not send")
}
func (focusFixture) Interrupt(context.Context, string) error {
	panic("reading layout must not interrupt")
}
func (focusFixture) Answer(context.Context, core.AskKey, string, map[string]string, string) error {
	panic("reading layout must not answer")
}

func focusTestApp(t *testing.T) *App {
	a := newTestNoSource(t)
	settings := a.settings.Get()
	settings.Notify = false // headless tests have no native notification event loop
	if err := a.settings.Save(settings); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "H", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) { return focusFixture{}, nil })
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(a.client.Sessions()) != 3 {
		t.Fatal("fixture unavailable")
	}
	a.selected, a.hasSel = core.SessionKey{Source: "H", ID: "recent"}, true
	return a
}

func TestReadingFocusSaveFailureAndStateIsolation(t *testing.T) {
	a := focusTestApp(t)
	k := a.selected
	a.composer = "  UNSAVED\n  exact draft\n\n"
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "OLD"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused = true
		s.QueueSending = true
		s.QueueWait = true
		s.Pinned = true
	})
	a.following = false
	list := a.list
	file := a.local.Path()
	if err := os.Rename(file, file+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	a.toggleReadingFocus()
	if a.readingFocus || a.local.Get(k).Draft != "OLD" || a.composer != "  UNSAVED\n  exact draft\n\n" {
		t.Fatal("failed save hid editor")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	a.queueConfirm = queueConfirmState{kind: confirmResume, key: a.selected, head: "ARMED EXISTING"}
	a.toggleReadingFocus()
	if !a.readingFocus || a.queueConfirm.kind != confirmNone || a.following || !reflect.DeepEqual(list, a.list) || a.local.Get(k).Draft != a.composer {
		t.Fatal("entry mutated reading or lost draft")
	}
	before := a.local.All()
	a.send()
	a.stopTurn()
	ask := core.Ask{ID: "ask", Source: k.Source, Session: k.ID, Kind: core.AskApproval}
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, Ask: &ask})
	a.answerAsk(ask, "once", nil, "")
	if !reflect.DeepEqual(before, a.local.All()) || len(a.answers) != 0 || len(a.asksOf(k)) != 1 {
		t.Fatal("hidden action escaped")
	}
	a.toggleReadingFocus()
	if a.readingFocus || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("exit changed queue")
	}
	if st := a.local.Get(k); !st.QueuePaused || !st.QueueSending || !st.QueueWait || !st.Pinned {
		t.Fatal("uncertainty altered")
	}
}

func TestReadingFocusHiddenEditorKeyboardAndAnswers(t *testing.T) {
	a := focusTestApp(t)
	k := a.selected
	a.composer = "KEEP DRAFT"
	a.persistDraft()
	ask := core.Ask{ID: "clarify", Source: k.Source, Session: k.ID, Kind: core.AskClarify, Questions: []core.AskQ{{ID: "q", Question: "Which branch?"}}}
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, Ask: &ask})
	field := askFieldKey(ask.Key(), "q")
	*a.askField(field) = "KEEP ANSWER"
	a.composerExpanded = true
	tt := ui.NewTester(func(c *ui.Context) { a.shortcuts(c); a.composerView(c); a.shortcutHelpView(c) }, 520, 460)
	tt.Frame()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyL)
	tt.Frame()
	if !a.readingFocus || !tt.HasText("Needs answers: 1") {
		t.Fatal("keyboard/summary")
	}
	if _, ok := tt.Find(S("composer.label")); ok {
		t.Fatal("hidden editor accessible")
	}
	if _, ok := tt.Find("Which branch?"); ok {
		t.Fatal("hidden question accessible")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if a.composer != "KEEP DRAFT" || len(a.queueOf(k)) != 0 || len(a.answers) != 0 {
		t.Fatal("hidden enter submitted")
	}
	a.searching = true
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.searching || !a.readingFocus {
		t.Fatal("Escape lost layer order")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.readingFocus || !a.composerExpanded || *a.askField(field) != "KEEP ANSWER" || a.askDrafts[field] != "KEEP ANSWER" {
		t.Fatal("restore lost form state")
	}
	if _, ok := tt.Find(S("composer.label")); !ok {
		t.Fatal("editor not restored")
	}
	a.openShortcutHelp()
	p := a.shortcutPanel
	a.runShortcutAction(p, "focus")
	tt.Frame()
	if !a.readingFocus || a.shortcutPanel != nil {
		t.Fatal("guide action")
	}
	a.openShortcutHelp()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyL)
	tt.Frame()
	if !a.readingFocus || a.shortcutPanel == nil {
		t.Fatal("modal shortcut leaked")
	}
}

func TestReadingFocusNavigationAndUnavailableContexts(t *testing.T) {
	a := focusTestApp(t)
	k := a.selected
	a.composer = "CURRENT"
	a.persistDraft()
	for _, block := range []func(){func() { a.screen = ScreenSettings }, func() { a.hasSel = false }, func() { a.termOpen = true }, func() { a.palette.open = true }, func() { a.localRecovery = true }} {
		block()
		a.toggleReadingFocus()
		if a.readingFocus {
			t.Fatal("unavailable context entered")
		}
		a.screen = ScreenChat
		a.hasSel = true
		a.termOpen = false
		a.palette.open = false
		a.localRecovery = false
	}
	a.toggleReadingFocus()
	a.termOpen = true
	a.toggleReadingFocus() // a wide terminal must not strand the visible exit button
	if a.readingFocus {
		t.Fatal("terminal blocked leaving focus")
	}
	a.termOpen = false
	a.toggleReadingFocus()
	a.open(k)
	if !a.readingFocus {
		t.Fatal("same target resets unexpectedly")
	}
	// A failed navigation keeps the layout and target too.
	a.composer = "CHANGED ELSEWHERE"
	file := a.local.Path()
	os.Rename(file, file+".saved")
	os.Mkdir(file, 0700)
	other := core.SessionKey{Source: "H", ID: "pin"}
	a.open(other)
	if !a.readingFocus || a.selected != k {
		t.Fatal("failed navigation changed layout")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	// Avoid asynchronous UI writes in this headless state-transition check.
	ctx, cancel := context.WithCancel(a.ctx)
	cancel()
	a.ctx = ctx
	a.open(other)
	if a.readingFocus || a.selected != other || a.local.Get(k).Draft != "CHANGED ELSEWHERE" {
		t.Fatal("switch did not restore reply area")
	}
	a.toggleReadingFocus()
	a.showSessionList()
	if a.readingFocus || a.hasSel {
		t.Fatal("list retained focus layout")
	}
}

func TestReadingFocusQueueStateAndTranslations(t *testing.T) {
	defer i18n.Set(i18n.EN)
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, tc := range []struct {
			s       store.SessionLocal
			sending bool
			want    string
		}{
			{store.SessionLocal{QueuePaused: true, QueueSending: true}, true, "readingFocus.sending"},
			{store.SessionLocal{QueuePaused: true, QueueSending: true}, false, "readingFocus.uncertain"},
			// A definite failure is its own state (R27): it is not "unconfirmed",
			// and the retry is what sends it again.
			{store.SessionLocal{Failed: "a", FailErr: "boom"}, false, "readingFocus.failed"},
			{store.SessionLocal{QueuePaused: true, QueueWait: true}, false, "readingFocus.paused"},
			{store.SessionLocal{QueueWait: true}, false, "readingFocus.waiting"},
			{store.SessionLocal{}, false, "readingFocus.armed"},
		} {
			if got := focusQueueState(tc.s, tc.sending); got != tc.want || S(got) == got {
				t.Fatal("queue state", got)
			}
		}
	}
}

func TestReadingFocusDoesNotPauseOrDispatchArmedQueue(t *testing.T) {
	a := focusTestApp(t)
	a.composer = "SAVED"
	if err := a.local.Update(a.selected, func(s *store.SessionLocal) { s.Draft = a.composer; s.Queue = []string{"ARMED EXISTING"} }); err != nil {
		t.Fatal(err)
	}
	before := a.local.All()
	a.toggleReadingFocus()
	if !a.readingFocus || !reflect.DeepEqual(before, a.local.All()) || a.draining[a.selected] {
		t.Fatal("entry paused or dispatched queue")
	}
	a.toggleReadingFocus()
	if a.readingFocus || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("exit altered armed queue")
	}
	// Initial malformed data cannot be hidden even if its apparent draft is empty.
	p := a.local.Path()
	if err := os.WriteFile(p, []byte("not JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	a.local = store.OpenLocal(filepath.Dir(p))
	a.composer = ""
	a.toggleReadingFocus()
	if a.readingFocus || a.local.Err() == nil {
		t.Fatal("sealed data entered reading focus")
	}
}
