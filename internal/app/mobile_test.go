package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// The phone layout's contract, as a test.
//
// A phone differs from a narrow desktop window in ways a screenshot cannot
// show: the tab bar, the thumb-sized controls, and a gesture back to the list.
// `phone()` reads runtime.GOOS, which a test cannot change, so these set
// App.platform — the field that exists for exactly this reason.

// phoneApp is an app on a phone's platform with one session open.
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

// TestPhoneIsTheOnlyLayoutWithATabBar: the tab bar belongs to a phone. A narrow
// desktop window has its own navigation, and a second one at the bottom would
// be two ways to do the same thing.
func TestPhoneIsTheOnlyLayoutWithATabBar(t *testing.T) {
	for _, c := range []struct {
		platform string
		want     bool
	}{
		{"ios", true},
		{"android", true},
		{"linux", false},
		{"windows", false},
		{"darwin", false},
	} {
		a := phoneApp(t, c.platform)
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		_, hasSessions := tt.Access(S("tab.sessions"))
		if hasSessions != c.want {
			t.Errorf("platform %q: tab bar present=%t, want %t", c.platform, hasSessions, c.want)
		}
	}
}

// TestPhoneTabBarIsNamedAndIconLed: every tab is a button with a name a screen
// reader reads, and its label is a word rather than a mark.
func TestPhoneTabBarIsNamedAndIconLed(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()

	for _, want := range []string{S("tab.sessions"), S("tab.chat"), S("tab.settings")} {
		info, ok := tt.AccessByRole(ui.RoleButton, want)
		if !ok {
			t.Errorf("tab %q is not a named button", want)
			continue
		}
		// A thumb-sized tab, not a strip of text.
		if info.Bounds.H < 40 {
			t.Errorf("tab %q is %g tall, want a thumb target", want, info.Bounds.H)
		}
	}
}

// TestPhoneControlsAreThumbSized: on a phone every header action is the 44-point
// touch target. On a desktop the same row is 34, which a mouse hits and a thumb
// does not.
func TestPhoneControlsAreThumbSized(t *testing.T) {
	for _, c := range []struct {
		platform string
		want     float32
	}{
		{"ios", TouchTarget},
		{"android", TouchTarget},
		{"linux", headerActionSize},
	} {
		a := phoneApp(t, c.platform)
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		actions := 0
		for _, want := range []string{S("header.search"), S("header.refresh"), S("header.more")} {
			info, ok := tt.AccessByRole(ui.RoleButton, want)
			if !ok {
				continue
			}
			actions++
			if info.Bounds.H < c.want || info.Bounds.W < c.want {
				t.Errorf("platform %q: %q is %g×%g, want at least %g×%g",
					c.platform, want, info.Bounds.W, info.Bounds.H, c.want, c.want)
			}
		}
		if actions == 0 {
			t.Errorf("platform %q: no header actions found", c.platform)
		}
	}
}

// TestSwipeBackFromTheEdgeReturnsToTheList is the gesture: a rightward drag that
// starts at the left edge goes back, and one that starts in the middle of a
// transcript does not — that would fight the scroller.
func TestSwipeBackFromTheEdgeReturnsToTheList(t *testing.T) {
	drag := func(fromX, toX float32) bool {
		a := phoneApp(t, "ios")
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		if !a.hasSel {
			t.Fatal("no session open to go back from")
		}
		tt.Press(fromX, 400)
		tt.Frame()
		tt.Move((fromX+toX)/2, 402)
		tt.Frame()
		tt.Move(toX, 404)
		tt.Frame()
		tt.Release(toX, 404)
		tt.Frame()
		return !a.hasSel
	}

	if !drag(8, 200) {
		t.Error("a rightward drag from the left edge did not return to the session list")
	}
	if drag(200, 380) {
		t.Error("a drag that began in the middle of the transcript navigated; it belongs to the scroller")
	}
	if drag(8, 40) {
		t.Error("a short nudge from the edge navigated; the threshold is a quarter of the width")
	}
}

// TestSwipeBackIsOffOnADesktop: the same drag on a desktop must not navigate.
// A mouse drag across a transcript is a text selection.
func TestSwipeBackIsOffOnADesktop(t *testing.T) {
	a := phoneApp(t, "linux")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Press(8, 400)
	tt.Frame()
	tt.Move(200, 404)
	tt.Frame()
	tt.Release(200, 404)
	tt.Frame()
	if !a.hasSel {
		t.Error("a mouse drag navigated away on a desktop")
	}
}

