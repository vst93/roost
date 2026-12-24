package app

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func seedRequest(a *App, ask core.Ask) {
	a.client.Apply(core.Notice{Source: ask.Source, Session: ask.Session, Ask: &ask})
	a.drainPending()
}
func fixtureRequest(src core.SourceID, session, id string) core.Ask {
	return core.Ask{ID: id, Source: src, Session: session, Kind: core.AskClarify, Title: "Review deployment", At: time.Unix(100, 0), Questions: []core. // seedRequest delivers a request the way a connection does: through the client's
		// notice callback, which hands the work to the UI thread. Without a window that
		// is a queue, so it is drained here — the window would already have run it.
		// Cancel headless async result writes; native fixture verifies real history load.
		// Same selected target must reveal the original pending area too.
		// The queue is paused on purpose. An armed queue on a ready session is
		// drained by the very notice that carries this request — that is what a
		// window does — so arming it here would test the drain, not the overview.
		AskQ{{ID: "branch", Question: "Which branch?", Options: []string{"main", "release"}}}}
}
func TestRequestsInventoryIsolationCopiesAndNoAnswerData(t *testing.T) {
	a := focusTestApp(t)
	x := fixtureRequest("H", "recent", "same")
	y := fixtureRequest("J", "recent", "same")
	z := fixtureRequest("removed", "unlisted", "old")
	for _, ask := range []core.Ask{z, y, x} {
		seedRequest(a, ask)
	}
	if s, ok := a.client.Session(requestSession(x)); ok {
		s.Title = "Local review"
		a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s})
	} else {
		t.Fatal("no session for the review request")
	}
	a.askField(askFieldKey(x.Key(), "branch")).Set("PRIVATE ANSWER VALUE")
	a.askDrafts[askFieldKey(y.Key(), "secret")] = "PRIVATE SECRET VALUE"
	before := a.local.All()
	items := a.pendingRequests("")
	if len(items) != 3 || items[0].Source != "H" || items[1].Source != "J" {
		t.Fatal("source isolation/order", items)
	}
	items[0].Questions[0].Options[0] = "mutated"
	items[0].Questions[0].Question = "mutated"
	if got := a.pendingRequests(""); got[0].Questions[0].Options[0] != "main" || got[0].Questions[0].Question != "Which branch?" {
		t.Fatal("aliased snapshot")
	}
	for _, tc := range []struct {
		q     string
		count int
	}{{"local review", 1}, {"removed / unlisted", 1}, {"which branch", 3}, {"PRIVATE ANSWER", 0}, {"PRIVATE SECRET", 0}, {"no-match", 0}} {
		if len(a.pendingRequests(tc.q)) != tc.count {
			t.Fatal("filter", tc.q)
		}
	}
	a.openRequests()
	p := a.requestPanel
	a.inspectRequest(p, x)
	if p.detail == nil || !a.currentRequest(p.detail) || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("inspect mutated")
	}
	tt := ui.NewTester(a.requestsView, 520, 460)
	tt.Frame()
	if tt.HasText("PRIVATE ANSWER VALUE") || tt.HasText("PRIVATE SECRET VALUE") {
		t.Fatal("private holder exposed")
	}
	if _, ok := tt.Find(S("ask.answer")); ok {
		t.Fatal("overview offers direct answer")
	}
}
func TestRequestsStaleEndedChangedAndClosedOwners(t *testing.T) {
	a := focusTestApp(t)
	ask := fixtureRequest("H", "recent", "same")
	seedRequest(a, ask)
	a.openRequests()
	p := a.requestPanel
	a.inspectRequest(p, ask)
	d := p.detail
	changed := copyRequest(ask)
	changed.Questions[0].Question = "Changed prompt"
	seedRequest(a, changed)
	if a.currentRequest(d) {
		t.Fatal("changed prompt still current")
	}
	seedRequest(a, ask)
	if a.currentRequest(d) {
		t.Fatal("stale detail resurrected")
	}
	a.openRequestConversation(p, d)
	if a.requestPanel != p {
		t.Fatal("stale action opened")
	}
	a.inspectRequest(p, ask)
	d = p.detail
	a.client.Apply(core.Notice{Source: ask.Source, Session: ask.Session, AskDone: ask.ID})
	if a.currentRequest(d) || len(a.pendingRequests("")) != 0 {
		t.Fatal("ended request retained as live")
	}
	a.dismissRequestLayer()
	if a.requestPanel != p || p.detail != nil {
		t.Fatal("detail back")
	}
	a.dismissRequestLayer()
	seedRequest(a, ask)
	a.inspectRequest(p, ask)
	a.openRequestConversation(p, d)
	if a.requestPanel != nil {
		t.Fatal("closed owner acted")
	}
	a.openRequests()
	next := a.requestPanel
	a.openRequestConversation(p, d)
	if a.requestPanel != next {
		t.Fatal("replaced owner acted")
	}
}
func TestRequestsOpenDraftFailureExactTargetAndReadingLayout(t *testing.T) {
	a := focusTestApp(t)
	k := a.selected.Get()
	other := core.SessionKey{Source: "H", ID: "pin"}
	a.composer.Set("UNSAVED CURRENT")
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "OLD"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused = true
		s.QueueSending = true
		s.QueueWait = true
	})
	ask := fixtureRequest(other.Source, other.ID, "request")
	seedRequest(a, ask)
	a.openRequests()
	p := a.requestPanel
	a.inspectRequest(p, ask)
	d := p.detail
	file := a.local.Path()
	os.Rename(file, file+".saved")
	os.Mkdir(file, 0700)
	a.openRequestConversation(p, d)
	if a.selected.Get() != k || a.composer.Get() != "UNSAVED CURRENT" || a.requestPanel != p || d.notice != "drafts.switchFailed" {
		t.Fatal("failed draft switched")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	ctx, cancel := context.WithCancel(a.ctx)
	cancel()
	a.ctx = ctx
	a.openRequestConversation(p, d)
	if a.selected.Get() != other || a.requestPanel != nil || a.local.Get(k).Draft != "UNSAVED CURRENT" {
		t.Fatal("target/layout/draft")
	}
	if st := a.local.Get(k); len(st.Queue) != 1 || !st.QueuePaused || !st.QueueSending || !st.QueueWait {
		t.Fatal("queue altered")
	}
	a.openRequests()
	p = a.requestPanel
	a.inspectRequest(p, ask)
	a.openRequestConversation(p, p.detail)
	if a.requestPanel != nil {
		t.Fatal("same target kept replies hidden")
	}
	missing := fixtureRequest("J", "pin", "request")
	seedRequest(a, missing)
	a.openRequests()
	p = a.requestPanel
	a.inspectRequest(p, missing)
	a.openRequestConversation(p, p.detail)
	if a.selected.Get() != other || a.requestPanel != p || p.detail.notice != "requests.unlisted" {
		t.Fatal("missing same-ID substituted")
	}
}
func TestRequestsModalKeysAndReadOnlyActions(t *testing.T) {
	a := focusTestApp(t)
	ask := fixtureRequest("H", "recent", "request")
	seedRequest(a, ask)
	a.composer.Set("KEEP DRAFT")
	a.persistDraft()
	before := a.local.All()
	a.openShortcutHelp()
	a.runShortcutAction(a.shortcutPanel, "requests")
	if a.requestPanel == nil {
		t.Fatal("guide entry")
	}
	p := a.requestPanel
	tt := ui.NewTester(func() {
		a.shortcuts()
		a.requestsView()
	}, 520, 460)
	tt.Frame()
	for _, key := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{{0, ui.KeyEnter}, {ui.Ctrl, ui.KeyEnter}, {ui.Ctrl | ui.Shift, ui.KeyL}, {ui.Ctrl, ui.KeyK}, {0, ui.KeyF1}} {
		tt.Key(key.mods, key.key)
		tt.Frame()
	}
	a.send()
	a.answerAsk(ask, "", map[string]string{"branch": "main"}, "")
	a.stopTurn()
	a.navigateConversation(-1)
	if a.requestPanel != p || a.shortcutPanel != nil || len(a.answers) != 0 || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatalf("modal leaked action panel=%v guide=%v answers=%v local before=%+v after=%+v", a.requestPanel == p, a.shortcutPanel != nil, len(a.answers), before, a.local.All())
	}
	a.inspectRequest(p, ask)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.requestPanel != p || p.detail != nil {
		t.Fatal("Escape should return to list")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.requestPanel != nil {
		t.Fatal("Escape should close")
	}
	a.openRequests()
	a.openSettings()
	if a.requestPanel != nil {
		t.Fatal("settings left stale panel")
	}
	a.openRequests()
	if a.requestPanel != nil {
		t.Fatal("opened over settings")
	}
}
func TestRequestsKindsAndTranslations(t *testing.T) {
	defer i18n.Set(i18n.EN)
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, kind := range []core.AskKind{core.AskApproval, core.AskClarify, core.AskSecret, "future"} {
			key := requestKind(core.Ask{Kind: kind})
			if S(key) == key {
				t.Fatal("kind missing")
			}
		}
		for _, entry := range filteredShortcuts("linux", S("requests.title")) {
			if entry.id == "requests" && (!entry.action || strings.Contains(entry.hint, "answerAsk")) {
				t.Fatal("unsafe entry")
			}
		}
	}
}
func TestRequestsPreserveQueueReadingAndAnswerHolders(t *testing.T) {
	a := focusTestApp(t)
	k := a.selected.Get()
	a.composer.Set("KEEP CURRENT")
	a.persistDraft()
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = []string{"RETAINED EXISTING"}
		s.QueuePaused = true
	}); err != nil {
		t.Fatal(err)
	}
	ask := fixtureRequest("J", "unlisted", "other")
	seedRequest(a, ask)
	field := askFieldKey(ask.Key(), "branch")
	a.askField(field).Set("UNSENT ANSWER")
	a.following.Set(false)
	list := a.list
	before := a.local.All()
	ready := a.queueReady(k)
	a.openRequests()
	p := a.requestPanel
	a.inspectRequest(p, ask)
	a.dismissRequestLayer()
	a.dismissRequestLayer()
	if a.queueReady(k) != ready || !ready || !reflect.DeepEqual(before, a.local.All()) || a.draining[k] || a.following.Get() || !reflect.DeepEqual(list, a.list) || a.askField(field).Get() != "UNSENT ANSWER" {
		t.Fatal("overview altered queue eligibility, reading state or answer holder")
	}
}
