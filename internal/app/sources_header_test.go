package app

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// R10: the sources are the only range entry, the rest of the header lives in
// one explicit panel, and the old groups stay on disk with one way in.
// These helpers measure the real sidebar view, not a hand-built copy of it.

// r10Header counts only the sidebar header's own focusable controls: the
// transcript toolbar, footer and composer are not part of this budget.
func r10Header(t *testing.T, a *App, w, h int) (controls []string, firstRowY float32, found bool) {
	t.Helper()
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	sidebarRight := float32(w)
	if w >= narrowWidth {
		sidebarRight = a.sidebarWidth
	}
	items := a.sidebarItems()
	belowHeader := map[string]bool{}
	for _, item := range items {
		if item.header {
			belowHeader[item.group.Title] = true
		} else {
			belowHeader[sidebarRowLabel(item.row, a.sourceName(item.row.Session.Source))] = true
		}
	}
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if info.Focusable && info.Name != "" && !belowHeader[info.Name] && b.X+b.W <= sidebarRight+1 && b.Y < 160 {
			controls = append(controls, info.Name)
		}
	}
	for _, it := range items {
		if it.header || it.next {
			continue
		}
		if node, ok := tt.Access(sidebarRowLabel(it.row, a.sourceName(it.row.Session.Source))); ok {
			return controls, node.Bounds.Y, true
		}
	}
	return controls, 0, false
}

func r10TwoSources(t *testing.T) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes, Name: "Fixture " + string(id)},
			func(core.Source) (adapter.Adapter, error) { return groupFixture{}, nil })
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(a.client.Sessions()) != 6 && time.Now().Before(deadline) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 6 {
		t.Fatal("G0 two-source fixture unavailable")
	}
	a.selected, a.hasSel = core.SessionKey{Source: "A", ID: "recent"}, true
	return a
}

// G0: window actions live in the top navigation, the filter entry remains
// available, and the first session row stays reachable without a tall toolbar.
func TestSourcesHeaderDefaultsAreReduced(t *testing.T) {
	checkControls := func(layout string, controls []string) {
		t.Helper()
		if !slices.Contains(controls, S("sidebar.history")) {
			t.Errorf("%s header is missing the History tab", layout)
		}
		if slices.Contains(controls, S("help.title")) {
			t.Errorf("%s header still exposes the shortcut guide button", layout)
		}
		if len(controls) > 8 {
			t.Errorf("%s header exposes %d controls (%v), want at most 8", layout, len(controls), controls)
		}
	}
	a := focusTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The group filter and the legacy groups entry were removed from the
	// default header (R10/R13); their keys went with them, so this list names
	// the entries that still exist and must not appear here.
	for _, banned := range []string{
		S("sidebar.filter"), S("sidebar.hasDraft"),
		S("sidebar.pinnedOnly"), S("sidebar.unread"),
	} {
		if rect, ok := tt.Find(banned); ok {
			t.Errorf("G0 default header still renders %q at %+v", banned, rect)
		}
	}
	for _, want := range []string{S("sidebar.filtersLabel"), S("header.search")} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("G0 default header lost %q", want)
		}
	}
	controls, firstY, ok := r10Header(t, a, 1240, 820)
	if !ok {
		t.Fatal("G0 no session row in the accessibility tree")
	}
	checkControls("wide", controls)
	if firstY > 200 {
		t.Errorf("G0 first session row at y=%.1f, want at most 200", firstY)
	}
	// The narrow layout shows one pane; with nothing selected that pane is the
	// session list, which is where the header budget has to hold too.
	narrow := focusTestApp(t)
	narrow.hasSel = false
	narrow.selected = core.SessionKey{}
	narrowControls, narrowY, ok := r10Header(t, narrow, 640, 820)
	if !ok || narrowY > 200 {
		t.Errorf("G0 narrow first session row at y=%.1f (found=%t), want at most 200", narrowY, ok)
	}
	checkControls("narrow", narrowControls)
	t.Logf("G0 header controls=%d (%v); first row y=%.1f wide, %.1f narrow (%v)", len(controls), controls, firstY, narrowY, narrowControls)
}

