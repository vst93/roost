package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// inventoryID is the durable name of a sidebar module in settings.
func inventoryID(kind inventoryKind) string { return sidebarPreferenceKey(kind) }

func parseInventoryID(id string) (inventoryKind, bool) {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "hermes":
		return inventoryHermes, true
	case "herdr":
		return inventoryHerdr, true
	case "history":
		return inventoryHistory, true
	}
	return 0, false
}

func defaultInventoryOrder() []inventoryKind {
	return []inventoryKind{inventoryHermes, inventoryHerdr, inventoryHistory}
}

// inventorySettingsFrom normalizes the saved order and hidden set. Missing or
// unknown ids fall back to the default order, and if every module was hidden
// the first module in the order stays visible: the window always has one list.
func inventorySettingsFrom(s store.Settings) ([]inventoryKind, map[inventoryKind]bool) {
	seen := map[inventoryKind]bool{}
	var order []inventoryKind
	for _, id := range s.InventoryOrder {
		if kind, ok := parseInventoryID(id); ok && !seen[kind] {
			seen[kind] = true
			order = append(order, kind)
		}
	}
	for _, kind := range defaultInventoryOrder() {
		if !seen[kind] {
			seen[kind] = true
			order = append(order, kind)
		}
	}
	hidden := map[inventoryKind]bool{}
	for _, id := range s.InventoryHidden {
		if kind, ok := parseInventoryID(id); ok {
			hidden[kind] = true
		}
	}
	visible := 0
	for _, kind := range order {
		if !hidden[kind] {
			visible++
		}
	}
	if visible == 0 {
		delete(hidden, order[0])
	}
	return order, hidden
}

func inventoryIDs(order []inventoryKind) []string {
	out := make([]string, len(order))
	for i, kind := range order {
		out[i] = inventoryID(kind)
	}
	return out
}

func inventoryHiddenIDs(order []inventoryKind, hidden map[inventoryKind]bool) []string {
	var out []string
	for _, kind := range order {
		if hidden[kind] {
			out = append(out, inventoryID(kind))
		}
	}
	return out
}

func inventoryVisibleIn(s store.Settings, kind inventoryKind) bool {
	_, hidden := inventorySettingsFrom(s)
	return !hidden[kind]
}

func inventoryHiddenChanged(before, after store.Settings) bool {
	_, old := inventorySettingsFrom(before)
	_, next := inventorySettingsFrom(after)
	for _, kind := range defaultInventoryOrder() {
		if old[kind] != next[kind] {
			return true
		}
	}
	return false
}

func (a *App) inventoryOrder() []inventoryKind {
	if a.settings == nil {
		return defaultInventoryOrder()
	}
	order, _ := inventorySettingsFrom(a.settings.Get())
	return order
}

func (a *App) inventoryVisible(kind inventoryKind) bool {
	if a.settings == nil {
		return true
	}
	return inventoryVisibleIn(a.settings.Get(), kind)
}

func (a *App) inventoryChoicesKey() string {
	return strings.Join(inventoryIDs(a.inventoryChoices()), ",")
}

func (a *App) ensureVisibleInventory() {
	if a.inventory == nil || a.inventoryVisible(a.inventory.Peek()) {
		return
	}
	choices := a.inventoryChoices()
	if len(choices) == 0 {
		return
	}
	a.setInventory(choices[0])
}

// moveInventoryTab swaps one module with its neighbour in the saved order.
// Reordering changes only the top bar; no connection is reopened.
func (a *App) moveInventoryTab(kind inventoryKind, delta int) {
	a.setSettings(func(s *store.Settings) {
		order, hidden := inventorySettingsFrom(*s)
		i := -1
		for j, k := range order {
			if k == kind {
				i = j
				break
			}
		}
		j := i + delta
		if i < 0 || j < 0 || j >= len(order) {
			return
		}
		order[i], order[j] = order[j], order[i]
		s.InventoryOrder = inventoryIDs(order)
		s.InventoryHidden = inventoryHiddenIDs(order, hidden)
	})
}

