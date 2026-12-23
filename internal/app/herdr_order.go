package app

import (
	"cmp"
	"slices"
	"strings"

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
	if a.settings == nil {
		return rows
	}
	return applySavedOrder(rows, a.settings.Get().HerdrOrder)
}

// applySavedOrder is the one implementation of a saved order laid over rows in
// their fallback order, shared by the flat list and each grouping's groups.
func applySavedOrder(rows []view.Row, saved []string) []view.Row {
	if len(rows) < 2 || len(saved) == 0 {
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
//
// herdr distinguishes the two ways a workspace holds several panes by tab id:
// split panes share one tab (and herdr's pane.layout lists their splits), while
// tabs created in the same workspace have distinct tab ids and one pane each.
// Keying on workspace and tab therefore gives the same-screen rail only to a
// split screen, never to separate tabs under one workspace.
func markHerdrScreens(rows []view.Row) {
	type screenKey struct {
		source    core.SourceID
		workspace string
		tab       string
	}
	counts := map[screenKey]int{}
	for _, row := range rows {
		if row.Session.Tab == "" {
			continue
		}
		counts[screenKey{row.Session.Source, row.Session.Workspace, row.Session.Tab}]++
	}
	seen := map[screenKey]int{}
	for i := range rows {
		s := rows[i].Session
		if s.Tab == "" {
			continue
		}
		key := screenKey{s.Source, s.Workspace, s.Tab}
		if counts[key] < 2 {
			continue
		}
		seen[key]++
		rows[i].ScreenSize = counts[key]
		rows[i].ScreenPart = seen[key]
	}
}

// markHerdrScreenRuns records how many of a screen's panes are adjacent in the
// final grouped list. A run covering every pane draws one solid connector; a
// run that holds only part of a screen (a kind grouping that put an agent pane
// in Agents and its shell sibling in Shells) also records the peer titles and
// which way they sit, so the row can say where its missing panes are.
func markHerdrScreenRuns(items []sidebarItem) {
	type screenOcc struct {
		idx   int
		title string
	}
	byScreen := map[workspaceKey][]screenOcc{}
	for i, it := range items {
		if it.row.Session.ID == "" || it.row.ScreenSize < 2 {
			continue
		}
		title := strings.TrimSpace(it.row.Title)
		if title == "" {
			title = strings.TrimSpace(it.row.Session.Title)
		}
		if title == "" {
			title = it.row.Session.ID
		}
		key := herdrBlockKey(it.row.Session)
		byScreen[key] = append(byScreen[key], screenOcc{idx: i, title: title})
	}
	for i := 0; i < len(items); {
		if items[i].row.Session.ID == "" || items[i].row.ScreenSize < 2 {
			i++
			continue
		}
		key := herdrBlockKey(items[i].row.Session)
		j := i + 1
		for j < len(items) && items[j].row.Session.ID != "" && items[j].row.ScreenSize > 1 &&
			herdrBlockKey(items[j].row.Session) == key {
			j++
		}
		run := j - i
		peers := []string{}
		above, below := false, false
		for _, occ := range byScreen[key] {
			if occ.idx >= i && occ.idx < j {
				continue
			}
			peers = append(peers, occ.title)
			if occ.idx < i {
				above = true
			} else {
				below = true
			}
		}
		dir := 0
		if above && !below {
			dir = -1
		} else if below && !above {
			dir = 1
		}
		for k := i; k < j; k++ {
			items[k].row.ScreenRunSize = run
			items[k].row.ScreenRunPart = k - i + 1
			if len(peers) > 0 {
				items[k].row.ScreenPeers = append([]string(nil), peers...)
				items[k].row.ScreenPeerDir = dir
			}
		}
		i = j
	}
}

// herdrGroupingName keys the saved per-view orders in settings, so each
// grouping keeps its own group order and within-group row order.
func herdrGroupingName(grouping int) string {
	switch grouping {
	case groupWorkspace:
		return "workspace"
	case groupPaneType:
		return "paneType"
	case groupSource:
		return "source"
	}
	return ""
}

// herdrGroupPersistKey names one group in a grouping view's saved state.
func herdrGroupPersistKey(grouping int, k workspaceKey) string {
	switch grouping {
	case groupWorkspace:
		if k.source != "" {
			return "host:" + string(k.source)
		}
		return "workspace:" + k.id
	case groupPaneType:
		return k.id
	case groupSource:
		return "host:" + string(k.source)
	}
	return ""
}

// orderHerdrGroups puts groups in the saved order of this grouping view;
// groups the saved order does not know keep the order they first appeared in.
func (a *App) orderHerdrGroups(grouping int, keys []workspaceKey) []workspaceKey {
	if len(keys) < 2 || a.settings == nil {
		return keys
	}
	prefs := a.settings.Get().HerdrGrouping[herdrGroupingName(grouping)]
	if len(prefs.Order) == 0 {
		return keys
	}
	rank := make(map[string]int, len(prefs.Order))
	for i, key := range prefs.Order {
		if _, seen := rank[key]; !seen {
			rank[key] = i
		}
	}
	out := append([]workspaceKey(nil), keys...)
	slices.SortStableFunc(out, func(x, y workspaceKey) int {
		rx, okx := rank[herdrGroupPersistKey(grouping, x)]
		ry, oky := rank[herdrGroupPersistKey(grouping, y)]
		switch {
		case okx && oky:
			return cmp.Compare(rx, ry)
		case okx:
			return -1
		case oky:
			return 1
		}
		return 0
	})
	return out
}

// orderHerdrGroupRows lays a group's own saved row order over the rows it
// holds, leaving the fallback order for rows the saved list does not name.
func (a *App) orderHerdrGroupRows(grouping int, group workspaceKey, rows []view.Row) []view.Row {
	if len(rows) < 2 || a.settings == nil {
		return rows
	}
	prefs := a.settings.Get().HerdrGrouping[herdrGroupingName(grouping)]
	if len(prefs.Rows) == 0 {
		return rows
	}
	return applySavedOrder(rows, prefs.Rows[herdrGroupPersistKey(grouping, group)])
}

// updateHerdrGrouping replaces one grouping view's saved prefs.
func (a *App) updateHerdrGrouping(mode string, fn func(*store.HerdrGroupingPrefs)) {
	if mode == "" || a.settings == nil {
		return
	}
	a.setSettings(func(s *store.Settings) {
		if s.HerdrGrouping == nil {
			s.HerdrGrouping = map[string]store.HerdrGroupingPrefs{}
		}
		prefs := s.HerdrGrouping[mode]
		if prefs.Rows != nil {
			rows := make(map[string][]string, len(prefs.Rows))
			for k, v := range prefs.Rows {
				rows[k] = append([]string(nil), v...)
			}
			prefs.Rows = rows
		}
		fn(&prefs)
		s.HerdrGrouping[mode] = prefs
	})
}

// saveHerdrGroupOrder records the order of the groups in one grouping view.
func (a *App) saveHerdrGroupOrder(grouping int, keys []workspaceKey) {
	mode := herdrGroupingName(grouping)
	if mode == "" {
		return
	}
	order := make([]string, len(keys))
	for i, key := range keys {
		order[i] = herdrGroupPersistKey(grouping, key)
	}
	a.updateHerdrGrouping(mode, func(p *store.HerdrGroupingPrefs) {
		p.Order = order
	})
}

// saveHerdrGroupRowOrder records the row order inside one group, without
// touching any other group or the flat list's own order.
func (a *App) saveHerdrGroupRowOrder(grouping int, group workspaceKey, rows []view.Row) {
	mode := herdrGroupingName(grouping)
	if mode == "" {
		return
	}
	keys := make([]string, len(rows))
	for i, row := range rows {
		keys[i] = herdrOrderKey(row.Session.Key())
	}
	groupKey := herdrGroupPersistKey(grouping, group)
	a.updateHerdrGrouping(mode, func(p *store.HerdrGroupingPrefs) {
		if p.Rows == nil {
			p.Rows = map[string][]string{}
		}
		p.Rows[groupKey] = keys
	})
}

// herdrOrderedRows is every herdr pane in the order the list would show them
// without a grouping, which is the order a drag rewrites.
func (a *App) herdrOrderedRows() []view.Row {
	rows := a.orderedRows(a.inventoryGroups(a.groups()))
	slices.SortStableFunc(rows, func(x, y view.Row) int {
		return herdrRowOrder(x.Session, y.Session)
	})
	return normalizeHerdrBlocks(a.applyHerdrOrder(rows))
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