// G1: a source choice filters the list and nothing else.
func TestSourceScopeOnlyFilters(t *testing.T) {
	a := r10TwoSources(t)
	target := a.selected
	a.local.Update(target, func(s *store.SessionLocal) { s.Draft, s.Queue = "R10 keep draft", []string{"R10 keep queued"} })
	before := a.local.All()
	keysBefore := make([]core.SessionKey, 0, len(a.client.Sessions()))
	for _, s := range a.client.Sessions() {
		keysBefore = append(keysBefore, s.Key())
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find(S("sidebar.sourceFilter")); !ok {
		t.Fatal("G1 multi-source header has no range entry")
	}
	// Drive the real dropdown. chooseSource does the two clicks and proves the
	// popup was really on screen; a test that only assigns a.sidebarNav.source
	// cannot satisfy it, because there would be no option to find.
	if !chooseSource(t, a, tt, "B") {
		t.Fatal("G3 the range was not chosen through the dropdown")
	}
	if a.sidebarNav.source != "B" {
		t.Fatalf("G1 the dropdown did not set the range (source=%q); clicking the option must be what filters", a.sidebarNav.source)
	}
	// The trigger's visible text is the range: it must stop saying "all sources"
	// and start naming the chosen one, or the click changed state invisibly.
	if drawn(tt, S("sidebar.allSources")) {
		t.Error("G1 the trigger still says all sources after choosing source B")
	}
	if !drawn(tt, "Fixture B") {
		t.Error("G1 the trigger does not name the chosen source B")
	}
	for _, g := range a.filteredGroups() {
		for _, row := range g.Rows {
			if row.Session.Source != "B" {
				t.Errorf("G1 range kept %v from another source", row.Session.Key())
			}
		}
	}
	st := a.local.Get(target)
	if a.selected != target || !a.hasSel {
		t.Errorf("G1 range changed selection: %v hasSel=%t", a.selected, a.hasSel)
	}
	if st.Draft != "R10 keep draft" || !reflect.DeepEqual(st.Queue, []string{"R10 keep queued"}) {
		t.Errorf("G1 range changed the target projection: Draft=%q Queue=%q", st.Draft, st.Queue)
	}
	if err := a.local.Err(); err != nil {
		t.Errorf("G1 range wrote a local error: %v", err)
	}
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Error("G1 choosing a source wrote local state")
	}
	keysAfter := make([]core.SessionKey, 0, len(a.client.Sessions()))
	for _, s := range a.client.Sessions() {
		keysAfter = append(keysAfter, s.Key())
	}
	if !reflect.DeepEqual(keysBefore, keysAfter) {
		t.Error("G1 choosing a source changed the client session keys")
	}
	if !chooseSource(t, a, tt, "") {
		t.Fatal("G3 all sources was not restored through the dropdown")
	}
	if a.sidebarNav.source != "" {
		t.Fatalf("G1 restoring all sources left range=%q", a.sidebarNav.source)
	}
	if len(a.filteredGroups()) == 0 || a.selected != target {
		t.Error("G1 restoring all sources lost rows or changed selection")
	}
	// Single source must not offer a dropdown that cannot change anything.
	single := focusTestApp(t)
	st2 := ui.NewTester(single.View, 1240, 820)
	st2.Frame()
	if _, ok := st2.Find(S("sidebar.sourceFilter")); ok {
		t.Error("G1 single source renders a range dropdown")
	}
}

// chooseSource picks a source through the real dropdown: open the trigger, find
// the option on screen, click it, and require the state to have followed. An
// implementation that assigns a.sidebarNav.source directly has no popup for the
// first assertion to find, so it fails here rather than passing silently.
func chooseSource(t *testing.T, a *App, tt *ui.Tester, id core.SourceID) bool {
	t.Helper()
	if err := tt.Click(S("sidebar.sourceFilter")); err != nil {
		t.Fatalf("G3 the range trigger cannot be opened: %v", err)
	}
	tt.Frame()
	option := S("sidebar.allSources")
	if id != "" {
		option = view.SourceLabel(core.Source{ID: id, Name: "Fixture " + string(id)})
	}
	if _, ok := tt.Find(option); !ok {
		t.Fatalf("G3 the trigger opened no popup: %q is not on screen", option)
	}
	if err := tt.Click(option); err != nil {
		t.Fatalf("G3 the %q option cannot be chosen: %v", option, err)
	}
	tt.Frame()
	if a.sidebarNav.source != id {
		t.Fatalf("G3 choosing %q left the range at %q", id, a.sidebarNav.source)
	}
	return true
}

// drawn reports whether the frame currently draws want anywhere, which is how
// the range trigger's own text can be checked: the trigger's label is a drawn
// text node, not part of its accessibility rectangle.
func drawn(tt *ui.Tester, want string) bool {
	for _, text := range tt.Texts() {
		if text == want {
			return true
		}
	}
	return false
}

