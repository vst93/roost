package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// herdrListFixture is a herdr runtime with four panes in one workspace: two
// agents and two shells, each on its own tab.
type herdrListFixture struct {
	workspaceFixture
}

func (herdrListFixture) List(_ context.Context) ([]core.Session, error) {
	var out []core.Session
	for i, p := range []struct {
		id, title string
		terminal  bool
		order     int
	}{
		{"w1:p1", "first", false, 1},
		{"w1:p2", "second", false, 2},
		{"w1:p3", "third", true, 3},
		{"w1:p4", "fourth", true, 4},
	} {
		agent := "pi"
		if p.terminal {
			agent = ""
		}
		id := p.id
		out = append(out, core.Session{
			ID: id, Title: p.title, Agent: agent, Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
			Tab: "w1:t" + string(rune('1'+i)), TabLabel: p.title, TabOrder: p.order,
			TerminalID: "term-" + id, TerminalOnly: p.terminal,
		})
	}
	return out, nil
}

func phoneHerdrListApp(t *testing.T, grouping int) (*App, *ui.Tester) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return herdrListFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = grouping
	a.hasSel.Set(false)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	return a, tt
}

// On a phone the list row is a taller thumb target and has no inline close
// button: closing lives in the row's long-press menu.
func TestPhoneListRowIsTallerAndHasNoInlineClose(t *testing.T) {
	a, tt := phoneHerdrListApp(t, groupNone)
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	if len(rows) != 4 {
		t.Fatalf("sidebar has %d rows, want 4", len(rows))
	}
	b := a.sidebarRows[rows[0].Session.Key()].Bounds()
	if b.H < RowHeight+Space8-0.5 {
		t.Errorf("phone row is %g high, want at least %g", b.H, RowHeight+Space8)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.close")); ok {
		t.Error("the phone row still draws an inline close button")
	}
	// Desktop keeps the 48-point row.
	d := newTestNoSource(t)
	t.Cleanup(d.client.Close)
	d.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return herdrListFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}, nil
	})
	waitSessions(t, d)
	d.setInventory(inventoryHerdr)
	d.hasSel.Set(false)
	dtt := ui.NewTester(d.View, 1240, 820)
	dtt.Frame()
	drows := sidebarSessionRows(d.sidebarFeed.Get())
	if got := d.sidebarRows[drows[0].Session.Key()].Bounds().H; got != RowHeight {
		t.Errorf("desktop row is %g high, want %g", got, RowHeight)
	}
}

// A phone cannot drag a row (the finger scrolls the list), so the row's menu
// carries Move up / Move down and the drag is off.
func TestPhoneRowMenuMovesRowsInsteadOfDrag(t *testing.T) {
	a, tt := phoneHerdrListApp(t, groupNone)
	if a.reorderable() {
		t.Fatal("the phone list is draggable; a drag fights the scroll")
	}
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	if rows[0].Session.ID != "w1:p1" {
		t.Fatalf("first row is %s", rows[0].Session.ID)
	}
	tt.SetSystemMenus(true)
	b := a.sidebarRows[rows[2].Session.Key()].Bounds()
	p := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	tt.Frame()
	if !tt.HasText(S("sidebar.moveUp")) && len(tt.Menu()) == 0 {
		t.Fatalf("long press did not open the row menu: %v", tt.Texts())
	}
	// Use the command directly: the menu item calls it.
	s, _ := a.client.Session(core.SessionKey{Source: "herdr", ID: "w1:p3"})
	a.moveRowBy(s, -1)
	rows = sidebarSessionRows(a.sidebarFeed.Get())
	if rows[1].Session.ID != "w1:p3" || rows[2].Session.ID != "w1:p2" {
		t.Fatalf("after moving up the list is [%s %s %s %s]",
			rows[0].Session.ID, rows[1].Session.ID, rows[2].Session.ID, rows[3].Session.ID)
	}
	// Desktop still drags.
	d := newTestNoSource(t)
	t.Cleanup(d.client.Close)
	d.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return herdrListFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}, nil
	})
	waitSessions(t, d)
	d.setInventory(inventoryHerdr)
	if !d.reorderable() {
		t.Error("the desktop herdr list lost its drag")
	}
}