// setInventoryTabVisible hides or shows a module. Hiding the last visible
// module is refused here as well as disabled in the control.
func (a *App) setInventoryTabVisible(kind inventoryKind, visible bool) {
	a.setSettings(func(s *store.Settings) {
		order, hidden := inventorySettingsFrom(*s)
		if visible {
			delete(hidden, kind)
		} else {
			if hidden[kind] {
				return
			}
			count := 0
			for _, k := range order {
				if !hidden[k] {
					count++
				}
			}
			if count <= 1 {
				return
			}
			hidden[kind] = true
		}
		s.InventoryOrder = inventoryIDs(order)
		s.InventoryHidden = inventoryHiddenIDs(order, hidden)
	})
}

// applyInventoryVisibility reacts to a visibility change: hidden modules lose
// their connections (so their adapters stop polling, reading files or holding
// sockets), newly visible ones connect, and the active module falls back to the
// first visible one when it was hidden.
func (a *App) applyInventoryVisibility() {
	a.cancelSidebarSearch()
	a.sidebarSearch.hits = nil
	a.sidebarSearch.err = nil
	a.syncVisibleConnections()
	a.ensureVisibleInventory()
	a.discoverLocal()
}

func (a *App) syncVisibleConnections() {
	if a.client == nil || a.settings == nil {
		return
	}
	s := a.settings.Get()
	desired := map[core.SourceID]core.Source{}
	for _, src := range visibleEnabledSources(s, a.historyInstalled) {
		desired[src.ID] = src
	}
	for _, conn := range a.client.Conns() {
		if inventoryVisibleIn(s, inventoryOf(conn.Source.Kind)) {
			continue
		}
		a.detachSource(conn.Source)
	}
	for _, src := range desired {
		if _, ok := a.client.Conn(src.ID); !ok {
			a.client.Add(a.ctx, src, a.build)
		}
	}
}

func (a *App) detachSource(src core.Source) {
	if a.hasSel.Get() && a.selected.Get().Source == src.ID {
		a.showSessionList()
		if a.hasSel.Get() && a.selected.Get().Source == src.ID {
			a.hasSel.Set(false)
			a.selected.Set(core.SessionKey{})
		}
		if a.loadCancel != nil {
			a.loadCancel()
			a.loadCancel = nil
		}
		a.loadSeq++
		if !a.hasSel.Get() {
			a.transcript.Set(nil)
			a.clearPreview()
		}
	}
	a.client.Remove(src.ID)
}

// sidebarPreferenceFields is the Sidebar settings page: the top-bar module
// order and visibility. Each row is rebuilt when the saved order changes so
// the arrows and the last-visible guard follow the new state.
func (a *App) sidebarPreferenceFields(s store.Settings) {
	hint := ui.Text(S("settings.sidebarTabsHint")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.5))
	if a.phone() {
		hint.Style(style.Padding(0, Space12))
	}
	ui.DynamicOn(func() string {
		a.rev.Get()
		order, hidden := inventorySettingsFrom(a.settings.Get())
		var b strings.Builder
		for _, kind := range order {
			fmt.Fprintf(&b, "%s:%v;", inventoryID(kind), hidden[kind])
		}
		return b.String()
	}, func(_ string) {
		s := a.settings.Get()
		order, hidden := inventorySettingsFrom(s)
		visibleCount := 0
		for _, kind := range order {
			if !hidden[kind] {
				visibleCount++
			}
		}
		a.preferenceGroup(func() {
			ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
				for i, kind := range order {
					i, kind := i, kind
					label := inventoryLabel(kind)
					visible := !hidden[kind]
					ui.Row().Style(style.MinHeight(52), style.Padding(Space8, 0), style.Gap(Space8), style.Align(style.Center)).Children(func() {
						ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0))
						size := max(a.actionSize(), settingsControlHeight())
						bareIconSquare("arrow-up", fmt.Sprintf(S("settings.moveUpLabel"), label), size).Disabled(i == 0).OnClick(func() {
							a.moveInventoryTab(kind, -1)
						})
						bareIconSquare("arrow-down", fmt.Sprintf(S("settings.moveDownLabel"), label), size).Disabled(i == len(order)-1).OnClick(func() {
							a.moveInventoryTab(kind, 1)
						})
						disabled := visible && visibleCount <= 1
						a.settingsSwitchControl(label, visible, disabled, func(on bool) {
							a.setInventoryTabVisible(kind, on)
						})
					})
				}
			})
		})
	})
}
