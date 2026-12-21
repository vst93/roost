package app

import (
	"slices"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// The herdr list's order is Roost's own, kept beside the runtime's.
//
// herdr's order is workspace, then tab, then pane, and its panes inside one tab
// are arranged by geometry rather than by list order. A person dragging a row in
// this list means "this row, here" — not "move the workspace or tab this row
// happens to live in" — so the drop is recorded locally, as one ordered list of
// panes. The runtime's order is the fallback for any pane the saved list does not
// know yet (a new tab, a fresh split), and nothing is ever written back to herdr.
//
// Because the saved order is one total order over panes and the grouping is a
// view over that order, dragging a row inside a group only changes that row's
// place: the relative order of rows in every other group is unchanged.

// herdrOrderKey encodes a pane for the saved order. The separator matches the
// one the local session store uses, so a source and id cannot run together.
func herdrOrderKey(k core.SessionKey) string {
	return string(k.Source) + "\x00" + k.ID
}

// applyHerdrOrder lays the saved order over rows that are already in the
// runtime's order. Panes with no saved entry are inserted where the runtime has
// them: after the pane the runtime puts just before them.
func (a *App) applyHerdrOrder(rows []view.Row) []view.Row {
	if len(rows) < 2 || a.settings == nil {
		return rows
	}
	saved := a.settings.Get().HerdrOrder
	if len(saved) == 0 {
		return rows
	}
	rank := make(map[string]int, len(saved))
	for i, key := range saved {
		if _, seen := rank[key]; !seen {
			rank[key] = i
		}
	}
	var known []view.Row
	for _, row := range rows {
		if _, ok := rank[herdrOrderKey(row.Session.Key())]; ok {
			known = append(known, row)
		}
	}
	if len(known) == 0 {
		return rows
	}
	slices.SortStableFunc(known, func(x, y view.Row) int {
		return rank[herdrOrderKey(x.Session.Key())] - rank[herdrOrderKey(y.Session.Key())]
	})
	out := append([]view.Row(nil), known...)
	indexOf := make(map[string]int, len(rows))
	for i, row := range out {
		indexOf[herdrOrderKey(row.Session.Key())] = i
	}
	prev := ""
	for _, row := range rows {
		key := herdrOrderKey(row.Session.Key())
		if _, ok := indexOf[key]; ok {
			prev = key
			continue
		}
		at := 0
		if prev != "" {
			at = indexOf[prev] + 1
		}
		out = slices.Insert(out, at, row)
		for i := at; i < len(out); i++ {
			indexOf[herdrOrderKey(out[i].Session.Key())] = i
		}
		prev = key
	}
	return out
}

// markHerdrScreens tags every pane that shares its runtime tab with another
// pane: how many panes are on that screen and which one this is. Screens holding
// one pane keep zero, which is the same as "no mark".
func markHerdrScreens(rows []view.Row) {
	type screenKey struct {
		source core.SourceID
		tab    string
	}
	counts := map[screenKey]int{}
	for _, row := range rows {
		if row.Session.Tab == "" {
			continue
		}
		counts[screenKey{row.Session.Source, row.Session.Tab}]++
	}
	seen := map[screenKey]int{}
	for i := range rows {
		s := rows[i].Session
		if s.Tab == "" {
			continue
		}
		key := screenKey{s.Source, s.Tab}
		if counts[key] < 2 {
			continue
		}
		seen[key]++
		rows[i].ScreenSize = counts[key]
		rows[i].ScreenPart = seen[key]
	}
}

// herdrOrderedRows is every herdr pane in the order the list would show them
// without a grouping, which is the order a drag rewrites.
func (a *App) herdrOrderedRows() []view.Row {
	rows := a.orderedRows(a.inventoryGroups(a.groups()))
	slices.SortStableFunc(rows, func(x, y view.Row) int {
		return herdrRowOrder(x.Session, y.Session)
	})
	return normalizeHerdrSpaces(a.applyHerdrOrder(rows))
}

// saveHerdrOrder records a drag's result. The list is the whole order, so the
// drop only has to name where one row goes.
func (a *App) saveHerdrOrder(keys []core.SessionKey) {
	if a.settings == nil {
		return
	}
	encoded := make([]string, len(keys))
	for i, key := range keys {
		encoded[i] = herdrOrderKey(key)
	}
	a.setSettings(func(s *store.Settings) {
		s.HerdrOrder = encoded
	})
}
