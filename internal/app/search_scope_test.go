package app

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type scopeSearchFixture struct{ testFixture }

func (scopeSearchFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSearch
}
func (scopeSearchFixture) Search(context.Context, string, int) ([]core. // Completion tests are synchronous: do not launch a real async query merely
	// to race an expected callback against the headless test's UI state.
	SearchHit, error) {
	panic("metadata-only scope must never call transcript search")
}
func searchScopeTestApp(t *testing.T) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes, Name: "Same name"}, func(core.Source) (adapter.Adapter, error) {
			return scopeSearchFixture{}, nil
		})
	}
	a.client.Add(t.Context(), core.Source{ID: "R", Kind: core.KindClaude}, func(core.Source) (adapter.Adapter, error) {
		return testFixture{}, nil
	})
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 9 && time.Now().Before(until) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 9 {
		t.Fatal("missing fixture")
	}
	s := a.settings.Get()
	for _, conn := range a.client.Conns() {
		s.Sources = append(s.Sources, conn.Source)
	}
	s.Sources = append(s.Sources, core.Source{ID: "disabled", Name: "Same name", Kind: core.KindHermes})
	s.Access = map[core.SourceID]store.SourceAccess{"disabled": {Disabled: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.setInventory(inventoryHermes)
	return a
}

type searchCallLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *searchCallLog) add(call string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, call)
}

func (l *searchCallLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.calls...)
}

type searchProbeFixture struct {
	testFixture
	log *searchCallLog
	id  string
}

func (f searchProbeFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSearch
}

func (f searchProbeFixture) Search(ctx context.Context, query string, limit int) ([]core.SearchHit, error) {
	if f.log != nil {
		f.log.add(f.id + ":" + query)
	}
	return []core.SearchHit{{Session: "recent", Event: "e1", Snippet: "needle in " + f.id}}, nil
}

func searchableScopeApp(t *testing.T, log *searchCallLog) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	for _, id := range []core.SourceID{"A", "B"} {
		id := id
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes, Name: "Same name"}, func(core.Source) (adapter.Adapter, error) {
			return searchProbeFixture{log: log, id: string(id)}, nil
		})
	}
	waitSessions(t, a)
	a.setInventory(inventoryHermes)
	return a
}

func waitSidebarSearch(t *testing.T, a *App) {
	t.Helper()
	for i := 0; i < 600; i++ {
		a.drainPending()
		if !a.sidebarSearch.searching {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the sidebar search never settled")
}

func TestSidebarSearchMetadataStaysInInventoryAndDoesNotChangeDraft(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "B", ID: "recent"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("CURRENT")
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "CURRENT"
		s.Queue = []string{"UNKNOWN"}
		s.QueueSending = true
		s.QueuePaused = true
	})
	before := a.local.All()
	a.sidebarNav.query = "recent"
	if items := a.sidebarSearchResultItems(); len(items) != 2 {
		t.Fatalf("Hermes metadata matches = %d, want one per connected source", len(items))
	}
	a.sidebarNav.sources.Set([]core.SourceID{"A"})
	if items := a.sidebarSearchResultItems(); len(items) != 1 || items[0].row.Session.Source != "A" {
		t.Fatalf("source scope results = %+v", items)
	}
	a.sidebarNav.sources.Set(nil)
	a.sidebarNav.query = "same name"
	if items := a.sidebarSearchResultItems(); len(items) != 6 {
		t.Fatalf("source-name matches = %d, want 6", len(items))
	}
	a.sidebarNav.query = "Pending"
	if items := a.sidebarSearchResultItems(); len(items) != 2 {
		t.Fatalf("history inventory leaked into Hermes search: %+v", items)
	}
	a.setInventory(inventoryHistory)
	a.sidebarNav.query = "Pending"
	if items := a.sidebarSearchResultItems(); len(items) != 1 || items[0].row.Session.Source != "R" {
		t.Fatalf("history search = %+v", items)
	}
	a.send()
	if a.selected.Get() != k || a.composer.Get() != "CURRENT" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("search changed current target/draft")
	}
}

func TestSidebarSearchRequestsOnlyScopedSources(t *testing.T) {
	log := &searchCallLog{}
	a := searchableScopeApp(t, log)
	a.sidebarNav.sources.Set([]core.SourceID{"A"})
	a.setSidebarQuery("needle")
	waitSidebarSearch(t, a)
	if calls := log.snapshot(); len(calls) != 1 || calls[0] != "A:needle" {
		t.Fatalf("searched %v, want only A", calls)
	}
	if len(a.sidebarSearch.hits) != 1 || a.sidebarSearch.hits[0].session.Source != "A" || a.sidebarSearch.hits[0].snippet != "needle in A" {
		t.Fatalf("hits = %+v", a.sidebarSearch.hits)
	}
	items := a.sidebarSearchResultItems()
	if len(items) != 1 || items[0].searchSnippet != "needle in A" {
		t.Fatalf("result items = %+v", items)
	}
	a.setSidebarQuery("")
}

func TestSidebarSearchCancelsStaleCompletion(t *testing.T) {
	log := &searchCallLog{}
	a := searchableScopeApp(t, log)
	called := false
	a.sidebarSearch.cancel = func() { called = true }
	seq := a.sidebarSearch.seq
	a.sidebarSearch.searching = true
	a.cancelSidebarSearch()
	if !called || a.sidebarSearch.searching || a.sidebarSearch.seq <= seq {
		t.Fatal("cancelling did not stop the in-flight search")
	}
	oldSeq := seq
	a.sidebarNav.query = "needle"
	a.appendSidebarSearch(a.client, oldSeq, client.SearchUpdate{Source: "A", Hits: []core.SearchHit{{Session: "A\x00recent", Event: "4"}}})
	if len(a.sidebarSearch.hits) != 0 {
		t.Fatal("stale completion merged after cancellation")
	}
}
