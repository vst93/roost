package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

// Chinese labels are shorter than their English counterparts; the options
// should take that room instead of leaving a fixed blank column and squeezing
// 跟随系统.
func TestQuickSettingsChineseOptionsFit(t *testing.T) {
	previous := i18n.Get()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.ZH)
	a := newTestNoSource(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	gear, ok := tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatal("settings button missing")
	}
	tt.MoveTo(ui.Point{X: gear.Bounds.X + gear.Bounds.W/2, Y: gear.Bounds.Y + gear.Bounds.H/2})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	radio, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeSystem"))
	if !ok {
		t.Fatalf("quick theme choices missing: %v", tt.Texts())
	}
	if radio.Bounds.W < 60 {
		t.Fatalf("Chinese theme option is only %.1f points wide", radio.Bounds.W)
	}
	label, ok := tt.Find(S("settings.theme"))
	if !ok {
		t.Fatal("theme label missing")
	}
	if gap := radio.Bounds.X - (label.X + label.W); gap > 16 {
		t.Fatalf("theme label leaves a %.1f-point blank before the options", gap)
	}
	if txt, ok := tt.AccessByRole(ui.RoleText, S("settings.themeSystem")); ok {
		if txt.Bounds.X < radio.Bounds.X || txt.Bounds.X+txt.Bounds.W > radio.Bounds.X+radio.Bounds.W {
			t.Fatalf("option text overflows its segment: text=%+v segment=%+v", txt.Bounds, radio.Bounds)
		}
	}
}

func TestSettingsOpensOnGeneral(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	if a.settingsPage != settingsGeneralPage {
		t.Fatalf("settings opened on page %d, want general", a.settingsPage)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("settings.language")) || !tt.HasText(S("settings.notifications")) {
		t.Fatalf("general controls are not on screen: %v", tt.Texts())
	}
	if tt.HasText(S("local.intro")) {
		t.Fatal("the local services page was still showing")
	}
}

// The wide remote page keeps its Add action in the saved-source column while a
// source is open for editing.
func TestRemoteSourceEditorKeepsAddVisible(t *testing.T) {
	src := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "https://fixture.invalid"}
	a := settingsSourcesApp(t, settingsRemote, src)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click("Cloud · cloud"); err != nil {
		t.Fatalf("open saved source: %v", err)
	}
	tt.Frame()
	if a.form.editing == nil || a.form.editing.ID != src.ID {
		t.Fatal("source editor did not open")
	}
	add, ok := tt.AccessByRole(ui.RoleButton, S("remote.add"))
	if !ok || add.Bounds.W == 0 {
		t.Fatalf("Add action disappeared while editing: %v", tt.Texts())
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, S("settings.name"))
	if !ok {
		t.Fatal("source editor fields missing")
	}
	if add.Bounds.X+add.Bounds.W > field.Bounds.X {
		t.Fatalf("Add action and editor overlap: add=%+v field=%+v", add.Bounds, field.Bounds)
	}
}