// G2: the old groups keep their data and stay reachable from one entry.
func TestLegacyGroupsStayAndStayReachable(t *testing.T) {
	a := focusTestApp(t)
	k := core.SessionKey{Source: "H", ID: "recent"}
	id, err := a.localGroups().Create("R10 kept group")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.localGroups().Assign(id, k, true); err != nil {
		t.Fatal(err)
	}
	before := a.local.All()
	sourcesBefore := a.settings.Get().Sources
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find(S("groups.manageLabel")); ok {
		t.Error("G2 the default header still offers the groups manager")
	}
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatalf("G2 panel entry unusable: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("sidebar.filterTools")); err != nil {
		t.Fatalf("G2 tools entry unusable: %v", err)
	}
	tt.Frame()
	entryRect, ok := tt.Find(S("groups.legacyLabel"))
	if !ok {
		t.Fatal("G2 no keyboard-reachable legacy groups entry")
	}
	if err := tt.Click(S("groups.legacyLabel")); err != nil {
		t.Fatalf("G2 entry not usable: %v", err)
	}
	tt.Frame()
	if a.groupManager == nil {
		t.Fatal("G2 the legacy entry did not open the group manager")
	}
	if a.selected != k || !a.hasSel {
		t.Errorf("G2 opening groups changed selection to %v", a.selected)
	}
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Error("G2 opening groups wrote local state")
	}
	if !reflect.DeepEqual(sourcesBefore, a.settings.Get().Sources) {
		t.Error("G2 groups were migrated into sources")
	}
	groups := a.localGroups().All()
	found := false
	for _, g := range groups {
		if g.ID == id && len(g.Members) > 0 {
			found = true
		}
	}
	if !found {
		t.Error("G2 the saved group or its membership disappeared")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.groupManager != nil {
		t.Error("G2 Escape did not close the group manager")
	}
	t.Logf("G2 entry bounds=%+v; group %q kept with %d saved groups", entryRect, id, len(groups))
}

// G3: the panel is closed by default, holds the controls, keeps its conditions
// when closed, and clears only the conditions.
func TestFilterPanelHoldsControlsAndKeepsConditions(t *testing.T) {
	a := focusTestApp(t)
	target := a.selected
	before := a.local.All()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.sidebarNav.panel {
		t.Fatal("G3 the panel starts open")
	}
	for _, key := range []string{"sidebar.filter", "sidebar.hasDraft", "sidebar.pinnedOnly", "sidebar.sortRecent"} {
		if _, ok := tt.Find(S(key)); ok {
			t.Errorf("G3 %q renders while the panel is closed", key)
		}
	}
	name := a.sidebarItems()[0].row.Title
	beforeRow, found := tt.Find(name)
	if !found {
		t.Fatalf("missing session row %q", name)
	}
	// Reach the panel entry from the keyboard alone.
	reached := false
	for i := 0; i < 40; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused(S("sidebar.filtersLabel")) {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatal("G3 the panel entry is not reachable by Tab")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.sidebarNav.panel {
		t.Fatal("G3 Enter did not open the panel")
	}
	if after, ok := tt.Find(name); !ok || beforeRow != after {
		t.Fatalf("opening filters moved the session list: %+v → %+v", beforeRow, after)
	}
	tt.ClickAt(1100, 760)
	tt.Frame()
	if a.sidebarNav.panel {
		t.Fatal("clicking outside did not dismiss filters")
	}
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, key := range []string{"sidebar.filter", "sidebar.hasDraft", "sidebar.pinnedOnly", "sidebar.sortRecent"} {
		if _, ok := tt.Find(S(key)); !ok {
			t.Errorf("G3 the open panel is missing %q", key)
		}
	}
	if a.sidebarNav.sort != orderDefault {
		t.Errorf("G3 default order is %d, want newest first", a.sidebarNav.sort)
	}
	if err := tt.Click(S("sidebar.sortOldest")); err != nil {
		t.Fatalf("G3 sort control unusable: %v", err)
	}
	tt.Frame()
	if a.sidebarNav.sort != orderOldest {
		t.Error("G3 the order did not change")
	}
	settings, err := store.Open(filepath.Dir(a.settings.Path()))
	if err != nil {
		t.Fatal(err)
	}
	reopened := New(nil, settings, a.local)
	defer reopened.Close()
	if reopened.sidebarNav.sort != orderOldest || reopened.sidebarNav.panel {
		t.Fatalf("G3 reopening restored the wrong sort or panel state: %+v", reopened.sidebarNav)
	}
	a.sidebarNav.query = "Recent"
	tt.Frame()
	// The count is the heading's own state now, so it shows without opening the
	// panel, and it is one accessible statement rather than two numbers.
	if n := countNamed(tt, fmt.Sprintf(S("sidebar.countLabel"), "1 / 3")); n != 1 {
		t.Errorf("G3 the heading does not count the narrowed list once (%d nodes)", n)
	}
	// Escape closes and hands the focus back to the entry.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sidebarNav.panel {
		t.Fatal("G3 Escape did not close the panel")
	}
	if !tt.Focused(S("sidebar.filtersLabel")) {
		t.Error("G3 Escape did not return the focus to the panel entry")
	}
	if a.sidebarNav.query != "Recent" {
		t.Error("G3 closing the panel dropped its conditions")
	}
	// Clearing lives in the panel that sets the conditions, not on a banner
	// under the heading.
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatalf("G3 the panel entry is unusable: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("sidebar.filterReset")); err != nil {
		t.Fatalf("G3 reset action unusable: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sidebarNav.query != "" || a.sidebarFiltersActive() {
		t.Error("G3 clear did not drop the conditions")
	}
	if a.selected != target || !a.hasSel {
		t.Error("G3 clearing changed the selection")
	}
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Error("G3 the panel wrote local state")
	}
}

