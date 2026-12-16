package app

import (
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

func TestSettingsOpensOnAppearance(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	if a.settingsPage != settingsAppearancePage {
		t.Fatalf("settings opened on page %d, want appearance", a.settingsPage)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeDark")); !ok {
		t.Fatalf("appearance controls are not on screen: %v", tt.Texts())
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
