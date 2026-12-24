package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func r10Header(t *testing.T, a *App, w, h int) (controls []string, // R10: the sources are the only range entry, and the rest of the header lives
	// in one explicit panel. These helpers measure the real sidebar view, not a
	// hand-built copy of it.
	// r10Header counts only the sidebar header's own focusable controls: the
	// transcript toolbar, footer and composer are not part of this budget.
	// G0: window actions live in the top navigation, the filter entry remains
	// available, and the first session row stays reachable without a tall toolbar.
	// These conditions live in the panel, not in the default header (R10/R13),
	// so this list names the entries that still exist and must not appear
	// here.
	// The narrow layout shows one pane; with nothing selected that pane is the
	// session list, which is where the header budget has to hold too.
	// G1: a source choice filters the list and nothing else.
	// Drive the real dropdown. chooseSource does the two clicks and proves the
	// popup was really on screen; a test that only assigns a.sidebarNav.sources.Get()
	// cannot satisfy it, because there would be no option to find.
	// The trigger's visible text is the range: it must stop saying "all sources"
	// and start naming the chosen one, or the click changed state invisibly.
	// Single source must not offer a dropdown that cannot change anything.
	// chooseSource picks a source through the real dropdown: open the trigger, find
	// the option on screen, click it, and require the state to have followed. An
	// implementation that assigns a.sidebarNav.sources.Get() directly has no popup for the
	// first assertion to find, so it fails here rather than passing silently.
	// drawn reports whether the frame currently draws want anywhere, which is how
	// the range trigger's own text can be checked: the trigger's label is a drawn
	// text node, not part of its accessibility rectangle.
	// G3: the panel is closed by default, holds the controls, keeps its conditions
	// when closed, and clears only the conditions.
	// Reach the panel entry from the keyboard alone.
	// The panel holds no search field: the sidebar has one of its own in the row above
	// the trigger, and a second field filtering the same list was two answers to one
	// question, with the worse one inside a popup that has to be opened first.
	// The count is the heading's own state now, so it shows without opening the
	// panel, and it is one accessible statement rather than two numbers.
	// Escape closes and hands the focus back to the entry.
	// Clearing lives in the panel that sets the conditions, not on a banner
	// under the heading.
	// G4: a single source does not repeat itself on every row, and several sources
	// still say which one a row came from.
	// Local is the ordinary case and carries no mark: a pill saying "Local" on
	// every row is a column of identical words, and it costs the title the width
	// it needs. Only the exception — another machine — is worth one.
	// The row's accessible label is the production one: building it by hand
	// here let the label gain a status suffix without this gate noticing.
	firstRowY float32, found bool) {
	t.Helper()
	tt := ui.NewTester(a.View, float32(w), float32(h))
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
		if node, ok := tt.AccessNamed(sidebarRowLabel(it.row, a.sourceName(it.row.Session.Source))); ok {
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
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes, Name: "Fixture " + string(id)}, func(core.Source) (adapter.Adapter, error) {
			return testFixture{}, nil
		})
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(a.client.Sessions()) != 6 && time.Now().Before(deadline) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 6 {
		t.Fatal("G0 two-source fixture unavailable")
	}
	a.selected.Set(core.SessionKey{Source: "A", ID: "recent"})
	a.hasSel.Set(true)
	a.setSettings(func(s *store.Settings) {
		s.InventoryOrder = []string{"hermes", "herdr", "history"}
	})
	a.setInventory(inventoryHermes)
	return a
}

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
	for _, banned := range []string{S("sidebar.filter"), S("sidebar.hasDraft"), S("sidebar.pinnedOnly"), S("sidebar.unread")} {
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
	narrow := focusTestApp(t)
	narrow.hasSel.Set(false)
	narrow.selected.Set(core.SessionKey{})
	narrowControls, narrowY, ok := r10Header(t, narrow, 640, 820)
	if !ok || narrowY > 200 {
		t.Errorf("G0 narrow first session row at y=%.1f (found=%t), want at most 200", narrowY, ok)
	}
	checkControls("narrow", narrowControls)
	t.Logf("G0 header controls=%d (%v); first row y=%.1f wide, %.1f narrow (%v)", len(controls), controls, firstY, narrowY, narrowControls)
}

