package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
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

// countNamed is how many accessible nodes carry this exact name. A number read
// twice is a defect even when it is drawn correctly.
// countTextNamed counts the drawn text nodes with this name. A list row
// carries the name of the text inside it, which is how a screen reader reads
// the row once; counting text nodes is what tells one sentence from two.
func countTextNamed(tt *ui.Tester, name string) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleText && info.Name == name {
			n++
		}
	}
	return n
}

func countNamed(tt *ui.Tester, name string) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Name == name {
			n++
		}
	}
	return n
}

// The heading carries the count as a view state, so nothing is drawn when
// nothing is narrowed: the group counts below already add up to the total, and
// printing it again is what made the line read as a notification.
func TestUnfilteredHeadingShowsNoCount(t *testing.T) {
	a := searchScopeTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if n := countNamed(tt, fmt.Sprintf(S("sidebar.countLabel"), "6 / 6")); n != 0 {
		t.Fatalf("heading shows a count with nothing narrowed (%d nodes)", n)
	}
	if n := countTextNamed(tt, S("sidebar.currentFiltered")); n != 0 {
		t.Fatalf("the explanation is drawn with nothing filtered (%d nodes)", n)
	}
}

// Narrowed, the heading says matched / total once: the two numbers are one
// statement, and the dimmer denominator is what the conditions hide.
func TestFilteredHeadingCountsOnce(t *testing.T) {
	a := searchScopeTestApp(t)
	a.local.Update(core.SessionKey{Source: "A", ID: "pin"}, func(s *store.SessionLocal) { s.Pinned = true })
	a.sidebarNav.pinned = true
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	name := fmt.Sprintf(S("sidebar.countLabel"), "1 / 6")
	if n := countNamed(tt, name); n != 1 {
		t.Fatalf("heading count %q named %d times, want 1", name, n)
	}
	matched, total := a.headingCountInks()
	if total == matched || total != a.pal.Text3 {
		t.Fatalf("denominator ink %v, numerator %v: what the conditions hide is the dimmer ink", total, matched)
	}
}

// A chosen conversation outside the conditions is explained once, in the list's
// own flow, and the sentence goes as soon as it is no longer true.
func TestExcludedSelectionIsExplainedOnce(t *testing.T) {
	a := searchScopeTestApp(t)
	a.selected, a.hasSel = core.SessionKey{Source: "B", ID: "pin"}, true
	a.local.Update(core.SessionKey{Source: "A", ID: "pin"}, func(s *store.SessionLocal) { s.Pinned = true })
	a.sidebarNav.pinned = true
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	info, ok := tt.Access(S("sidebar.currentFiltered"))
	if !ok {
		t.Fatal("no explanation for a chosen conversation outside the filters")
	}
	if info.Focusable {
		t.Error("the explanation takes focus; it is a sentence, not a control")
	}
	if n := countTextNamed(tt, S("sidebar.currentFiltered")); n != 1 {
		t.Errorf("explanation drawn %d times, want 1", n)
	}
	a.local.Update(core.SessionKey{Source: "B", ID: "pin"}, func(s *store.SessionLocal) { s.Pinned = true })
	tt.Frame()
	if n := countTextNamed(tt, S("sidebar.currentFiltered")); n != 0 {
		t.Fatal("the explanation stayed after the conversation came back")
	}
}

// An empty result already explains itself and offers its own way out, so the
// excluded-selection sentence is not drawn on top of it: two sentences above an
// empty list explain the view twice, and the second one offers no way back.
func TestEmptyResultIsExplainedOnce(t *testing.T) {
	a := searchScopeTestApp(t)
	a.selected, a.hasSel = a.sidebarItems()[0].row.Session.Key(), true
	a.sidebarNav.query = "no-such-session-zzz"
	if st := a.sidebarFilterStatus(); !st.currentExcluded || st.matched != 0 {
		t.Fatalf("fixture: excluded=%t matched=%d", st.currentExcluded, st.matched)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if n := countTextNamed(tt, S("sidebar.currentFiltered")); n != 0 {
		t.Errorf("the excluded-selection sentence is drawn over an empty result (%d nodes)", n)
	}
	if n := countTextNamed(tt, S("sidebar.noMatches")); n != 1 {
		t.Errorf("the empty result is not explained once (%d nodes)", n)
	}
	if _, ok := tt.Find(S("sidebar.clearFilters")); !ok {
		t.Error("an empty result has no way back")
	}
}
