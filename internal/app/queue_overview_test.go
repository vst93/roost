package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestQueueOverviewUnavailableIsolationAndNoMutation(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	for _, id := range []core.SourceID{"A", "B", "removed"} {
		k := core.SessionKey{Source: id, ID: "same"}
		a.local.Update(k, func(s *store.SessionLocal) {
			s.Draft = "KEEP " + string(id)
			s.Queue = []string{"  FIRST\n\n", string(id) + " SECOND"}
			s.QueuePaused = true
			s.QueueSending = true
			s.QueueWait = true
		})
	}
	a.selected, a.hasSel = core.SessionKey{Source: "A", ID: "same"}, true
	a.composer = "UNSAVED CURRENT"
	before := a.local.All()
	a.openQueues()
	p := a.queues
	if got := a.localQueues(""); len(got) != 3 || got[0].key.Source != "A" || got[0].listed {
		t.Fatal("unavailable inventory", got)
	}
	if got := a.localQueues("b second"); len(got) != 1 || got[0].key.Source != "B" {
		t.Fatal("text filter")
	}
	if len(a.localQueues(" REMOVED ")) != 1 || len(a.localQueues("no match")) != 0 {
		t.Fatal("identity filter")
	}
	k := core.SessionKey{Source: "removed", ID: "same"}
	a.openQueueConversation(p, k)
	if a.selected.Source != "A" || p.notice != "queues.unlisted" {
		t.Fatal("invented replacement")
	}
	a.inspectOverviewQueue(p, k, 0, a.queueOf(k))
	if !a.queueDetailCurrent(a.queueDetail) {
		t.Fatal("unselected item not inspectable")
	}
	a.send()
	if !reflect.DeepEqual(before, a.local.All()) || a.composer != "UNSAVED CURRENT" {
		t.Fatal("viewing/submitting mutated")
	}
	a.openDrafts()
	if a.queues != nil || a.queueDetail != nil {
		t.Fatal("old queue intent retained")
	}
	a.pauseOverviewQueue(p, k)
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("old panel mutation")
	}
}
func TestQueueOverviewRemoveFailureBusyStaleAndHead(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "gone", ID: "same"}
	b := core.SessionKey{Source: "B", ID: "same"}
	st := store.SessionLocal{Draft: "KEEP", Pinned: true, Queue: []string{"SAME", "SAME", "LAST"}, QueueSending: true, QueuePaused: true, QueueWait: true, Failed: "SAME", FailErr: "PRIVATE FIXTURE"}
	a.local.Update(k, func(s *store.SessionLocal) { *s = st })
	a.local.Update(b, func(s *store.SessionLocal) { *s = st })
	a.selected, a.hasSel = b, true
	a.composer = "CURRENT B"
	a.openQueues()
	p := a.queues
	a.inspectOverviewQueue(p, k, 1, a.queueOf(k))
	d := a.queueDetail
	d.confirm = true
	file := a.local.Path()
	if err := os.Rename(file, file+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	a.removeQueued(d)
	if d.err == nil || !reflect.DeepEqual(a.local.Get(k), st) {
		t.Fatal("failed save removed item")
	}
	os.Remove(file)
	os.Rename(file+".bak", file)
	a.draining = map[core.SessionKey]bool{k: true}
	a.removeQueued(d)
	if !reflect.DeepEqual(a.local.Get(k), st) {
		t.Fatal("removed in-flight item")
	}
	delete(a.draining, k)
	// Equal text at another position is not enough: full queue snapshot must match.
	a.local.Update(k, func(s *store.SessionLocal) { s.Queue = []string{"SAME", "LAST"} })
	a.removeQueued(d)
	if !d.stale {
		t.Fatal("changed queue not stale")
	}
	a.local.Update(k, func(s *store.SessionLocal) { *s = st })
	a.removeQueued(d)
	if !reflect.DeepEqual(a.local.Get(k), st) {
		t.Fatal("stale intent resurrected")
	}
	a.inspectOverviewQueue(p, k, 1, a.queueOf(k))
	d = a.queueDetail
	d.confirm = true
	a.removeQueued(d)
	want := st
	want.Queue = []string{"SAME", "LAST"}
	if !reflect.DeepEqual(a.local.Get(k), want) {
		t.Fatal("non-head cleared uncertainty")
	}
	a.inspectOverviewQueue(p, k, 0, a.queueOf(k))
	d = a.queueDetail
	d.confirm = true
	a.removeQueued(d)
	want.Queue = []string{"LAST"}
	want.QueueSending = false
	want.QueueWait = false
	want.Failed = ""
	want.FailErr = ""
	if !reflect.DeepEqual(a.local.Get(k), want) || a.composer != "CURRENT B" || !reflect.DeepEqual(a.local.Get(b), st) {
		t.Fatal("head removal crossed draft/target or unpaused tail")
	}
	if !reflect.DeepEqual(store.OpenLocal(filepath.Dir(file)).Get(k), want) {
		t.Fatal("not durable")
	}
	// Closing/reopening invalidates an old panel even with identical queue text.
	a.inspectOverviewQueue(p, k, 0, a.queueOf(k))
	d = a.queueDetail
	d.confirm = true
	a.closeQueues()
	a.openQueues()
	a.queueDetail = d
	a.removeQueued(d)
	if !d.stale || !reflect.DeepEqual(a.local.Get(k), want) {
		t.Fatal("old overview confirmation accepted")
	}
}
func TestQueueOverviewPauseFailurePreservesActiveRequest(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "A", ID: "same"}
	st := store.SessionLocal{Draft: "KEEP", Queue: []string{"ACTIVE", "NEXT"}, QueueSending: true, QueueWait: true}
	a.local.Update(k, func(s *store.SessionLocal) { *s = st })
	a.draining = map[core.SessionKey]bool{k: true}
	a.openQueues()
	p := a.queues
	f := a.local.Path()
	os.Rename(f, f+".bak")
	os.Mkdir(f, 0700)
	a.pauseOverviewQueue(p, k)
	if p.notice != "queues.saveFailed" || !reflect.DeepEqual(a.local.Get(k), st) {
		t.Fatal("failed pause changed state")
	}
	os.Remove(f)
	os.Rename(f+".bak", f)
	a.pauseOverviewQueue(p, k)
	st.QueuePaused = true
	if !a.draining[k] || !reflect.DeepEqual(a.local.Get(k), st) || p.notice != "queues.paused" {
		t.Fatal("pause pretended to cancel active request")
	}
	if !reflect.DeepEqual(store.OpenLocal(filepath.Dir(f)).Get(k), st) {
		t.Fatal("pause not durable")
	}
	a.inspectOverviewQueue(p, k, 0, a.queueOf(k))
	d := a.queueDetail
	delete(a.draining, k)
	if a.queueDetailCurrent(d) {
		t.Fatal("inspection during send later became actionable")
	}
}
func TestQueueOverviewOpenPreservesDraftAndNoSend(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.client.Add(t.Context(), core.Source{ID: "A", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) { return composerFixture{}, nil })
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	k := core.SessionKey{Source: "A", ID: "recent"}
	old := core.SessionKey{Source: "B", ID: "recent"}
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "TARGET"
		s.Queue = []string{"HELD"}
		s.QueuePaused = true
		s.QueueSending = true
	})
	a.selected, a.hasSel = old, true
	a.composer = "CURRENT"
	a.openQueues()
	p := a.queues
	f := a.local.Path()
	os.Rename(f, f+".bak")
	os.Mkdir(f, 0700)
	a.openQueueConversation(p, k)
	if a.selected != old || a.composer != "CURRENT" || p.notice != "drafts.switchFailed" {
		t.Fatal("overwrote unsaved current draft")
	}
	os.Remove(f)
	os.Rename(f+".bak", f)
	a.openQueueConversation(p, k)
	if a.selected != k || a.composer != "TARGET" || a.queues != nil || !a.queueExpanded || a.local.Get(old).Draft != "CURRENT" {
		t.Fatal("open wrong state")
	}
	st := a.local.Get(k)
	if !st.QueuePaused || !st.QueueSending || !reflect.DeepEqual(st.Queue, []string{"HELD"}) {
		t.Fatal("open resumed")
	}
}