func TestSourceScopeOnlyFilters(t *testing.T) {
	a := r10TwoSources(t)
	target := a.selected.Get()
	a.local.Update(target, func(s *store.SessionLocal) {
		s.Draft, s.Queue = "R10 keep draft", []string{"R10 keep queued"}
	})
	before := a.local.All()
	keysBefore := make([]core.SessionKey, 0, len(a.client.Sessions()))
	for _, s := range a.client.Sessions() {
		keysBefore = append(keysBefore, s.Key())
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// Choices live collected in the filter panel, not as a row of chips in
	// the sidebar header.
	if _, ok := tt.Find("Fixture B"); ok {
		t.Fatal("G1 source choices are still flat in the sidebar header")
	}
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatalf("G3 filter panel cannot be opened: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Fixture B"); err != nil {
		t.Fatalf("G3 source row cannot be pressed: %v", err)
	}
	tt.Frame()
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{"B"}) {
		t.Fatalf("G1 the source row did not narrow the range (sources=%v); clicking it must be what filters", got)
	}
	if !drawn(tt, S("sidebar.oneSource")) {
		t.Error("G1 active scope summary is not drawn in the header strip")
	}
	for _, g := range a.filteredGroups() {
		for _, row := range g.Rows {
			if row.Session.Source != "B" {
				t.Errorf("G1 range kept %v from another source", row.Session.Key())
			}
		}
	}
	// Multi-select: adding another source shows both lists at once, and the
	// panel stays open while several are chosen.
	if err := tt.Click("Fixture A"); err != nil {
		t.Fatalf("G3 second source row cannot be pressed: %v", err)
	}
	tt.Frame()
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{"A", "B"}) {
		t.Fatalf("G1 multi-select kept %v, want both A and B", got)
	}
	seen := map[core.SourceID]bool{}
	for _, g := range a.filteredGroups() {
		for _, row := range g.Rows {
			seen[row.Session.Source] = true
		}
	}
	if !seen["A"] || !seen["B"] {
		t.Errorf("G1 multi-select did not show both sources: %v", seen)
	}
	st := a.local.Get(target)
	if a.selected.Get() != target || !a.hasSel.Get() {
		t.Errorf("G1 range changed selection: %v hasSel=%t", a.selected.Get(), a.hasSel.Get())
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
	if err := tt.Click(S("sidebar.allSources")); err != nil {
		t.Fatalf("G3 All row cannot be pressed: %v", err)
	}
	tt.Frame()
	if len(a.sidebarNav.sources.Get()) != 0 {
		t.Fatalf("G1 restoring all sources left range=%v", a.sidebarNav.sources.Get())
	}
	if len(a.filteredGroups()) == 0 || a.selected.Get() != target {
		t.Error("G1 restoring all sources lost rows or changed selection")
	}
	single := focusTestApp(t)
	st2 := ui.NewTester(single.View, 1240, 820)
	st2.Frame()
	if _, ok := st2.Find(S("sidebar.sourceFilter")); ok {
		t.Error("G1 single source renders a range dropdown")
	}
}

func drawn(tt *ui.Tester, want string) bool {
	for _, text := range tt.Texts() {
		if text == want {
			return true
		}
	}
	return false
}

