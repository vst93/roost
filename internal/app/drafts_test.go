package app

import (
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDraftListIncludesUnavailableAndCurrentMemory(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	keys := []core.SessionKey{{Source: "A", ID: "same"}, {Source: "B", ID: "same"}, {Source: "removed", ID: "old"}}
	for i, k := range keys {
		a.local.Update(k, func(s *store.SessionLocal) {
			s.Draft = []string{"SAVED A", "SAVED B", "  disappeared draft\n\n"}[i]
			s.Queue = []string{"HELD"}
			s.QueuePaused = true
		})
	}
	a.selected.Set(keys[0])
	a.hasSel.Set(true)
	a.composer.Set("UNSAVED CURRENT")
	all := a.localDrafts("")
	if len(all) != 3 || all[0].text != "UNSAVED CURRENT" || all[0].saved || all[1].text != "SAVED B" || !all[1].saved {
		t.Fatal("saved/current distinction", all)
	}
	if got := a.localDrafts("disappeared"); len(got) != 1 || got[0].key != keys[2] || got[0].listed {
		t.Fatal("unavailable draft hidden")
	}
	if len(a.localDrafts("  REMOVED  ")) != 1 || len(a.localDrafts("absent")) != 0 {
		t.Fatal("filter mismatch")
	}
	a.composer.Set("\n  ")
	if len(a.localDrafts("")) != 3 {
		t.Fatal("whitespace draft hidden")
	}
	a.composer.Set("")
	if len(a.localDrafts("")) != 2 {
		t.Fatal("old saved draft shadowed cleared current editor")
	}
}
func TestDraftRemovalFailureStaleAndQueueIsolation(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "A", ID: "same"}
	other := core.SessionKey{Source: "B", ID: "same"}
	st := store.SessionLocal{Draft: "old", Pinned: true, Queue: []string{"UNCERTAIN"}, QueueSending: true, QueuePaused: true, QueueWait: true, Failed: "UNCERTAIN", FailErr: "fixture failure"}
	a.local.Update(k, func(s *store.SessionLocal) {
		*s = st
	})
	a.local.Update(other, func(s *store.SessionLocal) {
		s.Draft = "OTHER"
	})
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("new memory")
	a.openDrafts()
	a.inspectDraft(a.localDrafts("")[0])
	d := a.drafts.detail
	d.confirm = true
	p := filepath.Join(filepath.Dir(a.settings.Path()), "local.json")
	os.Rename(p, p+".saved")
	os.Mkdir(p, 0700)
	a.removeDraft(d)
	if a.composer.Get() != "new memory" || !reflect.DeepEqual(a.local.Get(k), st) || d.notice != "drafts.saveFailed" {
		t.Fatal("failed remove lost data")
	}
	os.Remove(p)
	os.Rename(p+".saved", p)
	a.composer.Set("changed")
	a.removeDraft(d)
	if !d.stale || a.composer.Get() != "changed" {
		t.Fatal("changed snapshot removed")
	}
	a.composer.Set("new memory")
	a.removeDraft(d)
	if a.composer.Get() != "new memory" || !d.stale {
		t.Fatal("stale intent resurrected")
	}
	a.inspectDraft(a.localDrafts("")[0])
	d = a.drafts.detail
	d.confirm = true
	a.removeDraft(d)
	want := st
	want.Draft = ""
	if a.composer.Get() != "" || !reflect.DeepEqual(a.local.Get(k), want) || a.local.Get(other).Draft != "OTHER" {
		t.Fatal("remove touched queue/other source")
	}
}
func TestDraftOpenNeverCreatesOrSendsAndProtectsUnsaved(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.client.Add(t.Context(), core.Source{ID: "A", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return composerFixture{}, nil
	})
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		waitTickOf(a)
	}
	k := core.SessionKey{Source: "A", ID: "recent"}
	old := core.SessionKey{Source: "missing", ID: "recent"}
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "TARGET"
	})
	a.local.Update(old, func(s *store.SessionLocal) {
		s.Draft = "ORPHAN"
	})
	a.openDrafts()
	a.inspectDraft(a.localDrafts("ORPHAN")[0])
	a.openDraftConversation(a.drafts.detail)
	if a.hasSel.Get() || a.drafts.detail.notice != "drafts.unavailableSession" {
		t.Fatal("unavailable target opened")
	}
	a.selected.Set(old)
	a.hasSel.Set(true)
	a.composer.Set("UNSAVED OLD")
	p := filepath.Join(filepath.Dir(a.settings.Path()), "local.json")
	os.Rename(p, p+".saved")
	os.Mkdir(p, 0700)
	a.inspectDraft(a.localDrafts("TARGET")[0])
	a.openDraftConversation(a.drafts.detail)
	if a.selected.Get() != old || a.composer.Get() != "UNSAVED OLD" || a.drafts.detail.notice != "drafts.switchFailed" {
		t.Fatal("unsaved current draft overwritten")
	}
	os.Remove(p)
	os.Rename(p+".saved", p)
	a.openDraftConversation(a.drafts.detail)
	if a.selected.Get() != k || a.composer.Get() != "TARGET" || a.drafts != nil || a.local.Get(old).Draft != "UNSAVED OLD" {
		t.Fatal("open lost bound draft")
	}
	a.openDrafts()
	before := a.local.All()
	a.send()
	if !reflect.DeepEqual(before, a.local.All()) || a.composer.Get() != "TARGET" {
		t.Fatal("panel leaked send")
	}
	for _, st := range a.local.All() {
		if len(st.Queue) > 0 || strings.Contains(st.Draft, "replacement") {
			t.Fatal("unexpected mutation")
		}
	}
}
