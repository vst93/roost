package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"testing"
)

func TestSidebarFilterStatusCountsAndCurrentExclusion(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "A", ID: "pin"}
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Pinned = true
		s.Draft = "KEEP"
	})
	a.selected.Set(core.SessionKey{Source: "B", ID: "pin"})
	a.hasSel.Set(true)
	if a.sidebarFiltersActive() || a.sidebarFilterStatus() != (sidebarFilterStatus{matched: 6, listed: 6, total: 6}) {
		t.Fatal("unfiltered status")
	}
	a.sidebarNav.query = "  \t "
	if a.sidebarFiltersActive() {
		t.Fatal("whitespace counted as filter")
	}
	a.sidebarNav.pinned.Set(true)
	want := sidebarFilterStatus{matched: 1, listed: 6, total: 6, currentExcluded: true}
	if !a.sidebarFiltersActive() || a.sidebarFilterStatus() != want {
		t.Fatal("source-scoped current exclusion", a.sidebarFilterStatus())
	}
	a.sidebarNav.collapsed = map[ // countNamed is how many accessible nodes carry this exact name. A number read
	// twice is a defect even when it is drawn correctly.
	// countTextNamed counts the drawn text nodes with this name. A list row
	// carries the name of the text inside it, which is how a screen reader reads
	// the row once; counting text nodes is what tells one sentence from two.
	// countRoleNamed counts nodes of one role with this name. A list row exposes
	// its focusable element and a group wrapper carrying the same name, so a test
	// asking "is this row drawn once" has to say which of the two it means.
	// The heading carries the count as a view state, so nothing is drawn when
	// nothing is narrowed: the group counts below already add up to the total, and
	// printing it again is what made the line read as a notification.
	// Narrowed, the heading says matched / total once: the two numbers are one
	// statement, and the dimmer denominator is what the conditions hide.
	// A chosen conversation outside the conditions is explained once, in the list's
	// own flow, and the sentence goes as soon as it is no longer true.
	// An empty result already explains itself and offers its own way out, so the
	// excluded-selection sentence is not drawn on top of it: two sentences above an
	// empty list explain the view twice, and the second one offers no way back.
	// Nothing is drawn on the filter trigger when conditions are set: the heading
	// already says what they did, and a second count on the control would be the
	// same fact in a weaker form — the banner's last remnant.
	//
	// The check reads the rendered frame: no text may sit inside the trigger's box,
	// in either state, and the trigger's own accessible content must be the same
	// whether conditions are set or not. The second half is what stops a future
	// "draw it only when active" from coming back: that shape of conditional child
	// is what dropped the keyboard focus the first time it was tried.
	core.Bucket]bool{core.BucketDone: true}
	if a.sidebarFilterStatus() != want {
		t.Fatal("collapsed bucket erased matches")
	}
	a.selected.Set(k)
	if a.sidebarFilterStatus().currentExcluded {
		t.Fatal("collapsed matching target called filtered")
	}
	a.selected.Set(core.SessionKey{Source: "removed", ID: "pin"})
	if a.sidebarFilterStatus().currentExcluded {
		t.Fatal("unlisted target called filtered")
	}
	a.selected.Set(core.SessionKey{Source: "B", ID: "pin"})
	a.hasSel.Set(false)
	if a.sidebarFilterStatus().currentExcluded {
		t.Fatal("closed conversation called filtered")
	}
	a.sidebarNav.sources.Set([]core.SourceID{"B"})
	if got := a.sidebarFilterStatus(); got.matched != 0 || got.listed != 6 {
		t.Fatal("combined zero count", got)
	}
	for _, nav := range []sidebarState{navWith(func(n *sidebarState) { n.sources.Set([]core.SourceID{"A"}) }), navWith(func(n *sidebarState) { n.query = "x" }), navWith(func(n *sidebarState) { n.filter = statusNeeds }), navWith(func(n *sidebarState) { n.drafts.Set(true) }), navWith(func(n *sidebarState) { n.pinned.Set(true) })} {
		a.sidebarNav = nav
		if !a.sidebarFiltersActive() {
			t.Fatal("missed active condition", nav)
		}
	}
}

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

func countRoleNamed(tt *ui.Tester, role ui.AccessRole, name string) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == role && info.Name == name {
			n++
		}
	}
	return n
}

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

func TestFilteredHeadingCountsOnce(t *testing.T) {
	a := searchScopeTestApp(t)
	a.local.Update(core.SessionKey{Source: "A", ID: "pin"}, func(s *store.SessionLocal) {
		s.Pinned = true
	})
	a.sidebarNav.pinned.Set(true)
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

func TestExcludedSelectionIsExplainedOnce(t *testing.T) {
	a := searchScopeTestApp(t)
	a.selected.Set(core.SessionKey{Source: "B", ID: "pin"})
	a.hasSel.Set(true)
	a.local.Update(core.SessionKey{Source: "A", ID: "pin"}, func(s *store.SessionLocal) {
		s.Pinned = true
	})
	a.sidebarNav.pinned.Set(true)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	info, ok := tt.AccessNamed(S("sidebar.currentFiltered"))
	if !ok {
		t.Fatal("no explanation for a chosen conversation outside the filters")
	}
	if info.Focusable {
		t.Error("the explanation takes focus; it is a sentence, not a control")
	}
	if n := countTextNamed(tt, S("sidebar.currentFiltered")); n != 1 {
		t.Errorf("explanation drawn %d times, want 1", n)
	}
	a.local.Update(core.SessionKey{Source: "B", ID: "pin"}, func(s *store.SessionLocal) {
		s.Pinned = true
	})
	a.refresh()
	tt.Frame()
	if n := countTextNamed(tt, S("sidebar.currentFiltered")); n != 0 {
		t.Fatal("the explanation stayed after the conversation came back")
	}
}

func TestEmptyResultIsExplainedOnce(t *testing.T) {
	a := searchScopeTestApp(t)
	a.selected.Set(a.sidebarItems()[0].row.Session.Key())
	a.hasSel.Set(true)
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

func TestFilterTriggerCarriesNoCount(t *testing.T) {
	a := searchScopeTestApp(t)
	inside := func(tt *ui.Tester) []string {
		btn, ok := tt.Find(S("sidebar.filtersLabel"))
		if !ok {
			t.Fatal("the filter trigger is not drawn")
		}
		var found []string
		for _, info := range tt.AccessAll() {
			b := info.Bounds
			if b.W == 0 || b.H == 0 || info.Name == S("sidebar.filtersLabel") {
				continue
			}
			if b.X >= btn.X && b.Y >= btn.Y && b.X+b.W <= btn.X+btn.W && b.Y+b.H <= btn.Y+btn.H {
				found = append(found, info.Name)
			}
		}
		return found
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	unfiltered := inside(tt)
	a.local.Update(core.SessionKey{Source: "A", ID: "pin"}, func(s *store.SessionLocal) {
		s.Pinned = true
	})
	a.sidebarNav.pinned.Set(true)
	a.sidebarNav.drafts.Set(true)
	tt.Frame()
	filtered := inside(tt)
	if len(unfiltered) != 0 {
		t.Errorf("the unfiltered trigger draws %v inside it", unfiltered)
	}
	if len(filtered) != 0 {
		t.Errorf("a filtered trigger draws %v inside it; the heading already counts", filtered)
	}
	if len(unfiltered) != len(filtered) {
		t.Errorf("the trigger's content changes with the conditions: %v → %v", unfiltered, filtered)
	}
}
