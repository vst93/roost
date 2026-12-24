package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"testing"
	"time"
)

func phoneApp(t *testing.T, platform string) *App {
	t.Helper()
	a := newTest(t)
	a.platform = platform
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	return a
}

// A phone no longer keeps a persistent bottom tab bar: moving between the
// session list and a conversation uses the header drawer/menu and each page
// gets the full height. Hermes has no terminal page, so it shows no
// chat/terminal switch either.
func TestPhoneHasNoPersistentBottomBar(t *testing.T) {
	for _, platform := range []string{"ios", "android", "linux", "windows", "darwin"} {
		a := phoneApp(t, platform)
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		for _, gone := range []string{S("tab.sessions"), S("tab.chat"), S("tab.settings"), S("tab.terminal")} {
			for _, info := range tt.AccessAll() {
				if info.Role != ui.RoleButton {
					continue
				}
				if info.Name == gone && info.Bounds.Y > 700 {
					t.Errorf("platform %q: old bottom tab %q is still drawn at %+v", platform, gone, info.Bounds)
				}
			}
		}
	}
}

// Phone navigation lives in the page headers: the list carries a module menu,
// a create action and Settings, and a conversation carries a sidebar opener
// and the chat/terminal switch without a second overflow button.
func TestPhoneNavigationIsInTheHeaders(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	info, ok := tt.AccessNamed(S("header.sidebar"))
	if !ok {
		t.Fatal("conversation header has no sidebar opener")
	}
	if info.Bounds.H < TouchTarget || info.Bounds.W < TouchTarget {
		t.Errorf("sidebar opener is %g×%g, want a thumb target", info.Bounds.W, info.Bounds.H)
	}
	if _, ok := tt.AccessNamed(S("header.more")); ok {
		t.Error("a phone conversation header still shows a 3-dot overflow")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("tab.terminal")); ok {
		t.Error("a Hermes conversation exposed a terminal switch")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.back")); ok {
		t.Error("a phone conversation header still shows a back arrow")
	}
	a.showSessionList()
	tt.Frame()
	settings, ok := tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatal("phone list header has no Settings control")
	}
	if settings.Bounds.Y > 120 {
		t.Errorf("list Settings control is at y=%g, want it in the header", settings.Bounds.Y)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("tab.sessions")); ok {
		t.Error("list page still draws a bottom Sessions tab button")
	}
}

// The phone list offers a visible floating New action instead of hiding it
// inside the overflow menu; tapping it creates the session directly.
func TestPhoneListHasVisibleNewAction(t *testing.T) {
	a := phoneApp(t, "ios")
	a.showSessionList()
	before := len(a.client.Sessions())
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	newBtn, ok := tt.AccessByRole(ui.RoleButton, S("header.new"))
	if !ok {
		t.Fatalf("phone list has no visible New action: %v", tt.Texts())
	}
	if newBtn.Bounds.W < 48 || newBtn.Bounds.H < 48 || newBtn.Bounds.X < 250 || newBtn.Bounds.Y < 600 {
		t.Errorf("New action is at %+v, want a floating thumb button at the bottom right", newBtn.Bounds)
	}
	if err := tt.Click(S("header.new")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(a.client.Sessions()) <= before {
		waitTickOf(a)
	}
	if got := len(a.client.Sessions()); got <= before {
		t.Fatalf("tapping New did not create a session: %v", tt.Texts())
	}
	tt.Frame()
	// The drawer carries the same visible create action.
	tt.Click(S("header.sidebar"))
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if n, ok := tt.AccessByRole(ui.RoleButton, S("header.new")); !ok || n.Bounds.W < 44 {
		t.Errorf("session drawer has no visible New action: %+v (%v)", n.Bounds, ok)
	}
}

func TestPhoneControlsAreThumbSized(t *testing.T) {
	for _, c := range []struct {
		platform string
		want     string
		size     float32
	}{{"ios", S("header.sidebar"), TouchTarget}, {"android", S("header.sidebar"), TouchTarget}, {"linux", S("header.search"), headerActionSize}} {
		a := phoneApp(t, c.platform)
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		node, ok := tt.AccessNamed(c.want)
		if !ok {
			t.Errorf("platform %q: no header action %q found", c.platform, c.want)
			continue
		}
		if node.Bounds.H < c.size || node.Bounds.W < c.size {
			t.Errorf("platform %q: %q is %g×%g, want at least %g×%g", c.platform, c.want, node.Bounds.W, node.Bounds.H, c.size, c.size)
		}
	}
}

func TestSwipeBackFromTheEdgeOpensTheSessionDrawer(t *testing.T) {
	opens := func(fromX, toX float32) bool {
		a := phoneApp(t, "ios")
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		if !a.hasSel.Get() {
			t.Fatal("no session open to go back from")
		}
		tt.Press(ui.Point{X: fromX, Y: 400}, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: (fromX + toX) / 2, Y: 402})
		tt.Frame()
		tt.MoveTo(ui.Point{X: toX, Y: 404})
		tt.Frame()
		tt.Release(ui.Point{X: toX, Y: 404})
		tt.Frame()
		return a.mobileDrawerOpen()
	}
	if !opens(8, 200) {
		t.Error("a rightward drag from the left edge did not open the session drawer")
	}
	if opens(200, 380) {
		t.Error("a drag that began in the middle of the transcript opened the drawer; it belongs to the scroller")
	}
	if opens(8, 40) {
		t.Error("a short nudge from the edge opened the drawer; the threshold is a quarter of the width")
	}
}

