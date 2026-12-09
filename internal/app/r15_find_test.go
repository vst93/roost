package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// R15: Cmd+F does nothing without a session, the search palette says whether a
// query or the data is empty, and neither surface borrows the other's state.

func r15App(t *testing.T) *App {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	return a
}

// G0: with no session chosen, Cmd+F is silently inert.
func TestFindNeedsASession(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.hasSel = false
	a.selected = core.SessionKey{}
	before := a.local.All()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	textsBefore := len(tt.Texts())
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if a.searching {
		t.Error("G0 Cmd+F opened the find bar with no session chosen")
	}
	if _, ok := tt.Find(S("search.label")); ok {
		t.Error("G0 the find field is in the tree with no session chosen")
	}
	if a.selected != (core.SessionKey{}) || a.hasSel {
		t.Errorf("G0 Cmd+F changed the selection to %v hasSel=%t", a.selected, a.hasSel)
	}
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Error("G0 Cmd+F wrote local state")
	}
	// Silence means no notice either: no new words on screen.
	if got := len(tt.Texts()); got != textsBefore {
		t.Errorf("G0 Cmd+F put %d new text nodes on screen: %v", got-textsBefore, tt.Texts())
	}
	// With a session it still opens and takes the focus, as before.
	with := r15App(t)
	wt := ui.NewTester(with.View, 1240, 820)
	wt.Frame()
	wt.Key(ui.Cmd, ui.KeyF)
	wt.Frame()
	if !with.searching || !wt.Focused(S("search.label")) {
		t.Errorf("G0 with a session: searching=%t focused=%t, want both true", with.searching, wt.Focused(S("search.label")))
	}
}

// Find is a fixed-width glass module pinned to the right edge of the chat pane.
// It stays inside the window on narrow layouts and does not reserve transcript space.
func TestFindIsRightAlignedAndFitsNarrowWindows(t *testing.T) {
	a := r15App(t)
	a.client.Close()
	a.drainPending()
	a.transcript = findFixtureEntries()
	a.transcript = append(a.transcript, core.Event{ID: "9", Kind: core.EventMessage, Role: core.RoleUser, Text: "Second question"})
	for _, width := range []int{1240, 900, 640} {
		tt := ui.NewTester(a.View, width, 820)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyF)
		tt.Frame()
		query, hasQuery := tt.AccessByRole(ui.RoleTextField, S("search.label"))
		dismiss, hasDismiss := tt.AccessByRole(ui.RoleButton, S("action.dismiss"))
		if !hasQuery || !hasDismiss {
			t.Fatal("find overlay did not open")
		}
		available := float32(width)
		if width >= narrowWidth {
			available -= a.sidebarWidth
		}
		// The module is right-aligned inside the chat pane, and its query row is
		// inset by the row's own padding. Both are part of the module's box, so
		// the inner controls sit Space8 inside the panel's content edge.
		wantWidth := min(float32(460), available-2*Space16)
		contentRight := float32(width) - Space16 - Space12
		wantRight := contentRight - Space8
		wantLeft := float32(width) - Space16 - wantWidth + Space12 + Space8
		if abs32(query.Bounds.X-wantLeft) > 1 || abs32(dismiss.Bounds.X+dismiss.Bounds.W-wantRight) > 1 {
			t.Fatalf("%d: find bounds %+v..%+v do not fit right-aligned module x=%g..%g", width, query.Bounds, dismiss.Bounds, wantLeft, wantRight)
		}
		a.closeFind()
	}
}

