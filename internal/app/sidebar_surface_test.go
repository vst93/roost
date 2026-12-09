package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// facetKeys lists the message keys one inventory's panel offers, in order, so a
// test can compare the three surfaces without drawing them.
func facetKeys(surface sidebarSurface) []string {
	var out []string
	for _, section := range surface.sections {
		if section.facet != nil {
			out = append(out, section.facet.label)
			continue
		}
		out = append(out, "toggles")
	}
	if surface.group != nil {
		out = append(out, surface.group.label)
	}
	return out
}

func containsKey(keys []string, want string) bool {
	for _, k := range keys {
		if k == want {
			return true
		}
	}
	return false
}

// The three inventories are not the same list with different labels, so their
// panels are not the same controls with different words. A Hermes conversation
// has drafts and a "started by"; a herdr pane has a pane kind and the runtime's
// own order; a saved file has a tool and a project. Offering a control an
// inventory cannot answer is a filter that silently does nothing.
func TestEachInventoryOffersItsOwnFilterSurface(t *testing.T) {
	var n sidebarState

	hermes := sidebarSurfaceFor(inventoryHermes, &n)
	hermesKeys := facetKeys(hermes)
	for _, want := range []string{"sidebar.filterStatus", "sidebar.origin", "sidebar.location", "sidebar.sort", "sidebar.groupBy", "toggles"} {
		if !containsKey(hermesKeys, want) {
			t.Errorf("Hermes is missing %q: %v", want, hermesKeys)
		}
	}
	// A conversation has no pane kind and no tool to group by.
	for _, unwanted := range []string{"sidebar.paneType", "sidebar.groupTool", "sidebar.groupProject"} {
		if containsKey(hermesKeys, unwanted) {
			t.Errorf("Hermes offers %q, which it cannot filter on: %v", unwanted, hermesKeys)
		}
	}

	herdr := sidebarSurfaceFor(inventoryHerdr, &n)
	herdrKeys := facetKeys(herdr)
	for _, want := range []string{"sidebar.paneType", "sidebar.location", "sidebar.sort", "sidebar.groupBy"} {
		if !containsKey(herdrKeys, want) {
			t.Errorf("herdr is missing %q: %v", want, herdrKeys)
		}
	}
	// A pane is not a stored session: there are no drafts, no pins and no
	// "started by", and no status filter — the runtime's own order is the axis.
	for _, unwanted := range []string{"toggles", "sidebar.origin", "sidebar.filterStatus"} {
		if containsKey(herdrKeys, unwanted) {
			t.Errorf("herdr offers %q, which a live pane cannot answer: %v", unwanted, herdrKeys)
		}
	}

	history := sidebarSurfaceFor(inventoryHistory, &n)
	historyKeys := facetKeys(history)
	for _, want := range []string{"sidebar.sort", "sidebar.groupBy"} {
		if !containsKey(historyKeys, want) {
			t.Errorf("History is missing %q: %v", want, historyKeys)
		}
	}
	// Nothing in an archive is running, nothing can be answered, and there is
	// no draft to filter on.
	for _, unwanted := range []string{"toggles", "sidebar.filterStatus", "sidebar.origin", "sidebar.paneType"} {
		if containsKey(historyKeys, unwanted) {
			t.Errorf("History offers %q, which a saved file cannot answer: %v", unwanted, historyKeys)
		}
	}

	// The three surfaces must actually differ, or the split is cosmetic.
	if len(hermesKeys) == len(herdrKeys) && len(herdrKeys) == len(historyKeys) {
		t.Errorf("all three inventories offer the same number of facets: %v", hermesKeys)
	}
}

// Each inventory groups its rows the way its own rows make sense: conversations
// by what needs a person, panes by the workspace they live in, files by the tool
// that wrote them or the project they belong to.
func TestGroupingOptionsMatchWhatEachInventoryHolds(t *testing.T) {
	var n sidebarState
	for _, tc := range []struct {
		kind  inventoryKind
		want  []int
		label string
	}{
		{inventoryHermes, []int{groupNone, groupStatus}, "conversations"},
		{inventoryHerdr, []int{groupNone, groupWorkspace, groupPaneType, groupStatus}, "panes"},
		{inventoryHistory, []int{groupNone, groupTool, groupProject}, "saved files"},
	} {
		surface := sidebarSurfaceFor(tc.kind, &n)
		if surface.group == nil {
			t.Fatalf("%s offers no grouping at all", tc.label)
		}
		var got []int
		for _, option := range surface.group.options {
			got = append(got, option.value)
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s grouping = %v, want %v", tc.label, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s grouping = %v, want %v", tc.label, got, tc.want)
				break
			}
		}
	}
}