// G4: a single source does not repeat itself on every row, and several sources
// still say which one a row came from.
func TestSessionRowIdentityIsNotRepeated(t *testing.T) {
	single := focusTestApp(t)
	tt := ui.NewTester(single.View, 1240, 820)
	tt.Frame()
	first := single.sidebarItems()[0].row
	title, titleOK := tt.Find(first.Title)
	source, sourceOK := tt.Find(S("sidebar.local"))
	age, ageOK := tt.Find(view.Ago(first.Session.Updated, time.Now()))
	if !titleOK || !sourceOK || !ageOK || source.Y <= title.Y || source.Y >= title.Y+RowHeight || age.X <= source.X {
		t.Errorf("G4 source and time should share a line under its title: title=%+v source=%+v time=%+v", title, source, age)
	}
	for _, it := range single.sidebarItems() {
		if it.header || it.next {
			continue
		}
		// The row's accessible label is the production one: building it by hand
		// here let the label gain a status suffix without this gate noticing.
		label := sidebarRowLabel(it.row, single.sourceName(it.row.Session.Source))
		node, ok := tt.Access(label)
		if !ok {
			t.Fatalf("G4 row %q missing from the tree", it.row.Title)
		}
		_ = node
		for _, text := range tt.Texts() {
			if text == string(it.row.Session.Source)+" · "+sourceSection(single.settings.Get(), single.sourceOf(it.row.Session.Source)).title()+" · "+view.SourceLabel(single.sourceOf(it.row.Session.Source)) {
				t.Errorf("G4 single-source row repeats its identity: %q", text)
			}
		}
	}
	multi := r10TwoSources(t)
	mt := ui.NewTester(multi.View, 1240, 820)
	mt.Frame()
	if !mt.HasText("Fixture A") {
		t.Error("header did not show the named source")
	}
	for _, text := range mt.Texts() {
		if strings.HasPrefix(text, "A · ") || strings.HasPrefix(text, "B · ") {
			t.Errorf("header exposed a source identifier: %q", text)
		}
	}
	for _, id := range []core.SourceID{"A", "B"} {
		label := "Recent conversation · " + multi.sourceName(id) + " · " + string(id) + " / recent"
		if _, ok := mt.AccessByRole(ui.RoleButton, label); !ok {
			t.Errorf("session row %q is missing its accessible identity", label)
		}
	}
}

func TestHermesSidebarUsesOneChronologicalList(t *testing.T) {
	a := focusTestApp(t)
	a.local.Update(core.SessionKey{Source: "H", ID: "pin"}, func(s *store.SessionLocal) { s.Pinned = true })
	before := a.local.All()
	for _, order := range []int{orderDefault, orderOldest} {
		a.sidebarNav.sort = order
		items := a.sidebarItems()
		if len(items) != 3 {
			t.Fatalf("expected three conversations, got %d items", len(items))
		}
		for i, item := range items {
			if item.header {
				t.Fatal("Hermes list contains a section header")
			}
			if i > 0 {
				a, b := items[i-1].row.Session.Updated, item.row.Session.Updated
				if order == orderDefault && a.Before(b) || order == orderOldest && a.After(b) {
					t.Fatal("Hermes list did not follow the selected time order")
				}
			}
		}
	}
	if a.selected != (core.SessionKey{Source: "H", ID: "recent"}) || !reflect.DeepEqual(before, a.local.All()) {
		t.Error("sorting changed the selection or wrote local state")
	}
}

// r10Keep makes the local groups file path explicit in the evidence report.
func r10GroupsPath(a *App) string {
	return filepath.Join(filepath.Dir(a.settings.Path()), "groups.json")
}

var _ = r10GroupsPath
var _ = view.SourceLabel
