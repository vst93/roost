package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

const (
	searchLimit        = 60
	searchHistoryLimit = 8
)

type searchHit struct {
	session core.SessionKey
	title   string
	snippet string
	source  string
	event   string
}

type searchHitKey struct {
	session core.SessionKey
	event   string
}

func (h searchHit) key() searchHitKey { return searchHitKey{h.session, h.event} }

// sidebarSearchState is the session-list search: title/metadata filtering is
// synchronous, and transcript matches arrive incrementally from the sources
// the current inventory and filters already show.
type sidebarSearchState struct {
	hits             []searchHit
	searching        bool
	completed, total int
	err              error
	capped           bool
	seq              int
	cancel           context.CancelFunc
	choice           int
	history          []string
}

func splitHit(s string) (core.SourceID, string) {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return core.SourceID(s[:i]), s[i+1:]
		}
	}
	return "", s
}

func (a *App) sourceName(id core.SourceID) string {
	return view.SourceLabel(a.sourceOf(id))
}

// sidebarSearchStatus is the one line above the results that says what the
// transcript search is doing, or why it stopped.
func (a *App) sidebarSearchStatus() (text string, busy, retry bool) {
	if a.sidebarSearch.searching {
		if a.sidebarSearch.total > 0 {
			return fmt.Sprintf(S("palette.progress"), a.sidebarSearch.completed, a.sidebarSearch.total), true, false
		}
		return S("palette.searching"), true, false
	}
	if a.sidebarSearch.err != nil {
		return S("palette.failed"), false, true
	}
	if a.sidebarSearch.capped && len(a.sidebarSearch.hits) > 0 {
		return fmt.Sprintf(S("palette.capped"), searchLimit), false, false
	}
	return "", false, false
}

func (a *App) cancelSidebarSearch() {
	if a.sidebarSearch.cancel != nil {
		a.sidebarSearch.cancel()
		a.sidebarSearch.cancel = nil
	}
	a.sidebarSearch.seq++
	a.sidebarSearch.searching = false
}

func (a *App) runSidebarSearch(query string) {
	a.cancelSidebarSearch()
	a.sidebarSearch.hits = nil
	a.sidebarSearch.err = nil
	a.sidebarSearch.capped = false
	a.sidebarSearch.completed, a.sidebarSearch.total = 0, 0
	a.sidebarSearch.choice = 0
	query = strings.TrimSpace(query)
	if query == "" {
		a.refresh()
		return
	}
	allowed := a.sidebarSearchScopeKeys()
	ids := a.sidebarSearchSourceIDs(allowed)
	if len(ids) == 0 {
		a.refresh()
		return
	}
	cl, seq := a.client, a.sidebarSearch.seq
	a.sidebarSearch.searching = true
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	a.sidebarSearch.cancel = cancel
	a.refresh()
	go func() {
		defer cancel()
		err := cl.SearchProgressSources(ctx, ids, query, searchLimit, func(batch client.SearchUpdate) {
			a.update(func() { a.appendSidebarSearch(cl, seq, batch) })
		})
		a.update(func() { a.finishSidebarSearch(cl, seq, err) })
	}()
}

func (a *App) sidebarSearchScopeKeys() map[core.SessionKey]bool {
	allowed := map[core.SessionKey]bool{}
	for _, group := range a.filterSidebarGroupsQuery(a.inventoryGroups(a.groups()), "") {
		for _, row := range group.Rows {
			allowed[row.Session.Key()] = true
		}
	}
	return allowed
}