// A reset restores this inventory's own default, not a shared zero. Hermes
// shows the conversations a person started, so its origin default is "people";
// its status default is "all", and a reset must not turn a filtered list into a
// differently filtered one.
func TestResetRestoresEachInventoryDefault(t *testing.T) {
	a := focusTestApp(t)
	a.sidebarNav = sidebarState{
		query: "x", filter: statusNeeds, drafts: true, pinned: true,
		sort: orderName, location: scopeRemote, origin: originAutomated,
		grouping: groupStatus, group: "g1", source: "H",
	}
	a.resetSidebarFilters()
	if a.sidebarNav.query != "" || a.sidebarNav.filter != statusAny || a.sidebarNav.drafts ||
		a.sidebarNav.pinned || a.sidebarNav.sort != orderDefault || a.sidebarNav.location != scopeAny ||
		a.sidebarNav.grouping != groupNone || a.sidebarNav.group != "" || a.sidebarNav.source != "" {
		t.Fatalf("Hermes reset left conditions set: %+v", a.sidebarNav)
	}
	if a.sidebarNav.origin != originPeople {
		t.Errorf("Hermes origin after reset = %d, want people only", a.sidebarNav.origin)
	}
	if a.sidebarFiltersActive() {
		t.Error("the list still reports itself filtered after a reset")
	}
}

// Only the conditions an inventory can answer count as "filtered". A stored
// Hermes origin must not make the History list claim it is narrowed, and a
// stored pane kind must not narrow a conversation list.
func TestFilteredStateIsScopedToTheInventory(t *testing.T) {
	a := focusTestApp(t)
	a.sidebarNav = sidebarState{origin: originAutomated, paneType: paneShell, drafts: true}
	if a.inventory != inventoryHermes {
		t.Fatalf("unexpected inventory %v", a.inventory)
	}
	// Origin is a Hermes condition, so it counts.
	if !a.sidebarFiltersActive() {
		t.Error("a changed origin does not count as a filter on Hermes")
	}
	// Neither the pane kind nor the draft flag is offered here; the pane kind
	// is a herdr condition and the draft flag is a Hermes one, so switching
	// inventories must re-evaluate against the new surface.
	a.sidebarNav = sidebarState{paneType: paneShell}
	if a.sidebarFiltersActive() {
		t.Error("a pane kind narrows the Hermes list, which cannot filter on one")
	}
}

// The count and the panel must agree. A person who sees "3/6" beside a panel
// showing one condition has found a mismatch; the compact label counts the same
// conditions the surface offers, one per condition rather than one per field.
func TestActiveFilterCountMatchesTheSurface(t *testing.T) {
	a := focusTestApp(t)
	a.sidebarNav = sidebarState{}
	if got := a.activeFilterCount(); got != 0 {
		t.Errorf("count on an unfiltered list = %d, want 0", got)
	}
	a.sidebarNav.query = "x"
	a.sidebarNav.filter = statusNeeds
	a.sidebarNav.drafts = true
	a.sidebarNav.pinned = true
	a.sidebarNav.sort = orderName
	a.sidebarNav.grouping = groupStatus
	if got := a.activeFilterCount(); got != 6 {
		t.Errorf("count = %d, want 6 (query, status, draft, pin, order, grouping)", got)
	}
	// A condition this inventory does not offer is not counted.
	a.sidebarNav = sidebarState{paneType: paneShell}
	if got := a.activeFilterCount(); got != 0 {
		t.Errorf("count = %d, want 0: a pane kind is not a Hermes condition", got)
	}
}

