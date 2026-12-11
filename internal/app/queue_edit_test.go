package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"os"
	"reflect"
	"testing"
)

func queueEditTestDetail(t *testing.T, a *App, k core.SessionKey) *queueDetailState {
	t.Helper()
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "SAVED DRAFT"
		s.Queue = []string{ // notification callback
			"SAME", "SAME", "LAST"}
		s.QueuePaused = true
	}); err != nil {
		t.Fatal(err)
	}
	a.openQueues()
	a.inspectOverviewQueue(a.queues, k, 1, a.queueOf(k))
	return a.queueDetail
}
func TestQueueEditSaveExactTextAndPreserveDifferentComposer(t *testing.T) {
	a := focusTestApp(t)
	a.composer.Set("UNSAVED CURRENT")
	k := core.SessionKey{Source: "gone", ID: "same"}
	d := queueEditTestDetail(t, a, k)
	a.beginQueueEdit(d)
	e := d.edit
	if e == nil {
		t.Fatal("paused unavailable target not editable")
	}
	e.text.Set("  CHANGED\n    exact\n\n")
	selected, list := a.selected.Get(), a.list
	a.saveQueueEdit(d, e)
	st := a.local.Get(k)
	if d.edit != nil || d.notice != "queue.editSaved" || st.Queue[0] != "SAME" || st.Queue[1] != e.text.Get() || st.Queue[2] != "LAST" || !st.QueuePaused || st.Draft != "SAVED DRAFT" || a.composer.Get() != "UNSAVED CURRENT" || a.selected.Get() != selected || !reflect.DeepEqual(list, a.list) || len(a.draining) != 0 {
		t.Fatal("save retargeted/resumed/trimmed")
	}
	if !a.queueDetailCurrent(d) || d.text != e.text.Get() {
		t.Fatal("saved detail not rebound to exact saved queue")
	}
	a.saveQueueEdit(d, e)
	if a.local.Get(k).Queue[1] != e.text.Get() {
		t.Fatal("old editor changed result")
	}
}
func TestQueueEditFailureStaleUnsafeAndOwnersKeepInput(t *testing.T) {
	a := focusTestApp(t)
	d := queueEditTestDetail(t, a, a.selected.Get())
	a.beginQueueEdit(d)
	e := d.edit
	e.text.Set("KEEP EDIT")
	file := a.local.Path()
	os.Rename(file, file+".saved")
	os.Mkdir(file, 0700)
	a.saveQueueEdit(d, e)
	if d.err == nil || d.edit != e || e.text.Get() != "KEEP EDIT" || a.queueOf(d.key)[1] != "SAME" {
		t.Fatal("save failure lost input")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	a.local.Update(d.key, func(s *store.SessionLocal) {
		s.Queue = append(s.Queue, "NEW")
	})
	a.saveQueueEdit(d, e)
	if !d.stale || d.edit != e {
		t.Fatal("changed queue not stale")
	}
	a.local.Update(d.key, func(s *store.SessionLocal) {
		s.Queue = s.Queue[:3]
	})
	a.saveQueueEdit(d, e)
	if a.queueOf(d.key)[1] != "SAME" {
		t.Fatal("returned snapshot rearmed")
	}
	for _, mark := range []func(*store.SessionLocal){func(s *store.SessionLocal) {
		s.QueuePaused = false
	}, func(s *store.SessionLocal) {
		s.QueueSending = true
	}, func(s *store.SessionLocal) {
		s.QueueWait = true
	}, func(s *store.SessionLocal) {
		s.Failed = "UNKNOWN"
	}, func(s *store.SessionLocal) {
		s.FailErr = "unknown"
	}} {
		d = queueEditTestDetail(t, a, a.selected.Get())
		a.local.Update(d.key, func(s *store.SessionLocal) {
			s.QueueSending = false
			s.QueueWait = false
			s.Failed = ""
			s.FailErr = ""
		})
		a.beginQueueEdit(d)
		e = d.edit
		if e == nil {
			t.Fatal("test setup")
		}
		e.text.Set("UNSAVED")
		a.local.Update(d.key, mark)
		a.saveQueueEdit(d, e)
		if !d.stale || d.edit != e || a.queueOf(d.key)[1] != "SAME" {
			t.Fatal("unsafe change accepted")
		}
	}
	d = queueEditTestDetail(t, a, a.selected.Get())
	a.local.Update(d.key, func(s *store.SessionLocal) {
		s.Failed = ""
		s.FailErr = ""
	})
	a.beginQueueEdit(d)
	e = d.edit
	a.queues = &queueOverview{}
	a.saveQueueEdit(d, e)
	if !d.stale || d.edit != e {
		t.Fatal("old overview owner accepted")
	}
}
func TestQueueEditNativeNewlinesCancelConfirmationAndNoBackgroundSend(t *testing.T) {
	a := focusTestApp(t)
	a.composer.Set("CURRENT")
	d := queueEditTestDetail(t, a, a.selected.Get())
	a.beginQueueEdit(d)
	e := d.edit
	before := a.local.All()
	tt := ui.NewTester(func() {
		a.shortcuts()
		a.queueDetailView()
	}, 520, 460)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("  first")
	tt.Key(0, ui.KeyEnter)
	tt.Type("  second")
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if e.text.Get() == "SAME" || !reflect.DeepEqual(before, a.local.All()) || len(a.draining) != 0 {
		t.Fatal("enter saved/sent")
	}
	text := e.text.Get()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if d.edit != e || !e.discard || !tt.HasText(S("queue.editDiscardHint")) {
		t.Fatal("escape silently discarded")
	}
	tt.Click(S("queue.keepEditing"))
	tt.Frame()
	if e.discard || e.text.Get() != text {
		t.Fatal("keep editing lost value")
	}
	tt.Click(S("settings.cancel"))
	tt.Frame()
	tt.Click(S("queue.discardEdit"))
	tt.Frame()
	if d.edit != nil || a.queueDetail != d || !reflect.DeepEqual(before, a.local.All()) || a.composer.Get() != "CURRENT" {
		t.Fatal("discard modified saved state")
	}
	a.beginQueueEdit(d)
	if d.edit == e || d.edit.text.Get() != "SAME" {
		t.Fatal("new edit retained discarded value")
	}
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if d.edit.text.Get() != "SAME" {
		t.Fatal("undo resurrected discarded editor")
	}
}
func TestQueueEditUnsafeEntryAndTranslations(t *testing.T) {
	a := focusTestApp(t)
	d := queueEditTestDetail(t, a, a.selected.Get())
	a.draining = map[core.SessionKey]bool{d.key: true}
	a.beginQueueEdit(d)
	if d.edit != nil {
		t.Fatal("inflight edit allowed")
	}
	delete(a.draining, d.key)
	a.local.Update(d.key, func(s *store.SessionLocal) {
		s.QueueWait = true
	})
	a.beginQueueEdit(d)
	if d.edit != nil {
		t.Fatal("uncertain edit allowed")
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, key := range []string{"queue.editNavigation", "queue.edit", "queue.editText", "queue.editHint", "queue.editUnavailable", "queue.editChanged", "queue.saveEdit", "queue.editSaved", "queue.editDiscardHint", "queue.keepEditing", "queue.discardEdit"} {
			if S(key) == key || S(key) == "" {
				t.Fatal("translation", lang, key)
			}
		}
	}
	i18n.Set(i18n.EN)
}
func TestQueueEditExternalNavigationKeepsEditorAndNeverReplays(t *testing.T) {
	a := focusTestApp(t)
	a.composer.Set("UNSAVED CURRENT")
	d := queueEditTestDetail(t, a, a.selected.Get())
	a.beginQueueEdit(d)
	e := d.edit
	e.text.Set("UNSAVED QUEUE EDIT")
	selected, cl, queues := a.selected.Get(), a.client, a.queues
	before, cfg, seq := a.local.All(), a.settings.Get(), a.discovery.seq
	other := core.SessionKey{Source: "H", ID: "waiting"}
	for _, action := range []func(){func() {
		a.open(other)
	}, func() {
		a.open(selected)
	}, a.showSessionList, a.openSettings, a.openQueues, a.closeQueues, func() {
		a.openSourceSettings(selected.Source)
	}, a.reconnect, func() {
		a.HandleURL(SessionURL(other))
	}, func() {
		a.HandleURL("roost://settings")
	}, func() {
		a.HandleURL("roost://search?q=must-not-search")
	}} {
		action()
		if a.queueDetail != d || d.edit != e || e.text.Get() != "UNSAVED QUEUE EDIT" || !e.navigationBlocked || a.selected.Get() != selected || !a.hasSel.Get() || a.screen.Get() != ScreenChat || a.client != cl || a.queues != queues || a.palette.open || a.palette.query.Get() != "" || a.discovery.seq != seq || a.composer.Get() != "UNSAVED CURRENT" || !reflect.DeepEqual(a.local.All(), before) || !reflect.DeepEqual(a.settings.Get(), cfg) {
			t.Fatal("external navigation discarded editor or changed target/state")
		}
	}
	if a.HandleURL("roost://unknown") || !a.HandleURL("roost://open") {
		t.Fatal("link classification changed")
	}
	tt := ui.NewTester(func() {
		a.shortcuts()
		a.queueDetailView()
	}, 520, 460)
	tt.Frame()
	if !tt.HasText(S("queue.editNavigation")) {
		t.Fatal("blocked navigation has no explanation")
	}
	a.saveQueueEdit(d, e)
	tt.Frame()
	if d.edit != nil || a.selected.Get() != selected || a.screen.Get() != ScreenChat || a.palette.open || a.local.Get(selected).Queue[1] != e.text.Get() {
		t.Fatal("navigation replayed after save")
	}
}