// TestPhoneKeepsSafeAreaInsets: the phone's root is laid out inside the system's
// inset, and the tab bar sits above the home indicator rather than under it.
func TestPhoneKeepsSafeAreaInsets(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()

	tab, ok := tt.Access(S("tab.sessions"))
	if !ok {
		t.Fatal("no tab bar with insets applied")
	}
	bottom := tab.Bounds.Y + tab.Bounds.H
	if bottom > 844 {
		t.Errorf("the tab bar ends at y=%g, past the window's %d", bottom, 844)
	}
	// The insets are applied once, by the root: a second application would put
	// the bar well above the bottom edge.
	if bottom < 844-28-ToolbarHeight-4 {
		t.Errorf("the tab bar ends at y=%g, which is above the safe area; the inset was applied twice", bottom)
	}
}

// TestPhoneDialogIsASheet: on a phone a dialog sits on the bottom edge, at the
// window's full width, with only its top corners rounded — the shape of a sheet.
// A desktop keeps the inset dialog, because a dialog there is a thing you look
// at rather than a panel you pull.
func TestPhoneDialogIsASheet(t *testing.T) {
	const w, h = 390, 844
	for _, c := range []struct {
		platform string
		sheet    bool
	}{
		{"ios", true},
		{"android", true},
		{"linux", false},
	} {
		a := newTest(t)
		a.platform = c.platform
		waitSessions(t, a)
		a.openShortcutHelp()

		tt := ui.NewTester(a.View, w, h)
		// The dialog fades in; settle it before measuring.
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		d, ok := tt.Access(S("help.title"))
		if !ok {
			t.Fatalf("platform %q: no dialog found", c.platform)
		}
		b := d.Bounds
		if c.sheet {
			if b.X != 0 || b.W != w {
				t.Errorf("platform %q: sheet is %g wide at x=%g, want the window's %d at 0",
					c.platform, b.W, b.X, w)
			}
			// Its bottom edge is the window's, or as close as the fade allows.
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

// TestPhoneHeaderFitsTheWindow: at a phone's real widths the header must fit.
// The action cluster once ran 39 points past a 390-point window, which sliced
// the fourth button off the frame edge and made the groups and terminal
// unreachable — while every desktop-width gate passed.
func TestPhoneHeaderFitsTheWindow(t *testing.T) {
	for _, w := range []int{430, 390, 360, 320} {
		a := phoneApp(t, "ios")
		tt := ui.NewTester(a.View, w, 844)
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		fw := float32(w)
		header := 0
		for _, n := range tt.AccessAll() {
			b := n.Bounds
			if b.W <= 0 || b.Y+b.H > ToolbarHeight+16 {
				continue // not in the header band
			}
			header++
			if b.X < -0.5 || b.X+b.W > fw+0.5 {
				t.Errorf("%dpt: header control %q spans x=%g..%g, outside the window",
					w, n.Name, b.X, b.X+b.W)
			}
		}
		if header == 0 {
			t.Errorf("%dpt: no header controls found", w)
		}
	}
}

// TestEveryPhoneTargetIsThumbSized: on a phone every control a finger can press
// is at least 44 DIPs on both axes — in every screen, not only the chat.
//
// The first version of this gate opened two scenes and looked only at
// RoleButton, so it passed while menus, segmented controls, switches and every
// dialog's buttons stayed 25–38 points. A gate that names its subjects is a gate
// that misses the ones it did not think of, so this one walks the whole
// accessibility tree and asks whether the role is *interactive*, not whether it
// is one of three names.
func TestEveryPhoneTargetIsThumbSized(t *testing.T) {
	// Every role a thumb can land on, not just the buttons: the roles this
	// map was missing — a drawn menu's rows, a popup button, a text field —
	// were exactly where the sub-44 controls lived, so the gate reported zero
	// failures while a menu of seven 32-point rows shipped. A gate whose role
	// set is a guess measures the guess.
	// A role a thumb can land on, written as the roles it *cannot*: text, a
	// picture, a group holding things, the scroll area itself. Every other
	// role is measured.
	//
	// This direction is the fix for a real failure, twice over. The first
	// version listed the roles the author remembered, which left out a drawn
	// menu's rows; adding them with a text replace silently did nothing,
	// because gofmt had re-aligned the map first and the pattern no longer
	// matched — so the gate kept passing while claiming to cover more. A rule
	// with a growing list of exceptions is a rule that will be wrong again;
	// an exclusion list is short, stable, and a new interactive role is
	// covered the day it is added.
	static := map[ui.Role]bool{
		ui.RoleAuto:         true,
		ui.RoleNone:         true,
		ui.RoleGroup:        true,
		ui.RoleText:         true,
		ui.RoleImage:        true,
		ui.RoleList:         true,
		ui.RoleListItem:     true,
		ui.RoleScroll:       true,
		ui.RoleListBox:      true,
		ui.RoleDialog:       true,
		ui.RolePopup:        true,
		ui.RoleTooltip:      true,
		ui.RoleToolbar:      true,
		ui.RoleTabList:      true,
		ui.RoleMenu:         true,
		ui.RoleMenuBar:      true,
		ui.RoleSeparator:    true,
		ui.RoleStatus:       true,
		ui.RoleProgress:     true,
		ui.RoleTable:        true,
		ui.RoleRow:          true,
		ui.RoleCell:         true,
		ui.RoleRegion:       true,
		ui.RoleLog:          true,
		ui.RoleTimer:        true,
		ui.RoleAlert:        true,
		ui.RoleArticle:      true,
		ui.RoleNavigation:   true,
		ui.RoleMain:         true,
		ui.RoleSearch:       true,
		ui.RoleHeading:      true,
		ui.RoleColumnHeader: true,
		ui.RoleRowHeader:    true,
		ui.RoleTabPanel:     true,
		ui.RoleDeletion:     true,
		ui.RoleInsertion:    true,
	}
	// pressToOpen names the control a scene has to press before its surface
	// exists: a drawn menu, a dropdown's popup panel.
	pressToOpen := map[string]string{
		"moreMenu":          S("header.more"),
		"sourceFilterOpen":  S("sidebar.sourceFilter"),
		"paletteSourceOpen": S("palette.sourceScope"),
		"findScopeOpen":     S("search.scope"),
	}
	scenes := []struct {
		name string
		set  func(*App, *testing.T)
	}{
		{"chat", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.open(g[0].Rows[0].Session.Key())
				waitLoad(t, a)
			}
		}},
		{"list", func(a *App, t *testing.T) { a.hasSel = false }},
		{"settings", func(a *App, t *testing.T) { a.openSettings() }},
		{"help", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openShortcutHelp() }},
		{"requests", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openRequests() }},
		{"drafts", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openDrafts() }},
		{"queues", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openQueues() }},
		{"palette", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openPalette() }},
		{"newchat", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openNewChat() }},
		{"find", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.open(g[0].Rows[0].Session.Key())
				waitLoad(t, a)
			}
			a.openFind()
		}},
		// Every remaining overlay is a scene too. The first version of this
		// gate opened two states and reported zero failures; the dialogs it
		// never opened were the ones with 28-point closes and 31-point
		// actions, so "no phone target is under 44" was true of the gate and
		// false of the app.
		{"localRecovery", func(a *App, t *testing.T) { a.screen = ScreenChat; a.openLocalRecovery() }},
		{"groups", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.openGroupManager(g[0].Rows[0].Session.Key())
			}
		}},
		{"terminal", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.open(g[0].Rows[0].Session.Key())
				waitLoad(t, a)
			}
			a.openTerminal()
		}},
		// The header's overflow menu: on a phone it carries the actions that
		// did not fit, so its rows are the header.
		{"moreMenu", func(a *App, t *testing.T) {
			// The header, and with it the overflow menu, exists only beside a
			// conversation: a phone's session list has no toolbar of its own.
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.open(g[0].Rows[0].Session.Key())
				waitLoad(t, a)
			}
		}},
		// The sidebar's filter panel: a field, four segments and two
		// checkboxes, all of which were under 44 until this scene existed.
		{"filterPanel", func(a *App, t *testing.T) {
			a.hasSel = false
			a.sidebarNav.panel = true
		}},
		// The dropdowns. Their rows are built by `sel.Item` inside a popup
		// panel that only exists once the trigger is pressed, so no scene that
		// merely set state had ever measured one.
		{"sourceFilterOpen", func(a *App, t *testing.T) {
			// The sidebar's source filter only exists with more than one
			// source, so this scene connects a second one rather than
			// photographing a screen where the trigger is absent.
			w := fake.New()
			w.SetSource("second")
			a.client.Add(t.Context(), core.Source{ID: "second", Kind: core.KindHermes, Name: "Second"},
				func(core.Source) (adapter.Adapter, error) { return w, nil })
			a.hasSel = false
		}},
		{"paletteSourceOpen", func(a *App, t *testing.T) {
			a.screen = ScreenChat
			a.openPalette()
		}},
		{"findScopeOpen", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.open(g[0].Rows[0].Session.Key())
				waitLoad(t, a)
			}
			a.openFind()
		}},
		{"localTitle", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.openLocalTitle(g[0].Rows[0].Session.Key())
			}
		}},
		{"sourceSettings", func(a *App, t *testing.T) {
			g := a.groups()
			if len(g) > 0 && len(g[0].Rows) > 0 {
				a.openSourceSettings(g[0].Rows[0].Session.Key().Source)
			}
		}},
	}
	for _, sc := range scenes {
		a := newTest(t)
		a.platform = "ios"
		waitSessions(t, a)
		sc.set(a, t)

		// Scroll the transcript to its top so no row is measured through a clip
		// that belongs to the scroll position rather than to the row.
		a.following, a.list.FollowEnd = false, false
		a.list.ScrollTo(0, ui.Start)
		tt := ui.NewTester(a.View, 390, 844)
		tt.Advance(time.Second)
		tt.Frame()
		if trigger, ok := pressToOpen[sc.name]; ok {
			// These surfaces are drawn as their trigger is pressed, so the
			// scene presses it: a scene that only set state would photograph
			// the screen behind them and measure nothing.
			box, found := ui.Rect{}, false
			for _, n := range tt.AccessAll() {
				if n.Name == trigger {
					box, found = n.Bounds, true
				}
			}
			if !found {
				t.Fatalf("%s: no control named %q to open it", sc.name, trigger)
			}
			tt.ClickAt(box.X+box.W/2, box.Y+box.H/2)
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
			// Bounds is the *visible* box: a row scrolled partway out of its
			// container reports only the sliver that shows, and a sliver says
			// nothing about the size the row was given. The two containers that
			// scroll on a phone are the transcript and the sidebar list; a
			// control cut off by either is measured where it is whole.
			if clippedByContainer(b, tt) {
				continue
			}
			if b.W < TouchTarget || b.H < TouchTarget {
				t.Errorf("%s: %q (role %d) is %g×%g, want at least %g×%g",
					sc.name, n.Name, n.Role, b.W, b.H, TouchTarget, TouchTarget)
			}
		}
		if len(seen) == 0 {
			t.Errorf("%s: no interactive controls found", sc.name)
		}
	}
}

// clippedByContainer reports whether a visible box was cut down by a scroll
// viewport above it. Bounds is the *visible* box, so a control scrolled partway
// out of its container reports only the sliver that shows — and a sliver says
// nothing about the size the control was given. Every scroll area is found by
// its role rather than by name, so a viewport added later is covered without
// this gate having to learn about it.
func clippedByContainer(b ui.Rect, tt *ui.Tester) bool {
	for _, n := range tt.AccessAll() {
		// A list scrolls its rows the same way a scroll area scrolls content,
		// and either can cut a control at its edge.
		if n.Role != ui.RoleScroll && n.Role != ui.RoleList {
			continue
		}
		v := n.Bounds
		if v.W <= 0 || v.H <= 0 {
			continue
		}
		// Only a viewport the control is actually inside can have clipped it.
		if b.X < v.X-0.5 || b.X+b.W > v.X+v.W+0.5 {
			continue
		}
		// Flush with the viewport's own edge counts as cut: a row whose bottom
		// lands exactly on the viewport's bottom is showing a partial height,
		// which is how a 52-point row reports 38.
		if b.Y < v.Y-0.5 || b.Y+b.H >= v.Y+v.H-0.5 {
			return true
		}
	}
	return false
}