func TestSwipeBackIsOffOnADesktop(t *testing.T) {
	a := phoneApp(t, "linux")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Press(ui.Point{X: 8, Y: 400}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 200, Y: 404})
	tt.Frame()
	tt.Release(ui.Point{X: 200, Y: 404})
	tt.Frame()
	if !a.hasSel.Get() {
		t.Error("a mouse drag navigated away on a desktop")
	}
}

func TestPhoneKeepsSafeAreaInsets(t *testing.T) {
	a := phoneApp(t, "ios")
	a.showSessionList()
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	gear, ok := tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatal("no Settings control in the list header")
	}
	if gear.Bounds.Y < 23.5 || gear.Bounds.Y+gear.Bounds.H > 844-28 {
		t.Errorf("header Settings is %+v, outside the phone's safe area", gear.Bounds)
	}
	list, ok := tt.AccessByRole(ui.RoleList, S("tab.sessions"))
	if !ok {
		t.Fatal("no session list on the phone")
	}
	if list.Bounds.Y < 23.5 || list.Bounds.Y+list.Bounds.H > 844-28+0.5 {
		t.Errorf("session list %+v ignores the phone's safe area", list.Bounds)
	}
	if list.Bounds.Y+list.Bounds.H < 600 {
		t.Errorf("session list ends at %g, leaving the page collapsed", list.Bounds.Y+list.Bounds.H)
	}
}

