package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The sidebar search is inline: focusing it never opens a dialog or moves the
// field, and typing filters the list in place with matching results. Clicking a
// result opens its conversation and keeps the query so the person can pick
// another result.
func TestSidebarSearchIsInlineStableAndOpensResults(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	before, ok := tt.AccessByRole(ui.RoleTextField, S("header.search"))
	if !ok || before.Bounds.W <= 0 {
		t.Fatalf("sidebar search field missing: %v", tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !tt.Focused(S("header.search")) {
		t.Fatal("Cmd+K did not focus the sidebar search field")
	}
	tt.Type("upload")
	waitSidebarSearch(t, a)
	tt.Frame()
	after, ok := tt.AccessByRole(ui.RoleTextField, S("header.search"))
	if !ok || after.Bounds != before.Bounds {
		t.Fatalf("search field moved or changed size while typing: before=%+v after=%+v", before.Bounds, after.Bounds)
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, S("palette.title")); ok {
		t.Fatal("sidebar search opened a dialog")
	}
	if !tt.HasText("Fix the flaky upload test") {
		t.Fatalf("matching session missing from results: %v", tt.Texts())
	}
	if tt.HasText("Investigate the memory leak") {
		t.Fatal("non-matching session stayed in the filtered list")
	}
	items := a.sidebarSearchResultItems()
	if len(items) == 0 {
		t.Fatal("no sidebar search results")
	}
	first := items[0]
	if first.searchSnippet == "" {
		t.Fatalf("transcript match has no snippet: %+v", first)
	}
	label := sidebarRowLabel(first.row, a.sourceName(first.row.Session.Source))
	tt.Click(label)
	tt.Frame()
	if a.selected.Get() != first.row.Session.Key() || !a.hasSel.Get() {
		t.Fatalf("clicking result opened %+v, want %+v", a.selected.Get(), first.row.Session.Key())
	}
	if a.sidebarNav.query != "upload" {
		t.Fatalf("query was cleared after opening a result: %q", a.sidebarNav.query)
	}
	if !a.searching.Get() || a.query.Get() != "upload" {
		t.Fatalf("opening a transcript result did not start find: searching=%v query=%q", a.searching.Get(), a.query.Get())
	}
}

func TestSidebarSearchHistoryDropdown(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Type("unique-search-term")
	waitSidebarSearch(t, a)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sidebarNav.query != "" {
		t.Fatalf("Escape did not clear the query: %q", a.sidebarNav.query)
	}
	if err := tt.Click(S("sidebar.recentSearches")); err != nil {
		t.Fatalf("open recent searches: %v", err)
	}
	tt.Frame()
	item, ok := tt.AccessByRole(ui.RoleButton, "unique-search-term")
	if !ok {
		t.Fatalf("recent search option missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: item.Bounds.X + item.Bounds.W/2, Y: item.Bounds.Y + item.Bounds.H/2})
	tt.Frame()
	if a.sidebarNav.query != "unique-search-term" {
		t.Fatalf("recent search did not fill the field: %q", a.sidebarNav.query)
	}
	if !tt.Focused(S("header.search")) {
		t.Fatal("choosing a recent search did not return focus to the field")
	}
	waitSidebarSearch(t, a)
	tt.Frame()
	if err := tt.Click(S("sidebar.recentSearches")); err != nil {
		t.Fatalf("reopen recent searches: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("sidebar.clearSearchHistory")); err != nil {
		t.Fatalf("clear search history: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("sidebar.recentSearches")); err != nil {
		t.Fatalf("reopen empty recent searches: %v", err)
	}
	tt.Frame()
	if !tt.HasText(S("sidebar.noRecentSearches")) {
		t.Fatalf("cleared history still shows entries: %v", tt.Texts())
	}
	a.setSidebarQuery("")
}

func TestSidebarSearchDoesNotBorrowFindState(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	opts := a.findOptions
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Type("upload")
	tt.Frame()
	if a.query.Get() != "" || a.searching.Get() {
		t.Fatalf("sidebar search changed the conversation find state: query=%q searching=%v", a.query.Get(), a.searching.Get())
	}
	if a.findOptions.scope.Peek() != opts.scope.Peek() || a.findOptions.matchCase.Peek() != opts.matchCase.Peek() {
		t.Fatal("sidebar search changed find options")
	}
	a.setSidebarQuery("")
}