func TestFilterPanelHoldsControlsAndKeepsConditions(t *testing.T) {
	a := focusTestApp(t)
	target := a.selected.Get()
	before := a.local.All()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.sidebarNav.panel.Get() {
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
	if !a.sidebarNav.panel.Get() {
		t.Fatal("G3 Enter did not open the panel")
	}
	if after, ok := tt.Find(name); !ok || beforeRow != after {
		t.Fatalf("opening filters moved the session list: %+v → %+v", beforeRow, after)
	}
	tt.ClickAt(ui.Point{X: 1100, Y: 760})
	tt.Frame()
	if a.sidebarNav.panel.Get() {
		t.Fatal("clicking outside did not dismiss filters")
	}
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, key := range []string{"sidebar.hasDraft", "sidebar.pinnedOnly", "sidebar.sortRecent"} {
		if _, ok := tt.Find(S(key)); !ok {
			t.Errorf("G3 the open panel is missing %q", key)
		}
	}
	if _, ok := tt.Find(S("sidebar.filter")); ok {
		t.Error("the filter panel repeats the sidebar's search field")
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
	if reopened.sidebarNav.sort != orderOldest || reopened.sidebarNav.panel.Get() {
		t.Fatalf("G3 reopening restored the wrong sort or panel state: %+v", reopened.sidebarNav)
	}
	a.sidebarNav.query = "Recent"
	a.refresh()
	tt.Frame()
	if n := countNamed(tt, fmt.Sprintf(S("sidebar.countLabel"), "1 / 3")); n != 1 {
		t.Errorf("G3 the heading does not count the narrowed list once (%d nodes)", n)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sidebarNav.panel.Get() {
		t.Fatal("G3 Escape did not close the panel")
	}
	if !tt.Focused(S("sidebar.filtersLabel")) {
		t.Error("G3 Escape did not return the focus to the panel entry")
	}
	if a.sidebarNav.query != "Recent" {
		t.Error("G3 closing the panel dropped its conditions")
	}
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
	if a.selected.Get() != target || !a.hasSel.Get() {
		t.Error("G3 clearing changed the selection")
	}
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Error("G3 the panel wrote local state")
	}
}

func TestSessionRowIdentityIsNotRepeated(t *testing.T) {
	single := focusTestApp(t)
	tt := ui.NewTester(single.View, 1240, 820)
	tt.Frame()
	first := single.sidebarItems()[0].row
	title, titleOK := tt.Find(first.Title)
	age, ageOK := tt.Find(view.Ago(first.Session.Updated, time.Now()))
	if _, ok := tt.Find(S("sidebar.local")); ok {
		t.Error("G4 a local row marks itself local")
	}
	if !titleOK || !ageOK || age.Y <= title.Y || age.Y >= title.Y+RowHeight {
		t.Errorf("G4 the time should share a line under its title: title=%+v time=%+v", title, age)
	}
	for _, it := range single.sidebarItems() {
		if it.header || it.next {
			continue
		}
		label := sidebarRowLabel(it.row, single.sourceName(it.row.Session.Source))
		node, ok := tt.AccessNamed(label)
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
	a.local.Update(core.SessionKey{Source: "H", ID: "pin"}, func(s *store.SessionLocal) {
		s.Pinned = true
	})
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
	if a.selected.Get() != (core.SessionKey{Source: "H", ID: "recent"}) || !reflect.DeepEqual(before, a.local.All()) {
		t.Error("sorting changed the selection or wrote local state")
	}
}

var _ = view.SourceLabel

// On a phone the source choices are collected in the filter sheet too: the
// sheet stays open while several hosts/tools are toggled.
func TestPhoneSourceFilterSelectsSeveral(t *testing.T) {
	a := r10TwoSources(t)
	a.platform = "ios"
	a.hasSel.Set(false)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatalf("open filter sheet: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Fixture B"); err != nil {
		t.Fatalf("choose first source: %v", err)
	}
	tt.Frame()
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{"B"}) {
		t.Fatalf("filter sheet chose %v, want only B", got)
	}
	if _, ok := tt.Find("Fixture A"); !ok {
		t.Fatal("filter sheet closed after choosing one source")
	}
	if err := tt.Click("Fixture A"); err != nil {
		t.Fatalf("choose second source: %v", err)
	}
	tt.Frame()
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{"A", "B"}) {
		t.Fatalf("filter sheet kept %v, want both A and B", got)
	}
	if err := tt.Click(S("sidebar.allSources")); err != nil {
		t.Fatalf("choose all sources: %v", err)
	}
	tt.Frame()
	if len(a.sidebarNav.sources.Get()) != 0 {
		t.Fatalf("All left %v selected", a.sidebarNav.sources.Get())
	}
}