// The phone drawer is an overlay over the whole window, so it must clear the
// system status bar itself; the conversation body extends under the status bar
// glass so scrolling text shows faintly through it.
func TestPhoneDrawerAndTranscriptClearTheStatusBar(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(44, 0, 34, 0)
	tt.Frame()
	tt.Frame()
	if a.list == nil {
		t.Fatal("conversation has no transcript list")
	}
	if b := a.list.Bounds(); b.Y > .5 || b.Y+b.H < 806 {
		t.Errorf("transcript list %+v does not extend under the status bar", b)
	}
	if err := tt.Click(S("header.sidebar")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	settings, ok := tt.AccessByRole(ui.RoleButton, S("header.settings"))
	if !ok {
		t.Fatalf("drawer has no Settings control: %v", tt.Texts())
	}
	if settings.Bounds.Y < 43.5 {
		t.Errorf("drawer Settings overlaps the status bar: %+v", settings.Bounds)
	}
	newBtn, ok := tt.AccessByRole(ui.RoleButton, S("header.new"))
	if !ok {
		t.Fatalf("drawer has no New action: %v", tt.Texts())
	}
	if newBtn.Bounds.Y+newBtn.Bounds.H > 810.5 {
		t.Errorf("drawer New action overlaps the home indicator: %+v", newBtn.Bounds)
	}
}

func TestPhoneDialogIsASheet(t *testing.T) {
	const w, h = 390, 844
	for _, c := range []struct {
		platform string
		sheet    bool
	}{{"ios", true}, {"android", true}, {"linux", false}} {
		a := newTest(t)
		a.platform = c.platform
		waitSessions(t, a)
		a.openShortcutHelp()
		tt := ui.NewTester(a.View, float32(w), float32(h))
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		d, ok := tt.AccessNamed(S("help.title"))
		if !ok {
			t.Fatalf("platform %q: no dialog found", c.platform)
		}
		b := d.Bounds
		if c.sheet {
			if b.X != 0 || b.W != w {
				t.Errorf("platform %q: sheet is %g wide at x=%g, want the window's %d at 0", c.platform, b.W, b.X, w)
			}
			if bottom := b.Y + b.H; bottom < h-1 {
				t.Errorf("platform %q: sheet ends at y=%g, want the window's bottom %d", c.platform, bottom, h)
			}
		} else {
			if b.X == 0 && b.W == w {
				t.Errorf("platform %q: dialog became full width; a desktop dialog is inset", c.platform)
			}
			if bottom := b.Y + b.H; bottom >= h-1 {
				t.Errorf("platform %q: dialog sits on the window's bottom edge", c.platform)
			}
		}
	}
}

func TestPhoneHeaderFitsTheWindow(t *testing.T) {
	for _, w := range []int{430, 390, 360, 320} {
		a := phoneApp(t, "ios")
		tt := ui.NewTester(a.View, float32(w), 844)
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		fw := float32(w)
		header := 0
		for _, n := range tt.AccessAll() {
			b := n.Bounds
			if b.W <= 0 || b.Y+b.H > ToolbarHeight+16 {
				continue
			}
			header++
			if b.X < -0.5 || b.X+b.W > fw+0.5 {
				t.Errorf("%dpt: header control %q spans x=%g..%g, outside the window", w, n.Name, b.X, b.X+b.W)
			}
		}
		if header == 0 {
			t.Errorf("%dpt: no header controls found", w)
		}
	}
}

func TestEveryPhoneTargetIsThumbSized(t *testing.T) {
	static := map[ui.AccessRole]bool{ui.RoleNone: true, ui.RoleGroup: true, ui.RoleText: true, ui.RoleImage: true, ui.RoleList: true, ui.RoleListItem: true, ui.RoleScroll: true, ui.RoleListBox: true, ui.RoleDialog: true, ui.RolePopup: true, ui.RoleTooltip: true, ui.RoleToolbar: true, ui.RoleTabList: true, ui.RoleMenu: true, ui.RoleMenuBar: true, ui.RoleSeparator: true, ui.RoleStatus: true, ui.RoleProgress: true, ui.RoleTable: true, ui.RoleRow: true, ui.RoleCell: true, ui.RoleRegion: true, ui.RoleLog: true, ui.RoleTimer: true, ui.RoleAlert: true, ui.RoleArticle: true, ui.RoleNavigation: true, ui.RoleMain: true, ui.RoleSearch: true, ui.RoleHeading: true, ui.RoleColumnHeader: true, ui.RoleRowHeader: true, ui.RoleTabPanel: true, ui.RoleDeletion: true, ui.RoleInsertion: true}
	pressToOpen := map[string]string{"moreMenu": S("header.sidebar"), "findScopeOpen": S("search.scope")}
	scenes := []struct {
		name string
		set  func(*App, *testing.T)
	}{{"chat", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.open(g[0].Rows[0].Session.Key())
			waitLoad(t, a)
		}
	}}, {"list", func(a *App, t *testing.T) {
		a.hasSel.Set(false)
	}}, {"settings", func(a *App, t *testing.T) {
		a.openSettings()
	}}, {"help", func(a *App, t *testing.T) {
		a.screen.Set(ScreenChat)
		a.openShortcutHelp()
	}}, {"requests", func(a *App, t *testing.T) {
		a.screen.Set(ScreenChat)
		a.openRequests()
	}}, {"drafts", func(a *App, t *testing.T) {
		a.screen.Set(ScreenChat)
		a.openDrafts()
	}}, {"queues", func(a *App, t *testing.T) {
		a.screen.Set(ScreenChat)
		a.openQueues()
	}}, {"find", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.open(g[0].Rows[0].Session.Key())
			waitLoad(t, a)
		}
		a.openFind()
	}}, {"localRecovery", func(a *App, t *testing.T) {
		a.screen.Set(ScreenChat)
		a.openLocalRecovery()
	}}, {"terminal", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.open(g[0].Rows[0].Session.Key())
			waitLoad(t, a)
		}
		a.openTerminal()
	}}, {"moreMenu", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.open(g[0].Rows[0].Session.Key())
			waitLoad(t, a)
		}
	}}, {"filterPanel", func(a *App, t *testing.T) {
		a.hasSel.Set(false)
		a.sidebarNav.panel.Set(true)
	}}, {"sourceFilterOpen", func(a *App, t *testing.T) {
		w := fake.New()
		w.SetSource("second")
		a.client.Add(t.Context(), core.Source{ID: "second", Kind: core.KindHermes, Name: "Second"}, func(core.Source) (adapter.Adapter, error) {
			return w, nil
		})
		a.hasSel.Set(false)
		a.sidebarNav.sources.Set([]core.SourceID{"second"})
		a.sidebarNav.panel.Set(true)
	}}, {"findScopeOpen", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.open(g[0].Rows[0].Session.Key())
			waitLoad(t, a)
		}
		a.openFind()
	}}, {"localTitle", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.openLocalTitle(g[0].Rows[0].Session.Key())
		}
	}}, {"sourceSettings", func(a *App, t *testing.T) {
		g := a.groups()
		if len(g) > 0 && len(g[0].Rows) > 0 {
			a.openSourceSettings(g[0].Rows[0].Session.Key().Source)
		}
	}}}
	for _, sc := range scenes {
		a := newTest(t)
		a.platform = "ios"
		waitSessions(t, a)
		sc.set(a, t)
		a.following.Set(false)
		if a.list != nil {
			a.list.ScrollTo(0, s.Start)
		}
		tt := ui.NewTester(a.View, 390, 844)
		tt.Advance(time.Second)
		tt.Frame()
		if trigger, ok := pressToOpen[sc.name]; ok {
			box, found := ui.Rect{}, false
			for _, n := range tt.AccessAll() {
				if n.Name == trigger {
					box, found = n.Bounds, true
				}
			}
			if !found {
				t.Fatalf("%s: no control named %q to open it", sc.name, trigger)
			}
			tt.ClickAt(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2})
			tt.Advance(time.Second)
			tt.Frame()
		}
		seen := map[string]bool{}
		for _, n := range tt.AccessAll() {
			if static[n.Role] || seen[n.Name] {
				continue
			}
			seen[n.Name] = true
			b := n.Bounds
			if b.W <= 0 || b.H <= 0 {
				continue
			}
			if clippedByContainer(b, tt) {
				continue
			}
			if b.W < TouchTarget || b.H < TouchTarget {
				t.Errorf("%s: %q (role %d) is %g×%g, want at least %g×%g", sc.name, n.Name, n.Role, b.W, b.H, TouchTarget, TouchTarget)
			}
		}
		if len(seen) == 0 {
			t.Errorf("%s: no interactive controls found", sc.name)
		}
	}
}

func clippedByContainer(b ui.Rect, tt *ui.Tester) bool {
	for _, n := range tt.AccessAll() {
		if n.Role != ui.RoleScroll && n.Role != ui.RoleList {
			continue
		}
		v := n.Bounds
		if v.W <= 0 || v.H <= 0 {
			continue
		}
		if b.X < v.X-0.5 || b.X+b.W > v.X+v.W+0.5 {
			continue
		}
		if b.Y < v.Y-0.5 || b.Y+b.H >= v.Y+v.H-0.5 {
			return true
		}
	}
	return false
}
