package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// phoneHeaderFixture is a herdr-like runtime that can close a pane, open a
// terminal, and split it: everything the phone header has to fold into its
// overflow menu.
type phoneHeaderFixture struct {
	workspaceFixture
}

func (f phoneHeaderFixture) CloseSession(context.Context, core.Session) error { return nil }
func (f phoneHeaderFixture) CreateTerminal(context.Context, core.Session) (string, error) {
	return "w1:p2", nil
}
func (f phoneHeaderFixture) SplitPane(context.Context, core.Session, adapter.SplitDirection) (string, error) {
	return "w1:p2", nil
}

func attachPhoneHeaderFixture(t *testing.T, a *App) {
	t.Helper()
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return phoneHeaderFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}, nil
	})
	waitSessions(t, a)
}

func namedNodes(tt *ui.Tester, name string) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Name == name && n.Bounds.W > 0 && n.Bounds.H > 0 {
			out = append(out, n)
		}
	}
	return out
}

func TestPhoneSettingsGearLivesInListHeader(t *testing.T) {
	// Phone: Settings is one glass key in the session list header, not a
	// persistent bottom tab and not the desktop's floating bottom-left gear.
	a := phoneApp(t, "ios")
	a.showSessionList()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	settings := namedNodes(tt, S("header.settings"))
	if len(settings) != 1 {
		t.Fatalf("phone has %d controls named Settings, want one in the list header", len(settings))
	}
	if settings[0].Bounds.X < 200 || settings[0].Bounds.Y > 120 {
		t.Errorf("the phone's Settings control is at %+v, want the list header's right side", settings[0].Bounds)
	}
	if err := tt.Click(S("header.settings")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.screen.Peek() != ScreenSettings {
		t.Fatal("the list header's Settings control did not open settings")
	}
	// Desktop narrow window at the same size keeps the floating gear: a narrow
	// desktop is not a phone.
	d := phoneApp(t, "linux")
	d.showSessionList()
	dtt := ui.NewTester(d.View, 390, 844)
	dtt.Frame()
	desk := namedNodes(dtt, S("header.settings"))
	if len(desk) != 1 || desk[0].Bounds.X >= 100 {
		t.Errorf("a narrow desktop lost its sidebar settings gear: %+v", desk)
	}
}

func TestPhoneListToolbarKeepsRoomForSearch(t *testing.T) {
	a := phoneApp(t, "ios")
	a.showSessionList()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("sidebar.recentSearches")); ok {
		t.Error("recent searches is still an inline button inside the phone search field")
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, S("header.search"))
	if !ok {
		t.Fatal("no search field on the phone list")
	}
	if field.Bounds.W < 150 {
		t.Errorf("phone search field is %g wide, want at least 150", field.Bounds.W)
	}
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatal("no overflow button in the phone list toolbar")
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
	if !tt.HasText(S("header.new")) {
		t.Errorf("the phone list overflow menu does not offer a new session: %v", tt.Texts())
	}
	// A narrow desktop window keeps the desktop toolbar: recent searches stays
	// inside the search field instead of moving to an overflow menu.
	d := phoneApp(t, "linux")
	d.showSessionList()
	dtt := ui.NewTester(d.View, 390, 844)
	dtt.Frame()
	if _, ok := dtt.AccessNamed(S("sidebar.recentSearches")); !ok {
		t.Error("a narrow desktop lost its recent searches button")
	}
}

// The phone title row is one bar on the blurred backdrop instead of a tight
// glass pill: the title keeps comfortable air before the switch or the edge.
func TestPhoneHeaderTitleHasAirOnItsRight(t *testing.T) {
	for _, width := range []float32{320, 390} {
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		a.platform = "ios"
		attachPhoneHeaderFixture(t, a)
		k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
		a.open(k)
		waitLoad(t, a)
		tt := ui.NewTester(a.View, width, 844)
		tt.Frame()
		title, ok := tt.AccessNamed("Review the build")
		if !ok {
			t.Fatalf("%g: title missing: %v", width, tt.Texts())
		}
		limit := width - Space12
		if sw, ok := tt.AccessByRole(ui.RoleRadio, S("tab.chat")); ok {
			limit = sw.Bounds.X - Space8
		}
		if title.Bounds.X+title.Bounds.W > limit+0.5 {
			t.Errorf("%g: title %+v runs into the space before the right band at %g", width, title.Bounds, limit)
		}
	}
}

