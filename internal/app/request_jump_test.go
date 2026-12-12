package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"reflect"
	"testing"
	"time"
)

func TestRequestJumpSnapshotsStableOrderAndNoInputs(t *testing.T) {
	a := focusTestApp(t)
	x := fixtureRequest("H", "recent", "a")
	y := fixtureRequest("H", "recent", "b")
	z := fixtureRequest("J", "recent", "same")
	for _, ask := range // jump locates, it must never replace an old answer form
	[]core.Ask{y, z, x} {
		seedRequest(a, ask)
	}
	items := requestJumpItems(a.asksOf(a.selected.Get()))
	if len(items) != 2 || items[0].ask.ID != "a" || items[1].ask.ID != "b" {
		t.Fatal("source/order", items)
	}
	items[0].ask.Questions[0].Options[0] = "mutated"
	if a.asksOf(a.selected.Get())[0].Questions[0].Options[0] != "main" {
		t.Fatal("snapshot aliases client")
	}
	a.askField(askFieldKey(x.Key(), "branch")).Set("PRIVATE ANSWER")
	a.askField(askFieldKey(y.Key(), "secret")).Set("PRIVATE SECRET")
	// The app's own view is made, not a slice of it: the menu follows the
	// requests through the view's revision, as it does in the window.
	tt := ui.NewTester(a.View, 520, 460)
	tt.Frame()
	if err := tt.Click(S("requests.jump")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(S("requests.jumpHint")) || tt.HasText("PRIVATE ANSWER") || tt.HasText("PRIVATE SECRET") {
		t.Fatal("menu missing or leaked input")
	}
	if _, ok := tt.Find(S("ask.answer")); ok {
		t.Fatal("menu offered an answer")
	}
	tt.Key(0, ui.KeyEscape)
	if a.requestReveal != nil || len(a.answers) != 0 {
		t.Fatal("escape dispatched")
	}
	for _, ask := range []core.Ask{x, y} {
		a.client.Apply(core.Notice{Source: ask.Source, Session: ask.Session, AskDone: ask.ID})
	}
	tt.Frame()
	if _, ok := tt.Find(S("requests.jump")); ok {
		t.Fatal("no local requests still show a jump menu")
	}
}
func TestRequestJumpSnapshotChangesAndContextGuards(t *testing.T) {
	a := focusTestApp(t)
	ask := fixtureRequest("H", "recent", "target")
	seedRequest(a, ask)
	d := &requestSnapshot{ask: copyRequest(ask)}
	changed := copyRequest(ask)
	changed.Title = "Different request"
	seedRequest(a, changed)
	a.jumpToRequest(a.client, d)
	seedRequest(a, ask)
	a.jumpToRequest(a.client, d)
	if !d.stale || a.requestReveal != nil {
		t.Fatal("changed then returned snapshot rearmed")
	}
	for _, block := range []func(){func() {
		a.termOpen.Set(true)
	}, func() {
		a.hasSel.Set(false)
	}, func() {
		a.screen.Set(ScreenSettings)
	}, func() {
		a.requestPanel = &requestPanel{}
	}, func() {
		a.palette.open = true
	}} {
		block()
		a.jumpToRequest(a.client, &requestSnapshot{ask: ask})
		if a.requestReveal != nil {
			t.Fatal("context escaped")
		}
		a.termOpen.Set(false)
		a.hasSel.Set(true)
		a.screen.Set(ScreenChat)
		a.requestPanel = nil
		a.palette.open = false
	}
	a.jumpToRequest(nil, &requestSnapshot{ask: ask})
	other := copyRequest(ask)
	other.Source = "J"
	seedRequest(a, other)
	a.jumpToRequest(a.client, &requestSnapshot{ask: other})
	if a.requestReveal != nil {
		t.Fatal("old client or cross-source escaped")
	}
	a.client.Apply(core.Notice{Source: ask.Source, Session: ask.Session, AskDone: ask.ID})
	a.jumpToRequest(a.client, &requestSnapshot{ask: ask})
	if a.requestReveal != nil {
		t.Fatal("ended request navigated")
	}
}
func TestRequestJumpKeyboardOneShotPreservesDraftQueueAndStaleForm(t *testing.T) {
	a := focusTestApp(t)
	for i := 0; i < 14; i++ {
		ask := fixtureRequest("H", "recent", fmt.Sprintf("q-%02d", i))
		ask.At = time.Unix(int64(100+i), 0)
		seedRequest(a, ask)
	}
	asks := a.asksOf(a.selected.Get())
	last := asks[len(asks)-1]
	form := a.bindAnswerForm(last)
	form.stale = true
	field := askFieldKey(last.Key(), "branch")
	a.askField(field).Set("KEPT OLD ANSWER")
	a.composer.Set("UNSAVED EDITOR")
	if err := a.local.Update(a.selected.Get(), func(s *store.SessionLocal) {
		s.Draft = "SAVED"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused, s.QueueSending, s.QueueWait = true, true, true
	}); err != nil {
		t.Fatal(err)
	}
	before := a.local.All()
	a.following.Set(false)
	// The app's own view is made, not a slice of it: the menu follows the
	// requests through the view's revision, as it does in the window.
	tt := ui.NewTester(a.View, 520, 460)
	tt.Frame()
	// The list the view made, taken after it was made: what the jump must
	// not do is replace the reading with another.
	list := a.list
	if err := tt.Click(S("requests.jump")); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if tt.HasText(S("requests.jumpHint")) {
		t.Fatal("chosen menu did not close")
	}
	if a.requestReveal == nil || !reflect.DeepEqual(*a.requestReveal, last) {
		t.Fatal("keyboard did not choose exact last request", a.requestReveal)
	}
	if a.composer.Get() != "UNSAVED EDITOR" || !reflect.DeepEqual(before, a.local.All()) || !reflect.DeepEqual(list, a.list) || a.following.Get() || a.composerFocus.Get() || len(a.answers) > 0 || a.askField(field).Get() != "KEPT OLD ANSWER" || a.answerForms[last.Key()] != form || !form.stale {
		t.Fatal("navigation changed input/queue/form/reading")
	}
	a.expireRequestReveal(a.requestReveal)
	tt.Frame()
	if a.requestReveal != nil {
		t.Fatal("later frame replayed jump")
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, key := range []string{"requests.jump", "requests.jumpCount", "requests.jumpTo", "requests.jumpHint", "requests.jumpChanged"} {
			if S(key) == key || S(key) == "" {
				t.Fatal("translation", lang, key)
			}
		}
	}
	i18n.Set(i18n.EN)
}
func TestRequestJumpOpenMenuDoesNotRebindChangedRow(t *testing.T) {
	a := focusTestApp(t)
	ask := fixtureRequest("H", "recent", "a")
	seedRequest(a, ask)
	seedRequest(a, fixtureRequest("H", "recent", "b"))
	// The app's own view is made, not a slice of it: the menu follows the
	// requests through the view's revision, as it does in the window.
	tt := ui.NewTester(a.View, 520, 460)
	tt.Frame()
	tt.Click(S("requests.jump"))
	changed := copyRequest(ask)
	changed.Title = "NEW TITLE"
	seedRequest(a, changed)
	tt.Frame()
	if !tt.HasText(S("requests.jumpChanged")) || tt.HasText("NEW TITLE") {
		t.Fatal("open menu silently rebound")
	}
	seedRequest(a, ask)
	tt.Frame()
	if !tt.HasText(S("requests.jumpChanged")) {
		t.Fatal("returned text rearmed menu item")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Click(S("requests.jump"))
	tt.Frame()
	if tt.HasText(S("requests.jumpChanged")) {
		t.Fatal("fresh opening did not refresh snapshots")
	}
}