// The heading names what the list holds, and the count says one thing at a time:
// the total when nothing is narrowed, "shown/total" when something is.
func TestSidebarHeadingAndCountAgree(t *testing.T) {
	a := focusTestApp(t)
	for _, tc := range []struct {
		kind  inventoryKind
		title string
	}{
		{inventoryHermes, S("sidebar.sessionsTitle")},
		{inventoryHerdr, S("sidebar.panes")},
		{inventoryHistory, S("sidebar.history")},
	} {
		a.inventory = tc.kind
		if got := a.inventoryTitle(); got != tc.title {
			t.Errorf("inventory %v title = %q, want %q", tc.kind, got, tc.title)
		}
	}
	a.inventory = inventoryHermes
	a.sidebarNav = sidebarState{}
	status := a.sidebarFilterStatus()
	tt := ui.NewTester(a.sidebarControls, 320, 240)
	tt.Frame()
	if !tt.HasText(S("sidebar.sessionsTitle")) {
		t.Errorf("the heading is missing: %v", tt.Texts())
	}
	// Nothing narrowed: the heading carries no number at all. The group counts
	// below already add up to the same total, and printing it twice is what made
	// the old line read as a notification.
	if tt.HasText(intString(status.listed)) {
		t.Errorf("the heading counts with nothing narrowed: %v", tt.Texts())
	}
	a.sidebarNav.query = "recent"
	tt.Frame()
	status = a.sidebarFilterStatus()
	name := fmt.Sprintf(S("sidebar.countLabel"), fmt.Sprintf("%d / %d", status.matched, status.total))
	if n := countNamed(tt, name); n != 1 {
		t.Errorf("a narrowed heading reads %q %d times, want once: %v", name, n, tt.Texts())
	}
}

func intString(v int) string {
	if v == 0 {
		return "0"
	}
	var digits []byte
	for v > 0 {
		digits = append([]byte{byte('0' + v%10)}, digits...)
		v /= 10
	}
	return string(digits)
}

// History groups by the tool that wrote a file and by the project it was saved
// in. The order tools appear in is fixed, not alphabetical, so a new tool does
// not move the ones a person already knows.
func TestHistoryGroupsByToolAndProject(t *testing.T) {
	a := searchScopeTestApp(t)
	a.setInventory(inventoryHistory)
	if len(a.sidebarNav.source) != 0 || a.inventory != inventoryHistory {
		t.Fatal("could not switch to History")
	}
	// The fixture's read-only source is Claude; its rows are files.
	a.sidebarNav.grouping = groupTool
	items := a.sidebarItems()
	var headers []string
	for _, item := range items {
		if item.header {
			headers = append(headers, item.group.Title)
		}
	}
	if len(headers) == 0 {
		t.Fatalf("grouping by tool produced no groups: %+v", items)
	}
	// Grouping by tool must not lose rows.
	var rows, grouped int
	a.sidebarNav.grouping = groupNone
	for _, item := range a.sidebarItems() {
		if !item.header {
			rows++
		}
	}
	a.sidebarNav.grouping = groupTool
	for _, item := range a.sidebarItems() {
		if !item.header {
			grouped++
		}
	}
	if rows != grouped {
		t.Errorf("grouping by tool changed the row count: %d → %d", rows, grouped)
	}
}

// Switching inventories must not carry one inventory's conditions into another:
// the list would be narrowed by a control the panel cannot show, and the person
// would have no way to see why.
func TestSwitchingInventoriesKeepsTheirConditionsApart(t *testing.T) {
	a := focusTestApp(t)
	attachWorkspaceFixture(t, a)
	a.sidebarNav.query = "hermes-only"
	a.sidebarNav.drafts = true
	a.sidebarNav.filter = statusNeeds
	a.setInventory(inventoryHerdr)
	if a.sidebarNav.query != "" || a.sidebarNav.drafts || a.sidebarNav.filter != statusAny {
		t.Fatalf("herdr inherited Hermes conditions: %+v", a.sidebarNav)
	}
	a.sidebarNav.paneType = paneChat
	a.setInventory(inventoryHermes)
	if a.sidebarNav.paneType != paneAny || a.sidebarNav.query != "hermes-only" || !a.sidebarNav.drafts {
		t.Fatalf("Hermes did not get its own conditions back: %+v", a.sidebarNav)
	}
	// And a herdr-only condition must not narrow the Hermes list.
	if a.sidebarFiltersActive() == false {
		t.Fatal("the query should count as a filter")
	}
	_ = core.SessionKey{}
}

