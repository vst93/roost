package app

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"reflect"
	"testing"
)

func TestRequestRevealExactSnapshotAndFrameLifetime(t *testing.T) {
	a := focusTestApp(t)
	ask := fixtureRequest(a.selected.Get().Source, a.selected.Get().ID, "target")
	seedRequest(a, ask)
	a.requestReveal = &ask
	if !a.shouldRevealRequest(ask) {
		t.Fatal("exact request not revealed")
	}
	other := copyRequest(ask)
	other.Source = "J"
	if a.shouldRevealRequest(other) {
		t.Fatal("cross-source ID substituted")
	}
	other = copyRequest(ask)
	other.Session = "pin"
	if a.shouldRevealRequest(other) {
		t.Fatal("cross-session ID substituted")
	}
	other = copyRequest(ask)
	other.Questions[0].Question = "Revised question"
	if a.shouldRevealRequest(other) {
		t.Fatal("changed request revealed")
	}
	for _, block := range // Even if absent in this frame, it must not jump after a later reappearance.
	// Open happened late in the frame.
	[]func(){func() {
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
		if a.shouldRevealRequest(ask) {
			t.Fatal("hidden context revealed")
		}
		a.termOpen.Set(false)
		a.hasSel.Set(true)
		a.screen.Set(ScreenChat)
		a.requestPanel = nil
		a.palette.open = false
	}
	a.expireRequestReveal(&other)
	if a.requestReveal != &ask {
		t.Fatal("old frame removed new intent")
	}
	a.expireRequestReveal(&ask)
	if a.requestReveal != nil {
		t.Fatal("intent not consumed")
	}
	a.requestReveal = &ask
	a.client.Apply(core.Notice{Source: ask.Source, Session: ask.Session, AskDone: ask.ID})
	a.expireRequestReveal(a.requestReveal)
	seedRequest(a, ask)
	if a.shouldRevealRequest(ask) {
		t.Fatal("late reappearance jumped")
	}
}
func TestRequestRevealOpenFailureAndLatestIntent(t *testing.T) {
	a := focusTestApp(t)
	a.composer.Set("UNSAVED")
	if err := a.local.Update(a.selected.Get(), func(s *store.SessionLocal) {
		s.Draft = "OLD"
	}); err != nil {
		t.Fatal(err)
	}
	ask := fixtureRequest(a.selected.Get().Source, a.selected.Get().ID, "one")
	seedRequest(a, ask)
	a.openRequests()
	p := a.requestPanel
	a.inspectRequest(p, ask)
	file := a.local.Path()
	os.Rename(file, file+".saved")
	os.Mkdir(file, 0700)
	a.openRequestConversation(p, p.detail)
	if a.requestReveal != nil || a.requestPanel != p {
		t.Fatal("failed save queued reveal")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	a.openRequestConversation(p, p.detail)
	first := a.requestReveal
	if first == nil || !reflect.DeepEqual(*first, ask) {
		t.Fatal("successful open missing intent")
	}
	a.expireRequestReveal(nil)
	if a.requestReveal != first {
		t.Fatal("creation frame swallowed new intent")
	}
	second := fixtureRequest(a.selected.Get().Source, a.selected.Get().ID, "two")
	seedRequest(a, second)
	a.openRequests()
	p = a.requestPanel
	a.inspectRequest(p, second)
	a.openRequestConversation(p, p.detail)
	a.expireRequestReveal(first)
	if a.requestReveal == nil || a.requestReveal.ID != "two" {
		t.Fatal("latest intent lost")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	cancel()
	a.ctx = ctx
	a.open(core.SessionKey{Source: "H", ID: "pin"})
	if a.requestReveal != nil {
		t.Fatal("session navigation retained old reveal")
	}
}
func TestRequestRevealDoesNotFocusSubmitOrRepeat(t *testing.T) {
	a := focusTestApp(t)
	a.composer.Set("KEEP DRAFT")
	a.persistDraft()
	for i := 0; i < 10; i++ {
		ask := fixtureRequest(a.selected.Get().Source, a.selected.Get().ID, string(rune('a'+i)))
		seedRequest(a, ask)
	}
	ask := fixtureRequest(a.selected.Get().Source, a.selected.Get().ID, "z-last")
	seedRequest(a, ask)
	field := askFieldKey(ask.Key(), "branch")
	a.askField(field).Set("UNSENT ANSWER")
	before := a.local.All()
	a.following.Set(false)
	list := a.list
	a.requestReveal = &ask
	tt := ui.NewTester(func() {
		defer a.expireRequestReveal(a.requestReveal)
		a.composerView()
	}, 520, 460)
	tt.Frame()
	if a.requestReveal != nil || a.composerFocus.Get() || a.following.Get() || !reflect.DeepEqual(list, a.list) || !reflect.DeepEqual(before, a.local.All()) || a.askField(field).Get() != "UNSENT ANSWER" || len(a.answers) != 0 {
		t.Fatal("reveal mutated reading/draft/answer or retained intent")
	}
	tt.Frame()
	if a.requestReveal != nil || len(a.answers) != 0 {
		t.Fatal("later frame repeated intent")
	}
}
