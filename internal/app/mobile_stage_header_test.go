package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

func countText(tt *ui.Tester, want string) int {
	n := 0
	for _, text := range tt.Texts() {
		if strings.TrimSpace(text) == want {
			n++
		}
	}
	return n
}

// cardHeaderRow reports a pane-labelled row inside the deck area that is only
// a title bar's height (the removed card header).
func cardHeaderRow(tt *ui.Tester, label string) (ui.Rect, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name != label || info.Bounds.Y <= ToolbarHeight {
			continue
		}
		if info.Bounds.H <= TouchTarget+1 {
			return info.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// The phone header names the focused pane while a split terminal deck is on
// screen; a single pane or a non-terminal page keeps the session title.
func TestPhoneHeaderFollowsTheDeckPane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	if got := a.phoneHeaderTitle(); got != a.titleForKey(k) {
		t.Fatalf("single pane header title = %q, want the session title %q", got, a.titleForKey(k))
	}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitDown)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	a.refresh()
	tt.Frame()
	tt.Frame()
	if got := a.phoneHeaderTitle(); got != "second shell" {
		t.Fatalf("split header title = %q, want the focused pane title", got)
	}
	if n := countText(tt, "second shell"); n != 2 {
		t.Fatalf("screen names the pane %d times, want 2 (header + card label, no card header): %v", n, tt.Texts())
	}
	if row, ok := cardHeaderRow(tt, "second shell"); ok {
		t.Fatalf("stage card still draws a title header row: %+v", row)
	}
	a.switchMobileTerminalPane(-1)
	a.refresh()
	tt.Frame()
	tt.Frame()
	if got := a.phoneHeaderTitle(); got != "first shell" {
		t.Fatalf("header title after switch = %q, want the first pane title", got)
	}
	if n := countText(tt, "first shell"); n != 2 {
		t.Fatalf("screen names the switched pane %d times, want 2: %v", n, tt.Texts())
	}
	if row, ok := cardHeaderRow(tt, "first shell"); ok {
		t.Fatalf("stage card still draws a title header row: %+v", row)
	}
	// The stage/recents page keeps its own heading row.
	if err := tt.Click(S("terminal.panes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !a.mobileDeckStageOpen() {
		t.Fatal("switcher did not open")
	}
	if !tt.HasText(S("terminal.panes")) {
		t.Errorf("stage page lost its %q heading: %v", S("terminal.panes"), tt.Texts())
	}
}

// A non-terminal phone page keeps the session title in the header.
func TestPhoneHeaderKeepsSessionTitleOffTheTerminal(t *testing.T) {
	a := phoneApp(t, "android")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	want := a.titleForKey(a.selected.Peek())
	if got := a.phoneHeaderTitle(); got != want {
		t.Fatalf("chat header title = %q, want the session title %q", got, want)
	}
	shown := view.HeaderTitle(want, phoneHeaderTitleMax)
	if !tt.HasText(shown) {
		t.Errorf("chat header does not render %q: %v", shown, tt.Texts())
	}
}
