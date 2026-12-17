package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func inventoryFilterApp(t *testing.T) *App {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	for _, source := range []core.SourceID{"H", "J"} {
		if err := a.local.Update(core.SessionKey{Source: source, ID: "same"}, func(s *store.SessionLocal) {
			s.Title = "Same name"
			s.Draft = "saved draft"
			s.Queue = []string{"first " + string(source), "other text"}
			s.QueuePaused = true
			s.QueueSending = true
			s.QueueWait = true
		}); err != nil {
			t.Fatal(err)
		}
	}
	a.selected.Set(core.SessionKey{Source: "H", ID: "same"})
	a.hasSel.Set(true)
	a.composer.Set("CURRENT ONLY")
	a.sidebarNav.query = "no sidebar match"
	return a
}
func TestLocalInventoryFilterCountsFromAllLocalState(t *testing.T) {
	a := inventoryFilterApp(t)
	allDrafts, allQueues := a.localDrafts(""), a.localQueues("")
	beforeDrafts, beforeQueues := append([]localDraft(nil), allDrafts...), append([]localQueue(nil), allQueues...)
	if len(allDrafts) != 2 || len(allQueues) != 2 {
		t.Fatal("inventory inherited sidebar filter")
	}
	if got := a.filterLocalDrafts(allDrafts, "CURRENT ONLY"); len(got) != 1 || got[0].key.Source != "H" || got[0].saved {
		t.Fatal("current composer not authoritative", got)
	}
	if got := a.filterLocalDrafts(allDrafts, "saved draft"); len(got) != 1 || got[0].key.Source != "J" {
		t.Fatal("old stored current draft leaked", got)
	}
	if got := a.filterLocalQueues(allQueues, "first h"); len(got) != 1 || got[0].key.Source != "H" || len(got[0].state.Queue) != 2 {
		t.Fatal("queue matching changed semantics", got)
	}
	if len(a.filterLocalDrafts(allDrafts, "  \t")) != 2 || len(a.filterLocalQueues(allQueues, "")) != 2 {
		t.Fatal("blank filter")
	}
	if !reflect.DeepEqual(allDrafts, beforeDrafts) || !reflect.DeepEqual(allQueues, beforeQueues) {
		t.Fatal("filter mutated inventory")
	}
	a.openQueues()
	a.queues.query.Set("first H")
	tt := ui.NewTester(a.View, 520, 460)
	tt.Frame()
	if !tt.HasText(fmt.Sprintf(S("queues.count"), 2, 4)) || !tt.HasText(fmt.Sprintf(S("queues.matches"), 1, 2, 2, 4)) {
		t.Fatal("matching message count is not whole matched queues")
	}
}
func TestLocalInventoryClearDoesNotPersistOrRetarget(t *testing.T) {
	for _, queues := range []bool{false, true} {
		t.Run(fmt.Sprint(queues), func(t *testing.T) {
			a := inventoryFilterApp(t)
			if queues {
				a.openQueues()
				a.queues.query.Set("missing")
			} else {
				a.openDrafts()
				a.drafts.query.Set("missing")
			}
			before, selected, sidebar, cl, list := a.local.All(), a.selected.Get(), a.sidebarNav, a.client, a.following.Get()
			file := a.local.Path()
			if err := os.Rename(file, file+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(file, 0700); err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTester(a.View, 520, 460)
			tt.Frame()
			label := "drafts.empty"
			if queues {
				label = "queues.empty"
			}
			if !tt.HasText(S(label)) {
				t.Fatal("no-match explanation missing")
			}
			if err := tt.Click(S("localInventory.clear")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if (queues && a.queues.query.Get() != "") || (!queues && a.drafts.query.Get() != "") || !reflect.DeepEqual(before, a.local.All()) || a.selected.Get() != selected || a.composer.Get() != "CURRENT ONLY" || a.client != cl || !reflect.DeepEqual(a.sidebarNav, sidebar) || a.following.Get() != list {
				t.Fatalf("clear changed: queries=%v/%v store=%v selection=%v composer=%q client=%v sidebar=%v list=%v", a.queues, a.drafts, reflect.DeepEqual(before, a.local.All()), a.selected.Get() == selected, a.composer.Get(), a.client == cl, reflect.DeepEqual(a.sidebarNav, sidebar), a.following.Get() == list)
			}
			if tt.HasText(S("localInventory.clear")) {
				t.Fatal("clear remains after filter removed")
			}
			if st, err := os.Stat(file); err != nil || !st.IsDir() {
				t.Fatal("clear touched failed-write fixture")
			}
		})
	}
}
func TestLocalInventoryTypingUndoAndDetailReturn(t *testing.T) {
	for _, queues := range []bool{false, true} {
		a := inventoryFilterApp(t)
		field := "drafts.filter"
		if queues {
			a.openQueues()
			field = "queues.filter"
		} else {
			a.openDrafts()
		}
		tt := ui.NewTester(a.View, 520, 460)
		tt.Frame()
		if err := tt.Click(S(field)); err != nil {
			t.Fatal(err)
		}
		tt.Type("same")
		tt.Frame()
		tt.Key(ui.Ctrl, ui.KeyA)
		tt.Type("missing")
		tt.Frame()
		tt.Key(ui.Ctrl, ui.KeyZ)
		tt.Frame()
		query := ""
		if queues {
			query = a.queues.query.Get()
		} else {
			query = a.drafts.query.Get()
		}
		if query != "same" {
			t.Fatal("summary recreated query or lost Undo", query)
		}
		if queues {
			a.inspectOverviewQueue(a.queues, a.selected.Get(), 0, a.queueOf(a.selected.Get()))
			tt.Frame()
			a.closeQueueDetail()
			tt.Frame()
			if a.queues.query.Get() != "same" {
				t.Fatal("detail reset queue filter")
			}
		} else {
			a.inspectDraft(a.localDrafts("same")[0])
			tt.Frame()
			if err := tt.Click(S("drafts.back")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if a.drafts.query.Get() != "same" {
				t.Fatal("detail reset draft filter")
			}
		}
	}
}
func TestLocalInventoryEmptyUnknownAndTranslations(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		i18n.Set(lang)
		a.openDrafts()
		tt := ui.NewTester(a.View, 520, 460)
		tt.Frame()
		if !tt.HasText(S("drafts.none")) {
			t.Fatal("empty inventory ambiguous")
		}
		a.openQueues()
		tt.Frame()
		if !tt.HasText(S("queues.none")) {
			t.Fatal("empty queues ambiguous")
		}
		if err := os.WriteFile(a.local.Path(), []byte("bad json"), 0600); err != nil {
			t.Fatal(err)
		}
		a.local = store.OpenLocal(filepath.Dir(a.local.Path()))
		if a.local.Err() == nil {
			t.Fatal("fixture not sealed")
		}
		a.queues.query.Set("x")
		tt.Frame()
		if tt.HasText(S("queues.none")) || tt.HasText(fmt.Sprintf(S("queues.count"), 0, 0)) {
			t.Fatal("unknown queues called empty")
		}
		a.openDrafts()
		a.drafts.query.Set("x")
		tt.Frame()
		if tt.HasText(S("drafts.none")) || tt.HasText(fmt.Sprintf(S("drafts.matches"), 0, 0)) || !tt.HasText(S("drafts.currentOnly")) {
			t.Fatal("unknown drafts given complete count")
		}
		for _, key := range []string{"localInventory.clear", "drafts.matches", "drafts.none", "queues.matches", "queues.none"} {
			if S(key) == key || S(key) == "" {
				t.Fatal("translation", lang, key)
			}
		}
	}
	i18n.Set(i18n.EN)
}
