package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// Clicking a conversation in the list hands the keyboard to the composer on the
// right instead of leaving focus on the row, so typing goes straight into the
// reply.
func TestClickingAConversationRowFocusesTheComposer(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var target sidebarItem
	for _, it := range a.sidebarItems() {
		if it.row.Session.ID != "" {
			target = it
			break
		}
	}
	if target.row.Session.ID == "" {
		t.Fatal("the list has no session to click")
	}
	label := sidebarRowLabel(target.row, a.sourceName(target.row.Session.Source))
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	waitLoad(t, a)
	tt.Frame()
	if !a.hasSel.Get() || a.selected.Get() != target.row.Session.Key() {
		t.Fatalf("clicking the row did not select it: selected=%v hasSel=%v", a.selected.Get(), a.hasSel.Get())
	}
	if !tt.Focused(S("composer.label")) {
		t.Fatal("clicking a conversation row left the keyboard outside the composer")
	}
}

// A read-only conversation has no composer: the keyboard belongs on the
// transcript body instead of the row that was clicked.
func TestClickingAReadOnlyConversationRowFocusesTheBody(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.Limited = core.CapList | core.CapRead
	})
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var target sidebarItem
	for _, it := range a.sidebarItems() {
		if it.row.Session.ID != "" {
			target = it
			break
		}
	}
	if target.row.Session.ID == "" {
		t.Fatal("the list has no session to click")
	}
	label := sidebarRowLabel(target.row, a.sourceName(target.row.Session.Source))
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	waitLoad(t, a)
	tt.Frame()
	if !tt.Focused(S("transcript.body")) {
		t.Fatal("clicking a read-only row left the keyboard outside the transcript")
	}
}

// In the herdr list, an agent pane opens the conversation and a shell pane
// opens the terminal: either click puts the keyboard on the right input, and a
// second click on the already selected row restores it too.
func TestClickingAHerdrRowFocusesItsRightPane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) {
			return workspaceFixture{sent: make(chan string, 4)}, nil
		})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	rowLabel := func(id string) string {
		for _, it := range a.sidebarItems() {
			if it.row.Session.ID == id {
				return sidebarRowLabel(it.row, a.sourceName(it.row.Session.Source))
			}
		}
		t.Fatalf("no herdr row %q", id)
		return ""
	}
	// The agent pane opens as a conversation with a composer.
	if err := tt.Click(rowLabel("w1:p2")); err != nil {
		t.Fatalf("click agent row: %v", err)
	}
	waitLoad(t, a)
	tt.Frame()
	if !tt.Focused(S("composer.label")) {
		t.Fatal("clicking an agent pane row left the keyboard outside the composer")
	}
	// Clicking the same row again after focus wandered elsewhere brings the
	// keyboard back to the composer.
	tt.Click(S("header.search"))
	tt.Frame()
	if tt.Focused(S("composer.label")) {
		t.Fatal("precondition: the composer should not have focus after clicking the search field")
	}
	if err := tt.Click(rowLabel("w1:p2")); err != nil {
		t.Fatalf("click agent row again: %v", err)
	}
	tt.Frame()
	if !tt.Focused(S("composer.label")) {
		t.Fatal("clicking the selected agent row did not restore composer focus")
	}

	// The shell pane opens as a terminal; its grid gets the keyboard request.
	if err := tt.Click(rowLabel("w1:p1")); err != nil {
		t.Fatalf("click shell row: %v", err)
	}
	waitTerminal(t, a)
	if !a.originalTerminalVisible() || a.term == nil {
		t.Fatalf("clicking a shell pane row did not open its terminal: visible=%v term=%+v",
			a.originalTerminalVisible(), a.term)
	}
	focused := a.term.focusGrid || a.term.nativeFocused || (a.term.native != nil && a.term.native.grid.Focused())
	if !focused {
		t.Fatalf("clicking a shell pane row did not focus its terminal grid: focusGrid=%v nativeFocused=%v",
			a.term.focusGrid, a.term.nativeFocused)
	}
}
