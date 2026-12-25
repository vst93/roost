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
	allQueues := a.localQueues("")
	beforeQueues := append([]localQueue(nil), allQueues...)
	if len(allQueues) != 2 {
		t.Fatal("inventory inherited sidebar filter")
	}
	if got := a.filterLocalQueues(allQueues, "first h"); len(got) != 1 || got[0].key.Source != "H" || len(got[0].state.Queue) != 2 {
		t.Fatal("queue matching changed semantics", got)
	}
	if len(a.filterLocalQueues(allQueues, "  \t")) != 2 {
		t.Fatal("blank filter")
	}
	if !reflect.DeepEqual(allQueues, beforeQueues) {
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
	a := inventoryFilterApp(t)
	a.openQueues()
	a.queues.query.Set("missing")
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
	if !tt.HasText(S("queues.empty")) {
		t.Fatal("no-match explanation missing")
	}
	if err := tt.Click(S("localInventory.clear")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.queues.query.Get() != "" || !reflect.DeepEqual(before, a.local.All()) || a.selected.Get() != selected || a.composer.Get() != "CURRENT ONLY" || a.client != cl || !reflect.DeepEqual(a.sidebarNav, sidebar) || a.following.Get() != list {
		t.Fatal("clear changed state")
	}
	if tt.HasText(S("localInventory.clear")) {
		t.Fatal("clear remains after filter removed")
	}
	if st, err := os.Stat(file); err != nil || !st.IsDir() {
		t.Fatal("clear touched failed-write fixture")
	}
}
func TestLocalInventoryTypingUndoAndDetailReturn(t *testing.T) {
	a := inventoryFilterApp(t)
	a.openQueues()
	tt := ui.NewTester(a.View, 520, 460)
	tt.Frame()
	if err := tt.Click(S("queues.filter")); err != nil {
		t.Fatal(err)
	}
	tt.Type("same")
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("missing")
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := a.queues.query.Get(); got != "same" {
		t.Fatal("summary recreated query or lost Undo", got)
	}
	a.inspectOverviewQueue(a.queues, a.selected.Get(), 0, a.queueOf(a.selected.Get()))
	tt.Frame()
	a.closeQueueDetail()
	tt.Frame()
	if a.queues.query.Get() != "same" {
		t.Fatal("detail reset queue filter")
	}
}
func TestLocalInventoryEmptyUnknownAndTranslations(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		i18n.Set(lang)
		a.openQueues()
		tt := ui.NewTester(a.View, 520, 460)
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
		for _, key := range []string{"localInventory.clear", "queues.matches", "queues.none"} {
			if S(key) == key || S(key) == "" {
				t.Fatal("translation", lang, key)
			}
		}
	}
	i18n.Set(i18n.EN)
}
