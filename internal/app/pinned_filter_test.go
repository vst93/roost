package app

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"os"
	"reflect"
	"testing"
)

func pinnedFilterKeys(a *App) []core. // native checkbox keyboard toggle
	// No headless asynchronous history callback; next-needs still runs exact
	// navigation and draft preservation, independent of these local filters.
	SessionKey {
	var keys []core.SessionKey
	for _, group := range a.filteredGroups() {
		for _, row := range group.Rows {
			keys = append(keys, row.Session.Key())
		}
	}
	return keys
}
func TestPinnedFilterCompositionAndNoSelectionMutation(t *testing.T) {
	a := searchScopeTestApp(t)
	need := core.SessionKey{Source: "A", ID: "need"}
	pin := core.SessionKey{Source: "A", ID: "pin"}
	other := core.SessionKey{Source: "B", ID: "pin"}
	for _, k := range []core.SessionKey{need, pin, other} {
		a.local.Update(k, func(s *store.SessionLocal) {
			s.Pinned = true
		})
	}
	a.local.Update(pin, func(s *store.SessionLocal) {
		s.Draft = "PINNED DRAFT"
		s.Unread = 2
	})
	a.selected.Set(core.SessionKey{Source: "A", ID: "recent"})
	a.hasSel.Set(true)
	a.composer.Set("UNSAVED")
	before, selected, sessions := a.local.All(), a.selected.Get(), a.client.Sessions()
	a.sidebarNav.pinned.Set(true)
	if got := pinnedFilterKeys(a); !reflect.DeepEqual(got, []core.SessionKey{need, pin, other}) {
		t.Fatal("needs priority/source pin isolation", got)
	}
	a.sidebarNav.drafts.Set(true)
	a.sidebarNav.query = "older"
	a.sidebarNav.filter = statusUnread
	if got := pinnedFilterKeys(a); !reflect.DeepEqual(got, []core.SessionKey{pin}) {
		t.Fatal("AND composition", got)
	}
	a.sidebarNav.sources.Set([]core.SourceID{"B"})
	if len(pinnedFilterKeys(a)) != 0 {
		t.Fatal("source combination widened")
	}
	a.sidebarNav.sources.Set([]core.SourceID{"A"})
	if a.selected.Get() != selected || a.composer.Get() != "UNSAVED" || !reflect.DeepEqual(before, a.local.All()) || !reflect.DeepEqual(sessions, a.client.Sessions()) {
		t.Fatal("filter mutated selection/input/local/runtime")
	}
	if len(a.needsSessions()) != 3 {
		t.Fatal("next-needs inventory narrowed")
	}
	a.resetSidebarFilters()
	if a.sidebarNav.pinned.Get() || a.sidebarNav.drafts.Get() || len(a.sidebarNav.sources.Get()) != 0 || a.sidebarNav.query != "" || a.sidebarNav.filter != statusAny || len(pinnedFilterKeys(a)) != 6 {
		t.Fatal("reset incomplete")
	}
}
func TestPinnedFilterKeyboardShortWindowAndNextNeeds(t *testing.T) {
	a := focusTestApp(t)
	a.composer.Set("KEPT CURRENT")
	a.local.Update(a.selected.Get(), func(s *store.SessionLocal) {
		s.Draft = a.composer.Get()
	})
	a.local.Update(core.SessionKey{Source: "H", ID: "pin"}, func(s *store.SessionLocal) {
		s.Pinned = true
	})
	before := a.local.All()
	tt := ui.NewTester(func() {
		a.sidebarToolbar(inventoryHermes)
		a.sidebarControls()
	}, 288, 460)
	tt.Frame()
	if _, ok := tt.Find(S("sidebar.pinnedOnly")); ok {
		t.Fatal("collapsed short filters exposed")
	}
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(S("sidebar.pinnedOnly")); err != nil {
		t.Fatal(err)
	}
	if !a.sidebarNav.pinned.Get() || a.sidebarNav.drafts.Get() || !reflect.DeepEqual(before, a.local.All()) || a.composer.Get() != "KEPT CURRENT" {
		t.Fatal("checkbox mutated unrelated state")
	}
	tt.Key(0, ui.KeySpace)
	if a.sidebarNav.pinned.Get() {
		t.Fatal("keyboard toggle failed")
	}
	a.sidebarNav.pinned.Set(true)
	a.sidebarNav.drafts.Set(true)
	a.sidebarNav.query = "no-match"
	a.refresh()
	tt.Frame()
	if n := countNamed(tt, fmt.Sprintf(S("sidebar.countLabel"), "0 / 3")); n != 1 {
		t.Fatalf("the heading does not count an empty result once (%d nodes)", n)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	cancel()
	a.ctx = ctx
	a.nextNeeds()
	if a.selected.Get() != (core.SessionKey{Source: "H", ID: "need"}) || a.sidebarNav.pinned.Get() || a.sidebarNav.drafts.Get() || a.sidebarNav.query != "" || a.local.Get(core.SessionKey{Source: "H", ID: "recent"}).Draft != "KEPT CURRENT" {
		t.Fatal("next needs trapped by pinned filter or lost draft")
	}
}
func TestPinnedFilterTracksOnlySuccessfulPinSaves(t *testing.T) {
	a := focusTestApp(t)
	k := core.SessionKey{Source: "H", ID: "pin"}
	a.togglePinned(k)
	a.sidebarNav.pinned.Set(true)
	if got := pinnedFilterKeys(a); !reflect.DeepEqual(got, []core.SessionKey{k}) {
		t.Fatal("successful pin missing", got)
	}
	file := a.local.Path()
	if err := os.Rename(file, file+".saved"); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(file, 0700)
	a.togglePinned(k)
	if len(pinnedFilterKeys(a)) != 1 || !a.local.Get(k).Pinned {
		t.Fatal("failed save removed pinned result")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	a.togglePinned(k)
	if len(pinnedFilterKeys(a)) != 0 || a.local.Get(k).Pinned {
		t.Fatal("successful unpin not reflected")
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		if S("sidebar.pinnedOnly") == "sidebar.pinnedOnly" || S("sidebar.pinnedOnly") == "" {
			t.Fatal("missing translation", lang)
		}
	}
	i18n.Set(i18n.EN)
}