// G1: a query that matched nothing and a library with nothing are different
// states, each with its own way forward.
func TestSearchEmptyStatesAreDistinct(t *testing.T) {
	a := r15App(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Type("zzz-no-such-text-anywhere")
	// Let the local pass finish without waiting on any source.
	a.palette.searching = false
	a.palette.hits = nil
	tt.Frame()
	noMatch := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(noMatch, S("palette.noMatches")) {
		t.Errorf("G1 a query with no hits does not say so: %v", tt.Texts())
	}
	if _, ok := tt.Find(S("palette.clearQuery")); !ok {
		t.Error("G1 a query with no hits offers no way to clear it")
	}
	if strings.Contains(noMatch, S("palette.noSessions")) {
		t.Error("G1 an empty result is described as an empty library")
	}
	if strings.Contains(noMatch, "Loaded") || strings.Contains(noMatch, "已载入") {
		t.Error("G1 the empty result carries a loaded badge")
	}
	// Now a library with nothing in it, same query.
	empty := newTest(t, func(w *fake.World) { w.Clear() })
	deadline := 0
	for len(empty.client.Conns()) == 0 && deadline < 200 {
		ui.NewTester(empty.View, 400, 300).Frame()
		deadline++
	}
	et := ui.NewTester(empty.View, 1240, 820)
	et.Frame()
	et.Key(ui.Cmd, ui.KeyK)
	et.Frame()
	et.Type("anything")
	empty.palette.searching = false
	empty.palette.hits = nil
	et.Frame()
	noSessions := strings.Join(et.Texts(), "\n")
	if !strings.Contains(noSessions, S("palette.noSessions")) {
		t.Errorf("G1 an empty library does not say so: %v", et.Texts())
	}
	if strings.Contains(noSessions, S("palette.noMatches")) {
		t.Error("G1 an empty library reuses the no-hits sentence")
	}
	if _, ok := et.Find(S("palette.addSource")); !ok {
		t.Error("G1 an empty library offers no next step")
	}
	if S("palette.noMatches") == S("palette.noSessions") {
		t.Error("G1 the two sentences are the same string")
	}
}

// G2: the two surfaces keep their own state.
func TestFindAndPaletteDoNotBorrowState(t *testing.T) {
	a := r15App(t)
	a.sidebarNav.query = "SIDEBAR-QUERY"
	a.sidebarNav.filter = statusUnread
	a.sidebarNav.drafts = true
	a.sidebarNav.pinned = true
	a.sidebarNav.source = "demo"
	a.sidebarNav.group = "group-1"
	nav := a.sidebarNav
	opts := a.findOptions
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("a query in the find bar")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !reflect.DeepEqual(nav, a.sidebarNav) {
		t.Errorf("G2 the find bar changed the sidebar filters: before %+v after %+v", nav, a.sidebarNav)
	}
	if !reflect.DeepEqual(opts, a.findOptions) {
		t.Errorf("G2 the palette changed the find options: before %+v after %+v", opts, a.findOptions)
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if a.palette.query != "" {
		t.Errorf("G2 the palette opened with an inherited query %q", a.palette.query)
	}
	tt.Type("another query")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !reflect.DeepEqual(nav, a.sidebarNav) {
		t.Error("G2 using the palette changed the sidebar filters")
	}
	if !reflect.DeepEqual(opts, a.findOptions) {
		t.Error("G2 using the palette changed the find options")
	}
}

// G3: Escape returns the keyboard to where the person came from.
func TestEscapeReturnsTheKeyboard(t *testing.T) {
	a := r15App(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !tt.Focused(S("search.label")) {
		t.Fatal("G3 the find field did not take the focus")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.searching {
		t.Fatal("G3 Escape did not close the find bar")
	}
	if tt.Focused(S("search.label")) {
		t.Error("G3 the focus stayed in the find field after closing")
	}
	if !tt.Focused(S("composer.label")) {
		t.Error("G3 the focus did not come back to the body")
	}
	// The palette gives it back to the button that opened it.
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.palette.open {
		t.Fatal("G3 Escape did not close the palette")
	}
	if !tt.Focused(S("header.search")) {
		t.Error("G3 the focus did not come back to the search button")
	}
	// Neither path leaves the focus in the session list.
	for _, info := range tt.AccessAll() {
		if !info.Focused {
			continue
		}
		if strings.Contains(info.Name, " / ") {
			t.Errorf("G3 the focus landed on a session row: %q", info.Name)
		}
	}
}

// D1: the find bar's "was open" memory belongs to one window. A second App in
// the same process must not inherit it and focus its editor on its first frame.
func TestFindStateDoesNotLeakBetweenApps(t *testing.T) {
	first := r15App(t)
	ft := ui.NewTester(first.View, 1240, 820)
	ft.Frame()
	ft.Key(ui.Cmd, ui.KeyF)
	ft.Frame()
	if !first.searching {
		t.Fatal("D1 the first window's find bar did not open")
	}
	// Close it without drawing another frame: the "was open" flag stays set on
	// this window, which is exactly the state that used to leak.
	first.closeFind()
	if !first.findWasOpen {
		t.Fatal("D1 the first window did not record that its find bar was open")
	}
	second := r15App(t)
	st := ui.NewTester(second.View, 1240, 820)
	st.Frame()
	if st.Focused(S("composer.label")) {
		t.Error("D1 the second window's editor took the focus from the first window's find state")
	}
	if second.findWasOpen {
		t.Error("D1 the second window inherited the find state of the first")
	}
}

// D2: a read-only session has no editor, so closing the find bar must still land
// the focus on a real, focusable node of the body.
func TestFindEscapeFocusesTheBodyWithoutAnEditor(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.Limited = core.CapList | core.CapRead })
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	if a.capsOf(a.selected).Has(core.CapSend) {
		t.Fatal("D2 the fixture is writable; it must be read-only for this case")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !a.searching || !tt.Focused(S("search.label")) {
		t.Fatalf("D2 the find bar did not open in the read-only session: searching=%t", a.searching)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.searching {
		t.Fatal("D2 Escape did not close the find bar")
	}
	if tt.Focused(S("search.label")) {
		t.Error("D2 the focus stayed in the find field")
	}
	// A concrete node, not nothing: the transcript itself takes the keyboard.
	if !tt.Focused(S("transcript.body")) {
		focused := ""
		for _, info := range tt.AccessAll() {
			if info.Focused {
				focused = info.Name
			}
		}
		t.Errorf("D2 the focus did not land on the body; focused node = %q", focused)
	}
}