func TestPhoneHeaderFoldsActionsAndFits(t *testing.T) {
	const w, h = 390, 844
	a := newTestNoSource(t)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	for _, width := range []float32{320, 360, w} {
		tt := ui.NewTester(a.View, width, h)
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		// The header's overflow is a liquid-glass key on the window's own
		// header: a phone window's actions live on the window, not inside the
		// session drawer's list menu.
		more, ok := tt.AccessNamed(S("header.more"))
		if !ok || more.Bounds.W < TouchTarget || more.Bounds.H < TouchTarget || more.Bounds.Y > 70 {
			t.Errorf("width %g: phone conversation header overflow is %+v (%v)", width, more.Bounds, ok)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.close")); ok {
			t.Errorf("width %g: close is a visible header button on a phone", width)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, S("header.search")); ok {
			t.Errorf("width %g: search is a visible header button on a phone", width)
		}
		sidebar, ok := tt.AccessNamed(S("header.sidebar"))
		if !ok || sidebar.Bounds.W < TouchTarget || sidebar.Bounds.H < TouchTarget {
			t.Errorf("width %g: sidebar opener is %+v (%v)", width, sidebar.Bounds, ok)
		}
		for _, name := range []string{S("tab.chat"), S("tab.terminal")} {
			n, ok := tt.AccessByRole(ui.RoleRadio, name)
			if !ok || n.Bounds.W < TouchTarget || n.Bounds.H < TouchTarget {
				t.Errorf("width %g: switch %q is %+v (%v)", width, name, n.Bounds, ok)
			}
		}
		for _, n := range tt.AccessAll() {
			b := n.Bounds
			if b.W <= 0 || b.H <= 0 || b.Y+b.H > 70 {
				continue
			}
			if b.X < -0.5 || b.X+b.W > width+0.5 {
				t.Errorf("width %g: header control %q spans x=%g..%g, outside the window", width, n.Name, b.X, b.X+b.W)
			}
		}
		// The window's secondary conversation actions are on the window's own
		// overflow menu.
		tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
		tt.Frame()
		if !tt.HasText(S("header.search")) || !tt.HasText(S("pane.close")) {
			t.Errorf("width %g: window overflow is missing search or close: %v", width, tt.Texts())
		}
		tt.Frame()
		// Escape closes the window menu before the drawer opens.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		// The drawer's own overflow holds list actions only, never the
		// window's actions.
		if err := tt.Click(S("header.sidebar")); err != nil {
			t.Fatal(err)
		}
		tt.Advance(MotionOverlay * 2)
		tt.Frame()
		drawerMore, ok := tt.AccessNamed(S("header.more"))
		if !ok || drawerMore.Bounds.W < TouchTarget || drawerMore.Bounds.H < TouchTarget {
			t.Fatalf("width %g: drawer has no overflow control: %+v (%v)", width, drawerMore.Bounds, ok)
		}
		tt.ClickAt(ui.Point{X: drawerMore.Bounds.X + drawerMore.Bounds.W/2, Y: drawerMore.Bounds.Y + drawerMore.Bounds.H/2})
		tt.Frame()
		if tt.HasText(S("pane.close")) {
			t.Errorf("width %g: the drawer overflow still offers the window action close: %v", width, tt.Texts())
		}
		a.closeMobileDrawer()
		tt.Advance(MotionOverlay * 2)
		tt.Frame()
	}
}

func TestPhoneTerminalHeaderFoldsItsActions(t *testing.T) {
	const w, h = 390, 844
	for _, width := range []float32{320, 390} {
		a := newTestNoSource(t)
		a.platform = "ios"
		attachPhoneHeaderFixture(t, a)
		k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
		a.open(k)
		waitLoad(t, a)
		a.openTerminal()
		waitTerminal(t, a)
		tt := ui.NewTester(a.View, width, h)
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		more, ok := tt.AccessNamed(S("header.more"))
		if !ok || more.Bounds.W < TouchTarget || more.Bounds.H < TouchTarget || more.Bounds.Y > 70 {
			t.Fatalf("width %g: phone terminal header overflow is %+v (%v)", width, more.Bounds, ok)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.splitRight")); ok {
			t.Errorf("width %g: split right is still an inline header button on a phone", width)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, S("terminal.new")); ok {
			t.Errorf("width %g: new terminal is still an inline header button on a phone", width)
		}
		for _, n := range tt.AccessAll() {
			b := n.Bounds
			if b.W <= 0 || b.H <= 0 || b.Y+b.H > 70 {
				continue
			}
			if b.X < -0.5 || b.X+b.W > width+0.5 {
				t.Errorf("width %g: terminal header control %q spans x=%g..%g, outside the window", width, n.Name, b.X, b.X+b.W)
			}
		}
		tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
		tt.Frame()
		for _, want := range []string{S("pane.splitRight"), S("terminal.new"), S("pane.close")} {
			if !tt.HasText(want) {
				t.Errorf("width %g: terminal overflow menu is missing %q: %v", width, want, tt.Texts())
			}
		}
		if tt.HasText(S("pane.splitDown")) {
			t.Errorf("width %g: phone terminal overflow still offers a second split direction: %v", width, tt.Texts())
		}
	}
}