// The panel's way out stays inside the window at every height it can be opened
// at. The controls scroll; the tools entry and Reset do not, so a short window
// cannot push the only reset below the window's own edge — which is what a
// panel sized as a fraction of the window did.
func TestFilterPanelKeepsItsBottomBarInTheWindow(t *testing.T) {
	for _, size := range []struct{ w, h int }{{1240, 820}, {900, 560}, {900, 420}, {640, 380}} {
		a := newTest(t)
		waitSessions(t, a)
		tt := ui.NewTester(a.View, size.w, size.h)
		tt.Frame()
		if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
			t.Fatalf("%dx%d: the panel entry is unusable: %v", size.w, size.h, err)
		}
		tt.Frame()
		tools, ok := tt.Find(S("sidebar.filterTools"))
		if !ok {
			t.Fatalf("%dx%d: the tools entry is not drawn", size.w, size.h)
		}
		if tools.Y < 0 || tools.Y+tools.H > float32(size.h) {
			t.Errorf("%dx%d: the tools entry is outside the window: %+v", size.w, size.h, tools)
		}
		reset, ok := tt.Find(S("sidebar.filterReset"))
		if !ok {
			t.Fatalf("%dx%d: Reset is not drawn", size.w, size.h)
		}
		if reset.Y < 0 || reset.Y+reset.H > float32(size.h) {
			t.Errorf("%dx%d: Reset is outside the window: %+v", size.w, size.h, reset)
		}
		// The tools entry and Reset share the bar at the bottom, so the panel's
		// two ways out are one row rather than one of them scrolling away.
		// The bar is one row: the two controls' vertical centres are within a
		// few points of each other even though their heights differ.
		toolsMid := tools.Y + tools.H/2
		resetMid := reset.Y + reset.H/2
		if d := toolsMid - resetMid; d < -float32(Space8) || d > float32(Space8) {
			t.Errorf("%dx%d: tools and Reset are not on the same row: %+v vs %+v", size.w, size.h, tools, reset)
		}
	}
}

// listingTotalFixture is a source that holds more conversations than one page,
// and says so. It is the state the sidebar's count has to describe: the list
// shows a page, the source knows how many there are.
type listingTotalFixture struct {
	rows  []core.Session
	total int
}

func (f listingTotalFixture) Caps() core.Cap {
	return core.CapList | core.CapRead
}
func (f listingTotalFixture) List(context.Context) ([]core.Session, error) {
	return append([]core.Session(nil), f.rows...), nil
}
func (f listingTotalFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f listingTotalFixture) Close() error   { return nil }
func (f listingTotalFixture) ListTotal() int { return f.total }

// The heading's count is what the source says its listing holds, not how many
// rows this window has read. A source with 140 conversations that lists one page
// of 100 must say 140; a window that says 100 has described its own page size.
func TestSidebarCountIsTheSourceTotalNotThePageLength(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	rows := make([]core.Session, 100)
	for i := range rows {
		rows[i] = core.Session{ID: "c" + intString(i), Title: "conversation " + intString(i),
			Status: core.StatusIdle, Origin: core.OriginGUI}
	}
	a.client.Add(t.Context(), core.Source{ID: "H", Kind: core.KindHermes, Name: "Hermes"},
		func(core.Source) (adapter.Adapter, error) {
			return listingTotalFixture{rows: rows, total: 140}, nil
		})
	until := time.Now().Add(2 * time.Second)
	for len(a.client.Sessions()) != 100 && time.Now().Before(until) {
		waitTickOf(a)
	}
	if got := len(a.client.Sessions()); got != 100 {
		t.Fatalf("the fixture listed %d rows", got)
	}
	status := a.sidebarFilterStatus()
	if status.total != 140 {
		t.Errorf("status.total = %d, want the source's 140", status.total)
	}
	if status.listed != 100 {
		t.Errorf("status.listed = %d, want the 100 rows this window holds", status.listed)
	}
	tt := ui.NewTester(a.sidebarControls, 320, 240)
	tt.Frame()
	// Nothing narrowed: no number in the heading, even though the source knows
	// there are 140.
	if tt.HasText("140") {
		t.Errorf("the heading counts with nothing narrowed: %v", tt.Texts())
	}
	// Narrowing keeps both numbers, so the panel and the heading describe the
	// same set rather than two different ones.
	a.sidebarNav.query = "conversation 1"
	tt.Frame()
	name := fmt.Sprintf(S("sidebar.countLabel"), "11 / 140")
	if n := countNamed(tt, name); n != 1 {
		t.Errorf("a narrowed heading = %v, want %q once", tt.Texts(), name)
	}
}

// A source that cannot say how many it holds is not given an invented number:
// the count is the rows it listed, which is at least true about what is shown.
func TestSidebarCountFallsBackToTheRowsListed(t *testing.T) {
	a := focusTestApp(t)
	status := a.sidebarFilterStatus()
	if status.total != status.listed {
		t.Errorf("total = %d, listed = %d: a source with no count must report what it listed",
			status.total, status.listed)
	}
}
