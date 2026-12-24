package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestSidebarSettingsReordersHidesAndPersistsModules(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsAppearancePage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if got := a.inventoryChoices(); len(got) != 3 || got[0] != inventoryHerdr || got[1] != inventoryHermes || got[2] != inventoryHistory {
		t.Fatalf("default order = %v", got)
	}
	if err := tt.Click("Move Hermes up"); err != nil {
		t.Fatalf("move up: %v", err)
	}
	tt.Frame()
	if got := a.inventoryChoices(); len(got) != 3 || got[0] != inventoryHermes || got[1] != inventoryHerdr {
		t.Fatalf("reordered choices = %v", got)
	}
	sw, ok := tt.AccessByRole(ui.RoleSwitch, inventoryLabel(inventoryHistory))
	if !ok {
		t.Fatalf("history switch missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if a.inventoryVisible(inventoryHistory) {
		t.Fatal("history switch did not hide the module")
	}
	// Hide Hermes too: Herdr becomes the last visible module and its switch is
	// disabled; the handler also refuses to hide it.
	sw, ok = tt.AccessByRole(ui.RoleSwitch, inventoryLabel(inventoryHermes))
	if !ok {
		t.Fatal("hermes switch missing")
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if got := a.inventoryChoices(); len(got) != 1 || got[0] != inventoryHerdr {
		t.Fatalf("choices after hiding Hermes = %v", got)
	}
	last, ok := tt.AccessByRole(ui.RoleSwitch, inventoryLabel(inventoryHerdr))
	if !ok || !last.Disabled {
		t.Fatalf("last visible switch should be disabled: %+v", last)
	}
	a.setInventoryTabVisible(inventoryHerdr, false)
	if !a.inventoryVisible(inventoryHerdr) {
		t.Fatal("hiding the last module was allowed")
	}
	// Persistence: a reopened app keeps the order and hidden modules, and starts
	// on the first visible module.
	settings, err := store.Open(filepath.Dir(a.settings.Path()))
	if err != nil {
		t.Fatal(err)
	}
	reopened := New(nil, settings, a.local)
	defer reopened.Close()
	if got := reopened.inventoryChoices(); len(got) != 1 || got[0] != inventoryHerdr {
		t.Fatalf("reopened choices = %v", got)
	}
	if reopened.inventory.Get() != inventoryHerdr {
		t.Fatalf("reopened inventory = %v, want Herdr", reopened.inventory.Get())
	}
}

func TestDefaultInventoryOrderPutsHerdrFirstAndKeepsSavedOrder(t *testing.T) {
	order, hidden := inventorySettingsFrom(store.Settings{})
	if len(order) != 3 || order[0] != inventoryHerdr || order[1] != inventoryHermes || order[2] != inventoryHistory || len(hidden) != 0 {
		t.Fatalf("empty settings order = %v, hidden = %v", order, hidden)
	}
	order, _ = inventorySettingsFrom(store.Settings{InventoryOrder: []string{"hermes", "herdr", "history"}})
	if len(order) != 3 || order[0] != inventoryHermes || order[1] != inventoryHerdr || order[2] != inventoryHistory {
		t.Fatalf("saved order was changed: %v", order)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	if got := a.inventoryChoices(); len(got) != 3 || got[0] != inventoryHerdr {
		t.Fatalf("fresh app choices = %v, want Herdr first", got)
	}
	if a.inventory.Get() != inventoryHerdr {
		t.Fatalf("fresh app inventory = %v, want Herdr", a.inventory.Get())
	}
	a.setSettings(func(s *store.Settings) {
		s.InventoryOrder = []string{"hermes", "herdr", "history"}
		s.InventoryHidden = nil
	})
	if got := a.inventoryChoices(); len(got) != 3 || got[0] != inventoryHermes || got[1] != inventoryHerdr || got[2] != inventoryHistory {
		t.Fatalf("saved order choices = %v, want saved Hermes-first order", got)
	}
}

// A fresh window opens the leftmost visible module in the saved order, not
// always Hermes: hiding a module and reordering the rest must decide startup.
func TestStartupOpensLeftmostVisibleModule(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.setSettings(func(s *store.Settings) {
		s.InventoryOrder = []string{"history", "herdr", "hermes"}
		s.InventoryHidden = []string{"herdr"}
	})
	settings, err := store.Open(filepath.Dir(a.settings.Path()))
	if err != nil {
		t.Fatal(err)
	}
	reopened := New(nil, settings, a.local)
	defer reopened.Close()
	if reopened.inventory.Get() != inventoryHistory {
		t.Fatalf("startup inventory = %v, want the first visible module History", reopened.inventory.Get())
	}
	if reopened.sidebarNav.panel != reopened.inventoryFilters[inventoryHistory].panel {
		t.Fatal("the sidebar did not bind the startup module's own filters")
	}
}

func TestSidebarSettingsOrderDrivesTopSelector(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.setSettings(func(s *store.Settings) {
		s.InventoryOrder = []string{"history", "hermes", "herdr"}
		s.InventoryHidden = []string{"herdr"}
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var got []string
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleRadio && n.Bounds.W > 0 {
			got = append(got, n.Name)
		}
	}
	if len(got) != 2 || got[0] != "History" || got[1] != "Hermes" {
		t.Fatalf("top selector radios = %v, want History then Hermes", got)
	}
}

func TestHiddenModulesAreNotLoaded(t *testing.T) {
	s := store.Defaults()
	s.Sources = []core.Source{
		{ID: "h", Kind: core.KindHermes, Name: "Hermes"},
		{ID: "t", Kind: core.KindHerdrTUI, Name: "Herdr"},
		{ID: "c", Kind: core.KindClaude, Name: "Claude"},
	}
	s.InventoryHidden = []string{"hermes", "history"}
	visible := visibleEnabledSources(s, nil)
	if len(visible) != 1 || visible[0].ID != "t" {
		t.Fatalf("visible enabled sources = %+v, want only herdr", visible)
	}
}

type manySessionsFixture struct {
	sessions []core.Session
}

func (manySessionsFixture) Caps() core.Cap { return core.CapList | core.CapRead }
func (manySessionsFixture) Close() error   { return nil }
func (manySessionsFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f manySessionsFixture) List(context.Context) ([]core.Session, error) {
	return f.sessions, nil
}

func TestSelectingARowKeepsSidebarScrollInEveryInventory(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind core.SourceKind
		inv  inventoryKind
	}{
		{"hermes", core.KindHermes, inventoryHermes},
		{"herdr", core.KindHerdrTUI, inventoryHerdr},
		{"history", core.KindClaude, inventoryHistory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestNoSource(t)
			t.Cleanup(a.client.Close)
			rows := make([]core.Session, 40)
			for i := range rows {
				rows[i] = core.Session{
					ID: "s" + itoa(i), Title: "Session " + itoa(i), Status: core.StatusIdle,
					Runtime: "tui", Workspace: "w1", WorkspaceLabel: "Roost",
					Tab: "w1:t1", TabLabel: "Tab", PaneOrder: i, TerminalID: "term" + itoa(i),
				}
			}
			a.client.Add(t.Context(), core.Source{ID: "src", Kind: tc.kind, Name: "Source"}, func(core.Source) (adapter.Adapter, error) {
				return manySessionsFixture{sessions: rows}, nil
			})
			waitSessions(t, a)
			a.setInventory(tc.inv)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			if a.sidebarList == nil {
				t.Fatal("no sidebar list")
			}
			a.sidebarList.ScrollTo(20, style.Start)
			tt.Frame()
			before, _ := a.sidebarList.Visible()
			if before < 10 {
				t.Fatalf("fixture did not scroll: first visible = %d", before)
			}
			items := a.sidebarItems()
			var target sidebarItem
			for idx := max(before, 0); idx < len(items); idx++ {
				if !items[idx].header && items[idx].row.Session.ID != "" {
					target = items[idx]
					break
				}
			}
			if target.row.Session.ID == "" {
				t.Fatal("target row missing")
			}
			label := sidebarRowLabel(target.row, a.sourceName(target.row.Session.Source))
			row, ok := tt.AccessByRole(ui.RoleButton, label)
			if !ok {
				t.Fatalf("target row %q not visible: %v", label, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
			tt.Frame()
			if !a.hasSel.Get() || a.selected.Get().ID != target.row.Session.ID {
				t.Fatalf("click selected %+v, want %s", a.selected.Get(), target.row.Session.ID)
			}
			after, _ := a.sidebarList.Visible()
			if after == 0 || absInt(after-before) > 2 {
				t.Fatalf("sidebar jumped after selecting: first visible %d -> %d", before, after)
			}
		})
	}
}
