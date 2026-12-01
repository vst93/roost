package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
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