// The desktop header keeps its inline actions: the phone's folding is a phone
// decision, not a window-width one.
func TestDesktopHeaderKeepsInlineActions(t *testing.T) {
	a := newTestNoSource(t)
	a.platform = "linux"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.search")); !ok {
		t.Error("desktop chat header lost its search button")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.close")); !ok {
		t.Error("desktop chat header lost its close button")
	}
	a.openTerminal()
	waitTerminal(t, a)
	tt.Frame()
	for _, want := range []string{S("terminal.new"), S("pane.splitRight"), S("pane.splitDown")} {
		if _, ok := tt.AccessByRole(ui.RoleButton, want); !ok {
			t.Errorf("desktop terminal header lost its inline %q button", want)
		}
	}
}

// The phone header keeps the sidebar key as its own round glass control, and
// groups the pane switch and the overflow into one capsule with the same glass
// material. The switch's selection is a sliding glass lens inside the capsule,
// separated from the overflow key by a very faint divider, not a solid fill.
func TestPhoneHeaderGroupsSwitchAndOverflowIntoOneGlassCapsule(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Advance(MotionDuration * 4)
	tt.Frame()

	sidebar, ok := tt.AccessNamed(S("header.sidebar"))
	if !ok {
		t.Fatal("sidebar key missing")
	}
	more, ok := tt.AccessByRole(ui.RoleButton, S("header.more"))
	if !ok {
		t.Fatal("overflow key missing")
	}
	chat, ok := tt.AccessByRole(ui.RoleRadio, S("tab.chat"))
	if !ok {
		t.Fatal("chat segment missing")
	}
	term, ok := tt.AccessByRole(ui.RoleRadio, S("tab.terminal"))
	if !ok {
		t.Fatal("terminal segment missing")
	}
	// The switch and overflow share one capsule: the overflow sits directly
	// left of the switch with one small gap, not as a separate floating key.
	if gap := chat.Bounds.X - (more.Bounds.X + more.Bounds.W); gap < 0 || gap > Space12 {
		t.Errorf("overflow %+v and switch %+v are not in one capsule (gap %g)", more.Bounds, chat.Bounds, gap)
	}
	// The sidebar key stays separate from the capsule.
	if sidebar.Bounds.X+sidebar.Bounds.W >= more.Bounds.X {
		t.Errorf("sidebar key %+v ran into the right capsule %+v", sidebar.Bounds, more.Bounds)
	}
	// The selected chat segment is not a solid accent block: its middle is
	// glass and its edges are lit, and the lens geometry stays inside the
	// capsule instead of covering both segments.
	box, radius := phoneSwitchLensBox(ui.Rect{X: 0, Y: 0, W: 88, H: 44}, 0, 2, 0)
	if box.X < 0 || box.Y < 0 || box.X+box.W > 88 || box.Y+box.H > 44 {
		t.Errorf("switch lens %+v escapes its track", box)
	}
	if radius <= 0 || box.W >= 44 {
		t.Errorf("switch lens %+v radius %g is not inset inside one segment", box, radius)
	}
	// The lens is the shared Clear-glass material with the header's glass tint.
	lens := a.pal.lensGlass()
	if !lens.refract || !lens.clear || !lens.transparent {
		t.Errorf("switch selection is not a transparent clear-glass lens: %+v", lens)
	}
	if got, want := a.pal.phoneHeaderGlass().tint, a.pal.glassSurface(.58, .51).tint; got != want {
		t.Errorf("phone header glass tint = %v, want %v", got, want)
	}
	// The lens travels with the shared dock spring when the switch changes.
	termCenter := ui.Point{X: term.Bounds.X + term.Bounds.W/2, Y: term.Bounds.Y + term.Bounds.H/2}
	tt.ClickAt(termCenter)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching the phone header pane selector did not animate its lens")
	}
	tt.Advance(MotionOverlay * 4)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the header switch lens never settled")
	}
	// The more menu unfolds from the button's corner as an anchored panel,
	// not as a centered modal card.
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
	if !tt.Animating() {
		t.Logf("texts after more click: %v", tt.Texts())
		t.Fatal("opening the header menu skipped its arrival transition")
	}
	tt.Advance(MotionOverlay * 4)
	tt.Frame()
	menu, ok := tt.AccessByRole(ui.RolePopup, "")
	if !ok {
		// The popup is named by its anchor ("More").
		menu, ok = tt.AccessByRole(ui.RolePopup, S("header.more"))
	}
	if !ok {
		t.Fatalf("header menu did not open as a popup anchored to the more button: %v", tt.Texts())
	}
	if menu.Bounds.Y < more.Bounds.Y+more.Bounds.H-1 {
		t.Errorf("anchored menu %+v did not unfold below the more button %+v", menu.Bounds, more.Bounds)
	}
	if menu.Bounds.Y > 200 {
		t.Errorf("anchored menu %+v fell far below the more button %+v", menu.Bounds, more.Bounds)
	}
}
