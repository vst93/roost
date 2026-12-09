package app

import (
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

func TestSidebarFilterStatusCountsAndCurrentExclusion(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "A", ID: "pin"}
	a.local.Update(k, func(s *store.SessionLocal) { s.Pinned = true; s.Draft = "KEEP" })
	a.selected, a.hasSel = core.SessionKey{Source: "B", ID: "pin"}, true
	if a.sidebarFiltersActive() || a.sidebarFilterStatus() != (sidebarFilterStatus{matched: 6, listed: 6, total: 6}) {
		t.Fatal("unfiltered status")
	}
	a.sidebarNav.query = "  \t "
	if a.sidebarFiltersActive() {
		t.Fatal("whitespace counted as filter")
	}
	a.sidebarNav.pinned = true
	want := sidebarFilterStatus{matched: 1, listed: 6, total: 6, currentExcluded: true}
	if !a.sidebarFiltersActive() || a.sidebarFilterStatus() != want {
		t.Fatal("source-scoped current exclusion", a.sidebarFilterStatus())
	}
	a.sidebarNav.collapsed = map[core.Bucket]bool{core.BucketDone: true}
	if a.sidebarFilterStatus() != want {
		t.Fatal("collapsed bucket erased matches")
	}
	a.selected = k
	if a.sidebarFilterStatus().currentExcluded {
		t.Fatal("collapsed matching target called filtered")
	}
	a.selected = core.SessionKey{Source: "removed", ID: "pin"}
	if a.sidebarFilterStatus().currentExcluded {
		t.Fatal("unlisted target called filtered")
	}
	a.selected = core.SessionKey{Source: "B", ID: "pin"}
	a.hasSel = false
	if a.sidebarFilterStatus().currentExcluded {
		t.Fatal("closed conversation called filtered")
	}
	a.sidebarNav.source = "B"
	if got := a.sidebarFilterStatus(); got.matched != 0 || got.listed != 6 {
		t.Fatal("combined zero count", got)
	}
	for _, nav := range []sidebarState{{source: "A"}, {group: "missing"}, {query: "x"}, {filter: statusNeeds}, {drafts: true}, {pinned: true}} {
		a.sidebarNav = nav
		if !a.sidebarFiltersActive() {
			t.Fatal("missed active condition", nav)
		}
	}
}

func TestSidebarFilterSummaryClearDoesNotWriteOrSwitch(t *testing.T) {
	a := focusTestApp(t)
	k := a.selected
	a.composer = "UNSAVED EXACT\n  draft\n"
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "SAVED"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused, s.QueueSending, s.QueueWait = true, true, true
	})
	a.local.Update(core.SessionKey{Source: "H", ID: "pin"}, func(s *store.SessionLocal) { s.Pinned = true })
	a.sidebarNav.pinned = true
	a.sidebarNav.collapsed = map[core.Bucket]bool{core.BucketDone: true}
	before, list := a.local.All(), a.list
	file := a.local.Path()
	if err := os.Rename(file, file+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func(c *ui.Context) { a.sidebarFilterSummary(c, false) }, 288, 460)
	tt.Frame()
	if !tt.HasText(fmt.Sprintf(S("sidebar.filterCount"), 1, 3)) || !tt.HasText(S("sidebar.currentFiltered")) {
		t.Fatal("missing actionable status")
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.sidebarFiltersActive() || tt.HasText(S("sidebar.currentFiltered")) || a.selected != k || !a.hasSel || a.composer != "UNSAVED EXACT\n  draft\n" || !reflect.DeepEqual(before, a.local.All()) || !reflect.DeepEqual(list, a.list) || !a.sidebarNav.collapsed[core.BucketDone] || a.composerFocus {
		t.Fatal("clear wrote/switched/changed composer/reading/collapse")
	}
	if _, ok := tt.Find(S("sidebar.clearFilters")); ok {
		t.Fatal("inactive summary leaves clear action")
	}
}

func TestSidebarFilterSummaryPreservesQueryFocusAndUndo(t *testing.T) {
	a := focusTestApp(t)
	tt := ui.NewTester(a.sidebarControls, 288, 820)
	tt.Frame()
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(S("sidebar.filter")); err != nil {
		t.Fatal(err)
	}
	tt.Type("Recent")
	tt.Frame()
	if a.sidebarNav.query != "Recent" || !tt.HasText(fmt.Sprintf(S("sidebar.filterCount"), 1, 3)) {
		t.Fatal("query/summary", a.sidebarNav.query)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("replacement")
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if a.sidebarNav.query != "Recent" {
		t.Fatal("summary appearance reset editor identity/focus/undo", a.sidebarNav.query)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type("Older")
	tt.Frame()
	if a.sidebarNav.query != "Older" {
		t.Fatal("summary disappearance stole query focus")
	}
}

func TestSidebarFilterSummaryCompactAndTranslations(t *testing.T) {
	a := focusTestApp(t)
	a.sidebarNav.source = "H"
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		tt := ui.NewTester(func(c *ui.Context) { a.sidebarFilterSummary(c, true) }, 288, 460)
		tt.Frame()
		if !tt.HasText("3 / 3") {
			t.Fatal("compact matching/listed count")
		}
		for _, key := range []string{"sidebar.clearShort", "sidebar.filterCount", "sidebar.currentFiltered"} {
			if S(key) == key || S(key) == "" {
				t.Fatal("translation", lang, key)
			}
		}
		if _, ok := tt.Find(S("sidebar.clearFilters")); !ok {
			t.Fatal("clear inaccessible")
		}
		// The panel entry lives in sidebarControls now, not in the compact
		// summary; this tester renders the summary alone.
		if _, ok := tt.Find(S("sidebar.clearFilters")); !ok {
			t.Fatal("clear inaccessible in compact summary")
		}
		if _, ok := tt.Find(S("sidebar.filtersLabel")); ok {
			t.Fatal("the panel entry leaked into the compact summary")
		}
	}
	i18n.Set(i18n.EN)
}