func (a *App) sidebarSearchSourceIDs(allowed map[core.SessionKey]bool) []core.SourceID {
	seen := map[core.SourceID]bool{}
	var ids []core.SourceID
	for key := range allowed {
		if seen[key.Source] {
			continue
		}
		seen[key.Source] = true
		conn, ok := a.client.Conn(key.Source)
		if !ok || conn.State != client.StateConnected {
			continue
		}
		if _, ok := conn.Adapter.(adapter.Searcher); ok {
			ids = append(ids, key.Source)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (a *App) appendSidebarSearch(cl *client.Client, seq int, batch client.SearchUpdate) {
	if a.client != cl || a.sidebarSearch.seq != seq || !a.sidebarSearch.searching {
		return
	}
	a.sidebarSearch.completed, a.sidebarSearch.total = batch.Completed, batch.Total
	a.sidebarSearch.err = errors.Join(a.sidebarSearch.err, batch.Err)
	if len(batch.Hits) >= searchLimit {
		a.sidebarSearch.capped = true
	}
	a.mergeSidebarSearchHits(cl, batch.Hits)
}

func (a *App) finishSidebarSearch(cl *client.Client, seq int, err error) {
	if a.client != cl || a.sidebarSearch.seq != seq {
		return
	}
	a.sidebarSearch.cancel = nil
	a.sidebarSearch.searching = false
	a.sidebarSearch.err = errors.Join(a.sidebarSearch.err, err)
	a.refresh()
}

func (a *App) mergeSidebarSearchHits(cl *client.Client, found []core.SearchHit) {
	seen := map[searchHitKey]bool{}
	for _, h := range a.sidebarSearch.hits {
		seen[h.key()] = true
	}
	for _, f := range found {
		src, id := splitHit(f.Session)
		k := core.SessionKey{Source: src, ID: id}
		s, ok := cl.Session(k)
		if !ok || a.sessionInventoryKind(s) != a.inventory.Peek() {
			continue
		}
		if a.inventory.Peek() == inventoryHistory && a.historyHostOfSession(s) != a.activeHistoryHostID() {
			continue
		}
		h := searchHit{session: k, title: a.sessionTitle(s), snippet: f.Snippet, source: a.sourceName(src), event: f.Event}
		if seen[h.key()] {
			continue
		}
		seen[h.key()] = true
		a.sidebarSearch.hits = append(a.sidebarSearch.hits, h)
	}
}

func (a *App) rememberSidebarSearch(query string) {
	query = strings.TrimSpace(query)
	if query == "" {
		return
	}
	history := []string{query}
	for _, old := range a.sidebarSearch.history {
		if old != query && len(history) < searchHistoryLimit {
			history = append(history, old)
		}
	}
	a.sidebarSearch.history = history
}

func (a *App) clearSidebarSearchHistory() {
	a.sidebarSearch.history = nil
}

func (a *App) setSidebarQuery(query string) {
	a.ensureSidebarSignals()
	if a.sidebarNav.query == query && (a.sidebarNav.querySig == nil || a.sidebarNav.querySig.Peek() == query) {
		return
	}
	a.sidebarNav.query = query
	if a.sidebarNav.querySig != nil && a.sidebarNav.querySig.Peek() != query {
		a.sidebarNav.querySig.Set(query)
	}
	a.sidebarSearch.choice = 0
	a.sidebarScrollAnchor = ""
	a.runSidebarSearch(query)
	a.saveSidebarPreferences(false)
}

func (a *App) focusSidebarSearch() {
	if a.screen.Get() == ScreenSettings {
		return
	}
	if !a.wideLayout && (a.hasSel.Get() || a.termOpen.Get()) {
		a.showSessionList()
	}
	if a.sidebarSearchFieldEl != nil {
		a.sidebarSearchFieldEl.Focus()
		return
	}
	a.focusSidebarSearchPending = true
	a.refresh()
}

func (a *App) sidebarSearchPlaceholder(kind inventoryKind) string {
	switch kind {
	case inventoryHerdr:
		return S("sidebar.searchPanes")
	case inventoryHistory:
		return S("sidebar.searchHistory")
	}
	return S("sidebar.searchSessions")
}

func (a *App) sidebarSearchField(kind inventoryKind) {
	a.ensureSidebarSignals()
	q := a.sidebarNav.querySig
	if q == nil {
		q = ui.NewSignal(a.sidebarNav.query)
		a.sidebarNav.querySig = q
	}
	radius, padSide := RadiusControl, Space8
	if a.phone() {
		radius, padSide = RadiusPill, Space12
	}
	field := ui.Row().Key("sidebar-search-field").Style(
		style.Grow(1),
		style.MinWidth(0),
		style.Height(a.actionSize()),
		style.MinHeight(a.actionSize()),
		style.Gap(Space8),
		style.Padding(0, padSide),
		style.Align(style.Center),
		style.Radius(radius),
		style.BorderWidth(1),
		style.BorderColor(a.pal.fieldRim()),
		style.FocusVisible(style.BorderColor(a.pal.AccentText)),
	).Material(a.pal.controlGlass())
	field.Children(func() {
		ui.Icon(icon("search")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
		in := a.textInput(q)
		in.Placeholder(a.sidebarSearchPlaceholder(kind)).Label(S("header.search"))
		in.Element = in.Element.Style(style.Height(a.actionSize()), style.FontSize(FontBodySm), style.Padding(0), style.Grow(1), style.MinWidth(0), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
		a.sidebarSearchFieldEl = in
		ui.OnCleanup(func() {
			if a.sidebarSearchFieldEl == in {
				a.sidebarSearchFieldEl = nil
			}
		})
		if a.focusSidebarSearchPending {
			a.focusSidebarSearchPending = false
			in.Focus()
		}
		last := q.Peek()
		ui.Watch(func() string { return q.Get() }, func(v, _ string) {
			if v == last || v == a.sidebarNav.query {
				last = v
				return
			}
			last = v
			a.sidebarNav.query = v
			a.sidebarSearch.choice = 0
			a.runSidebarSearch(v)
			a.saveSidebarPreferences(false)
		})
		in.OnTextKey(func(k ui.TextKey) bool {
			if a.handleShortcutKey(k.Mods, k.Key) {
				return true
			}
			switch k.Key {
			case ui.KeyEscape:
				if strings.TrimSpace(q.Peek()) != "" {
					a.rememberSidebarSearch(q.Peek())
					a.setSidebarQuery("")
					in.Focus()
				}
				return true
			case ui.KeyDown:
				a.moveSidebarSearchChoice(1)
				return true
			case ui.KeyUp:
				a.moveSidebarSearchChoice(-1)
				return true
			case ui.KeyEnter:
				if a.chooseSidebarSearch() {
					return true
				}
				a.rememberSidebarSearch(q.Peek())
				return true
			}
			return false
		})
		if a.phone() {
			// On a phone the field shares its row with the other top controls, so
			// it cannot give a permanent 44-point slot to a clear button that is
			// invisible while the field is empty: the clear control comes and goes
			// with the text. Recent searches moved to the list's overflow menu for
			// the same reason: a second 44-point control inside the field left the
			// text being typed about 66 points wide.
			ui.Show(func() bool { return getSignal(q) != "" }, func() {
				clear := bareIconSquare("close", S("sidebar.clearSearch"), a.tapSize(22))
				clear.OnClick(func() {
					a.rememberSidebarSearch(q.Peek())
					a.setSidebarQuery("")
					in.Focus()
					a.refresh()
				})
			})
			return
		}
		// The clear button's slot is always reserved, so the field never
		// changes width when the first character is typed.
		clearSlot := ui.Box().Style(style.Width(a.tapSize(22)), style.Height(a.tapSize(22)), style.NoShrink(true))
		clearSlot.Children(func() {
			clear := bareIconSquare("close", S("sidebar.clearSearch"), a.tapSize(22)).Hidden(func() bool { return getSignal(q) == "" })
			clear.OnClick(func() {
				a.rememberSidebarSearch(q.Peek())
				a.setSidebarQuery("")
				in.Focus()
				a.refresh()
			})
		})
		history := bareIconSquare("history", S("sidebar.recentSearches"), a.tapSize(22))
		open := ui.NewSignal(false)
		history.Expanded(open)
		history.OnClick(func() {
			open.Set(!open.Peek())
		})
		a.popover(history, open, func(panel ui.Element) {
			panel.Style(style.Width(min(float32(240), max(float32(180), a.sidebarWidthPeek()-2*Space24))), style.Padding(Space4), style.Radius(RadiusControl), style.Overflow(style.Clip))
			a.popoverSurface(panel)
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				if len(a.sidebarSearch.history) == 0 {
					ui.Text(S("sidebar.noRecentSearches")).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text3), style.Padding(Space8, Space12))
					return
				}
				for _, entry := range a.sidebarSearch.history {
					label := entry
					item := ui.ButtonBase().Label(label).Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.MinHeight(a.tapMin()))
					a.popoverItem(item, false, false)
					item.Children(func() {
						ui.Text(label).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
					})
					item.OnClick(func() {
						open.Set(false)
						a.setSidebarQuery(label)
						in.Focus()
					})
				}
				item := ui.ButtonBase().Label(S("sidebar.clearSearchHistory")).Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.MinHeight(a.tapMin()))
				a.popoverItem(item, false, false)
				item.Children(func() {
					ui.Text(S("sidebar.clearSearchHistory")).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text2))
				})
				item.OnClick(func() {
					open.Set(false)
					a.clearSidebarSearchHistory()
					a.refresh()
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: Space4})
	})
}

// sidebarSearchResultItems builds the flat result list for the active query:
// sessions whose title/metadata matches come first in the inventory's order,
// then transcript-only matches with their snippet.
func (a *App) sidebarSearchResultItems() []sidebarItem {
	query := strings.TrimSpace(a.sidebarNav.query)
	if query == "" {
		return nil
	}
	lower := strings.ToLower(query)
	base := a.filterSidebarGroupsQuery(a.inventoryGroups(a.groups()), "")
	rowByKey := map[core.SessionKey]view.Row{}
	var ordered []core.SessionKey
	for _, group := range base {
		for _, row := range group.Rows {
			key := row.Session.Key()
			if _, ok := rowByKey[key]; ok {
				continue
			}
			rowByKey[key] = row
			ordered = append(ordered, key)
		}
	}
	hitByKey := map[core.SessionKey]searchHit{}
	var hitOrder []core.SessionKey
	for _, hit := range a.sidebarSearch.hits {
		if _, ok := rowByKey[hit.session]; !ok {
			continue
		}
		if _, ok := hitByKey[hit.session]; ok {
			continue
		}
		hitByKey[hit.session] = hit
		hitOrder = append(hitOrder, hit.session)
	}
	var items []sidebarItem
	seen := map[core.SessionKey]bool{}
	for _, key := range ordered {
		row := rowByKey[key]
		if !sidebarRowMatchesQuery(a, row, lower) {
			continue
		}
		it := sidebarItem{row: row, search: true}
		if hit, ok := hitByKey[key]; ok {
			it.searchEvent, it.searchSnippet = hit.event, hit.snippet
		}
		seen[key] = true
		items = append(items, it)
	}
	for _, key := range hitOrder {
		if seen[key] {
			continue
		}
		hit := hitByKey[key]
		items = append(items, sidebarItem{row: rowByKey[key], search: true, searchEvent: hit.event, searchSnippet: hit.snippet})
		seen[key] = true
	}
	if len(items) == 0 {
		return nil
	}
	choice := min(max(a.sidebarSearch.choice, 0), len(items)-1)
	a.sidebarSearch.choice = choice
	for i := range items {
		items[i].searchChosen = i == choice
	}
	return items
}

func (a *App) moveSidebarSearchChoice(delta int) {
	items := a.sidebarSearchResultItems()
	if len(items) == 0 {
		return
	}
	a.sidebarSearch.choice = min(max(a.sidebarSearch.choice+delta, 0), len(items)-1)
	a.scrollSidebarSearchChoice(items[a.sidebarSearch.choice].row.Session.Key())
	a.refresh()
}

func (a *App) scrollSidebarSearchChoice(key core.SessionKey) {
	if a.sidebarList == nil {
		return
	}
	for i, it := range a.sidebarFeed.Peek() {
		if it.row.Session.Key() == key {
			a.sidebarList.ScrollTo(i, style.Center)
			return
		}
	}
}

func (a *App) chooseSidebarSearch() bool {
	items := a.sidebarSearchResultItems()
	if len(items) == 0 {
		return false
	}
	choice := min(max(a.sidebarSearch.choice, 0), len(items)-1)
	it := items[choice]
	a.openSidebarSearchItem(it)
	return true
}

func (a *App) openSidebarSearchItem(it sidebarItem) {
	query := strings.TrimSpace(a.sidebarNav.query)
	a.rememberSidebarSearch(query)
	key := it.row.Session.Key()
	a.open(key)
	if !a.hasSel.Get() || a.selected.Get() != key || a.terminalOnly() {
		return
	}
	if it.searchEvent != "" {
		a.beginResultFind(key, query, it.searchEvent)
	}
}

func (a *App) searchResultRow(it sidebarItem) {
	a.sessionRow(it.row, it)
}

func oneLine(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