// On a phone the settings page is an index of sections: each is a full-width
// row, opening one pushes a page with a back arrow, and back walks out
// editor → list → index → chat.
func TestPhoneSettingsIndexAndBackStack(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !a.settingsRoot {
		t.Fatal("phone settings did not open on the index")
	}
	for _, page := range settingsPreferencePages {
		if settingsPageHiddenOnPhone(page) {
			continue // the phone index hides the desktop-only pages
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, page.title()); !ok {
			t.Errorf("the settings index has no %q row: %v", page.title(), tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("settings.sources")); !ok {
		t.Error("the settings index has no Sources row")
	}
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settingsRoot || a.settingsPage != settingsAppearancePage {
		t.Fatalf("appearance page did not open: root=%v page=%v", a.settingsRoot, a.settingsPage)
	}
	if err := tt.Click(S("settings.returnContent")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settingsRoot || a.screen.Peek() != ScreenSettings {
		t.Fatalf("back did not return to the index: root=%v screen=%v", a.settingsRoot, a.screen.Peek())
	}
	if err := tt.Click(S("settings.sources")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settingsRoot || !a.settingsSources {
		t.Fatal("sources list did not open")
	}
	// Back from the list → index, then back closes settings.
	a.backSettings(true)
	if !a.settingsRoot {
		t.Fatal("back from the sources list did not reach the index")
	}
	a.backSettings(true)
	if a.screen.Peek() != ScreenChat {
		t.Fatal("back from the index did not close settings")
	}
	// Desktop still opens on the appearance page with the tab row.
	d := newTest(t)
	t.Cleanup(d.client.Close)
	waitSessions(t, d)
	d.openSettings()
	if d.settingsRoot {
		t.Error("desktop settings opened on the phone index")
	}
}

// The phone's recent prompts open on a tap, as a column of full-width rows —
// the hover fan is a pointer's thing.
func TestPhonePromptHistoryOpensOnTapAndIsTouchSized(t *testing.T) {
	a := phoneAppWithHistory(t, false)
	if a.phone() == false {
		t.Fatal("not a phone")
	}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("composer.history"))
	if !ok {
		t.Fatalf("no history button: %v", tt.Texts())
	}
	// A finger tap, not a mouse click: hover opens it on desktop only.
	tt.FingerDown(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tt.FingerUp(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	row, ok := tt.AccessByRole(ui.RoleButton, S("composer.historyUse")+": Find the flaky test")
	if !ok {
		t.Fatalf("the tap did not open the history list: %v", tt.Texts())
	}
	if row.Bounds.H < TouchTarget || row.Bounds.W < float32(300) {
		t.Errorf("history row is %g×%g, want a full-width thumb target", row.Bounds.W, row.Bounds.H)
	}
}

// phoneAppWithHistory is a phone app with one sent prompt in the open session.
// withModel also puts a model on the session's route.
func phoneAppWithHistory(t *testing.T, withModel bool) *App {
	t.Helper()
	a := r11App(t, 2, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage, Text: "ok"})
	a.platform = "ios"
	g := a.groups()
	k := g[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	if withModel {
		if s, ok := a.client.Session(k); ok {
			s.Model, s.Provider = "claude-sonnet-4.5", "anthropic"
			a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
		}
	}
	// The last sent prompt is the window's own record; the runtime transcript
	// is reloaded by the notice above and would drop an event put in by hand.
	a.local.Update(k, func(st *store.SessionLocal) { st.LastSent = "Find the flaky test" })
	a.saveReading()
	a.refresh()
	return a
}

// A phone's system back returns from a conversation to the session list; a
// desktop's Escape does not.
func TestPhoneBackFromConversationReturnsToList(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.hasSel.Get() {
		t.Error("system back did not return to the list on a phone")
	}
	d := newTest(t)
	t.Cleanup(d.client.Close)
	waitSessions(t, d)
	g = d.groups()
	d.open(g[0].Rows[0].Session.Key())
	waitLoad(t, d)
	dtt := ui.NewTester(d.View, 1240, 820)
	dtt.Frame()
	dtt.Key(0, ui.KeyEscape)
	dtt.Frame()
	if !d.hasSel.Get() {
		t.Error("Escape closed the conversation on desktop")
	}
}

// The phone's composer keeps its history button on a tap, and the footer
// still fits at 320 points.
func TestPhoneComposerFooterFitsAt320(t *testing.T) {
	a := phoneAppWithHistory(t, true)
	tt := ui.NewTester(a.View, 320, 740)
	tt.Frame()
	tt.Frame()
	for _, label := range []string{S("composer.attach"), S("composer.history"), S("composer.send")} {
		n, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Errorf("no %q control at 320: %v", label, tt.Texts())
			continue
		}
		if n.Bounds.W < TouchTarget || n.Bounds.H < TouchTarget || n.Bounds.X < 0 || n.Bounds.X+n.Bounds.W > 320 {
			t.Errorf("%q is %+v at 320, want a thumb target inside the window", label, n.Bounds)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": claude-sonnet-4.5"); !ok {
		t.Errorf("the route control is missing at 320: %v", tt.Texts())
	}
	_ = time.Second
}