func TestHerdrFilterPopoverHasItsTitle(t *testing.T) {
	a := focusTestApp(t)
	attachWorkspaceFixture(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	trigger, ok := tt.AccessByRole(ui.RoleButton, S("sidebar.filtersLabel"))
	if !ok {
		t.Fatal("filter button missing")
	}
	tt.ClickAt(ui.Point{X: trigger.Bounds.X + trigger.Bounds.W/2, Y: trigger.Bounds.Y + trigger.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	if !tt.HasText(S("sidebar.filtersAndGrouping")) {
		t.Fatalf("herdr filter popover has no readable title: %v", tt.Texts())
	}
	everyKeyTranslated(t, "sidebar.filtersAndGrouping", "sidebar.noProject")
}

// Moving a facet choice between wrapped rows clears the old row's highlight and
// leaves exactly one selected radio.
func TestWrappedFacetKeepsOneSelection(t *testing.T) {
	a := searchScopeTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	trigger, ok := tt.AccessByRole(ui.RoleButton, S("sidebar.filtersLabel"))
	if !ok {
		t.Fatal("filter button missing")
	}
	tt.ClickAt(ui.Point{X: trigger.Bounds.X + trigger.Bounds.W/2, Y: trigger.Bounds.Y + trigger.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	checked := func() []string {
		var names []string
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleRadio && n.Checked {
				names = append(names, n.Name)
			}
		}
		return names
	}
	before := checked()
	unread, ok := tt.AccessByRole(ui.RoleRadio, S("sidebar.unread"))
	if !ok {
		t.Fatalf("wrapped status option missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: unread.Bounds.X + unread.Bounds.W/2, Y: unread.Bounds.Y + unread.Bounds.H/2})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	after := checked()
	if len(after) != len(before) {
		t.Fatalf("wrapped facet left %d selected radios %v, want %d %v", len(after), after, len(before), before)
	}
	if a.sidebarNav.filter != statusUnread {
		t.Fatalf("status filter = %d, want unread", a.sidebarNav.filter)
	}
}

// Local sources still use the seven-kind select; picking a kind updates the
// visible trigger and the form.
func TestLocalKindSelectUpdatesItsLabel(t *testing.T) {
	a := settingsSourcesApp(t, settingsLocal)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("local.advanced")); err != nil {
		t.Fatalf("open local manual source: %v", err)
	}
	tt.Frame()
	kind, ok := tt.AccessByRole(ui.RolePopUpButton, S("settings.kind"))
	if !ok {
		t.Fatalf("local source has no kind selector: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: kind.Bounds.X + kind.Bounds.W/2, Y: kind.Bounds.Y + kind.Bounds.H/2})
	tt.Frame()
	item, ok := tt.AccessNamed("herdr")
	if !ok {
		t.Fatalf("kind options did not show: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: item.Bounds.X + item.Bounds.W/2, Y: item.Bounds.Y + item.Bounds.H/2})
	tt.Frame()
	if a.form.kind.Get() != 1 || a.form.editing.Kind != core.KindHerdrTUI {
		t.Fatalf("kind = %d/%v, want herdr", a.form.kind.Get(), a.form.editing.Kind)
	}
	if !tt.HasText("herdr") {
		t.Fatalf("the selected kind did not update the trigger: %v", tt.Texts())
	}
}

// The Hermes status facet has five options and keeps them on one row; the
// History grouping facet keeps its three on one row.
func TestFilterFacetsFitOneRow(t *testing.T) {
	if f := sidebarSurfaceFor(inventoryHermes, &sidebarState{}).sections[0].facet; f == nil || f.perRow != 5 {
		t.Fatalf("Hermes status facet perRow = %+v, want 5", f)
	}
	if f := sidebarSurfaceFor(inventoryHistory, &sidebarState{}).group; f == nil || f.perRow != 3 {
		t.Fatalf("History grouping facet perRow = %+v, want 3", f)
	}
	a := searchScopeTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	trigger, ok := tt.AccessByRole(ui.RoleButton, S("sidebar.filtersLabel"))
	if !ok {
		t.Fatal("filter button missing")
	}
	tt.ClickAt(ui.Point{X: trigger.Bounds.X + trigger.Bounds.W/2, Y: trigger.Bounds.Y + trigger.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	needs, ok := tt.AccessByRole(ui.RoleRadio, S("bucket.needsYou"))
	if !ok {
		t.Fatalf("status option missing: %v", tt.Texts())
	}
	base := needs.Bounds.Y + needs.Bounds.H/2
	sameRow := 0
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleRadio && n.Bounds.W > 0 && abs32(n.Bounds.Y+n.Bounds.H/2-base) <= 1 {
			sameRow++
		}
	}
	if sameRow < 5 {
		t.Fatalf("status options are split across rows: only %d share the Needs you row", sameRow)
	}
}

// The sidebar header keeps the brand and tabs on the first row, the search
// field with the list actions on the second, and the scope/count line below.
// The old fixed inventory description is gone; settings sits in the footer with
// a liquid-glass face.
func TestSidebarHeaderIsTwoCompactRows(t *testing.T) {
	a := focusTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	brand, ok := tt.Find("roost")
	if !ok {
		t.Fatal("brand missing")
	}
	search, ok := tt.Find(S("header.search"))
	if !ok || search.W <= 0 || search.H <= 0 {
		t.Fatalf("search field missing or empty: %+v", search)
	}
	filter, ok := tt.Find(S("sidebar.filtersLabel"))
	if !ok {
		t.Fatal("filter missing")
	}
	settings, ok := tt.Find(S("header.settings"))
	if !ok {
		t.Fatal("settings missing")
	}
	if abs32((search.Y+search.H/2)-(filter.Y+filter.H/2)) > 1 {
		t.Fatalf("search and filter should share the action row: search=%+v filter=%+v", search, filter)
	}
	if brand.Y >= search.Y {
		t.Fatalf("brand and inventory switch should be the top row: brand=%+v search=%+v", brand, search)
	}
	if search.Y+search.H > filter.Y+filter.H+Space4 {
		t.Fatalf("search row is out of order: search=%+v filter=%+v", search, filter)
	}
	if settings.Y <= filter.Y+filter.H {
		t.Fatalf("settings should sit in the footer, not the header: settings=%+v filter=%+v", settings, filter)
	}
	for _, fixed := range []string{"Conversations", "Workspaces", "会话", "工作区"} {
		if _, ok := tt.Find(fixed); ok {
			t.Fatalf("fixed inventory description %q is still drawn", fixed)
		}
	}
	rows := r12Rows(tt)
	if len(rows) > 0 && rows[0].Y > 150 {
		t.Fatalf("the first session row starts at y=%.1f, header is still too tall", rows[0].Y)
	}
}

// The source choices live in the filter panel; its rows highlight under the
// pointer and stay open while several are toggled.
func TestSourceFilterPanelSelectsSeveral(t *testing.T) {
	a := r10TwoSources(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
		t.Fatalf("open filter panel: %v", err)
	}
	tt.Frame()
	opt, ok := tt.Find("Fixture B")
	if !ok {
		t.Fatalf("source row missing: %v", tt.Texts())
	}
	px, py := int(opt.X+8), int(opt.Y+opt.H/2)
	rest := tt.Image().RGBAAt(px, py)
	tt.MoveTo(ui.Point{X: opt.X + opt.W/2, Y: opt.Y + opt.H/2})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	hovered := tt.Image().RGBAAt(px, py)
	delta := absInt(int(hovered.R)-int(rest.R)) + absInt(int(hovered.G)-int(rest.G)) + absInt(int(hovered.B)-int(rest.B))
	if delta < 12 {
		t.Fatalf("source row shows no hover effect: rest=%v hovered=%v delta=%d", rest, hovered, delta)
	}
	a.refresh()
	tt.Frame()
	if _, ok := tt.Find("Fixture B"); !ok {
		t.Fatal("an unrelated refresh removed the source row")
	}
	if err := tt.Click("Fixture B"); err != nil {
		t.Fatalf("choose source: %v", err)
	}
	if err := tt.Click("Fixture A"); err != nil {
		t.Fatalf("choose second source: %v", err)
	}
	tt.Frame()
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{"A", "B"}) {
		t.Fatalf("source filter chose %v, want both A and B", got)
	}
}

// The desktop settings page fills the window: the navigation rail hugs the
// window's left edge, the content column is capped and centred in the rest of
// the window, and the page scrollbar rides the window's right edge instead of a
// width-capped box in the middle.
func TestDesktopSettingsFillTheWindowWithTheScrollbarAtTheEdge(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.openSettings()
	for _, tc := range []struct {
		w, h float32
	}{
		{1240, 820},
		{1680, 1050},
	} {
		tt := ui.NewTester(a.View, tc.w, tc.h)
		tt.Frame()
		nav, ok := tt.AccessByRole(ui.RoleButton, S("settings.general"))
		if !ok {
			t.Fatalf("%g: navigation entry missing", tc.w)
		}
		if nav.Bounds.X >= Space24 {
			t.Fatalf("%g: navigation rail is not flush to the left edge: %+v", tc.w, nav.Bounds)
		}
		group, ok := tt.Find(S("settings.groupPreferences"))
		if !ok || group.X >= Space24 {
			t.Fatalf("%g: navigation group heading is not on the left rail: %+v", tc.w, group)
		}
		heading, ok := tt.AccessByRole(ui.RoleHeading, S("settings.general"))
		if !ok {
			t.Fatalf("%g: page heading missing", tc.w)
		}
		wantX := settingsSidebarWidth + (tc.w-settingsSidebarWidth-settingsContentWidth)/2 + Space32
		if abs32(heading.Bounds.X-wantX) > 2 {
			t.Fatalf("%g: page heading starts at %.1f, want %.1f", tc.w, heading.Bounds.X, wantX)
		}
		tt.Close()
	}

	// The scrollbar of a long page sits at the window's right edge, not at the
	// edge of a narrower column inside the window.
	a.showPreferences(settingsShortcutsPage)
	tt := ui.NewTester(a.View, 1240, 500)
	tt.SetPreferences(ui.Preferences{AlwaysShowScrollbars: true})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	canvas := a.pal.conversationCanvas()
	nearEdge := 0
	for x := 1230; x < 1240; x++ {
		for y := 80; y < 480; y++ {
			p := img.RGBAAt(x, y)
			if absInt(int(p.R)-int(canvas.R))+absInt(int(p.G)-int(canvas.G))+absInt(int(p.B)-int(canvas.B)) > 6 {
				nearEdge++
			}
		}
	}
	if nearEdge < 20 {
		t.Fatalf("no scrollbar found at the window's right edge (%d differing pixels)", nearEdge)
	}
	tt.Close()
}

// The General page keeps task settings together under their own section: the
// Tasks switch, its background toggle and the runtime status live in one card,
// away from language and notification behavior.
func TestGeneralSettingsGroupTasksTogether(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	taskHeading, ok := tt.AccessByRole(ui.RoleHeading, S("settings.tasks"))
	if !ok {
		t.Fatalf("Tasks section heading missing: %v", tt.Texts())
	}
	sw, ok := tt.AccessByRole(ui.RoleSwitch, S("settings.tasks"))
	if !ok {
		t.Fatalf("Tasks switch missing: %v", tt.Texts())
	}
	bg, ok := tt.AccessByRole(ui.RoleSwitch, S("settings.tasksBackground"))
	if !ok {
		t.Fatalf("background Tasks switch missing: %v", tt.Texts())
	}
	runtime, ok := tt.Find(S("tasks.runtime.title"))
	if !ok {
		t.Fatalf("runtime status label missing: %v", tt.Texts())
	}
	if sw.Bounds.Y <= taskHeading.Bounds.Y || bg.Bounds.Y <= taskHeading.Bounds.Y || runtime.Y <= taskHeading.Bounds.Y {
		t.Fatalf("Tasks rows sit above their section heading: heading=%+v switch=%+v bg=%+v runtime=%+v", taskHeading, sw.Bounds, bg.Bounds, runtime)
	}
	notify, ok := tt.AccessByRole(ui.RoleSwitch, S("settings.notifications"))
	if !ok {
		t.Fatalf("notifications switch missing: %v", tt.Texts())
	}
	if notify.Bounds.Y >= taskHeading.Bounds.Y {
		t.Fatalf("notifications sit with the Tasks group: %+v", notify.Bounds)
	}
	// The runtime lines stay inside the Tasks card: the section heading is
	// above the whole card, and the next section starts below the runtime row.
	guide, ok := tt.AccessByRole(ui.RoleHeading, S("herdr.guideSettingsTitle"))
	if !ok {
		t.Fatal("herdr section heading missing")
	}
	if runtime.Y+runtime.H > guide.Bounds.Y {
		t.Fatalf("runtime block leaked into the next section: runtime=%+v herdr=%+v", runtime, guide.Bounds)
	}
	tt.Close()
}
