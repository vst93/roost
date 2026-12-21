package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// Closing the open tab jumps to the next tab in the list, as a browser closes
// one tab onto its neighbour; closing the last tab goes to the one before it.
func TestClosingTheOpenPaneJumpsToNextTab(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	closed := make(chan core.Session, 2)
	attachClosableFixture(t, a, closed)
	a.setSettings(func(st *store.Settings) { st.ConfirmClose = false })
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		return a.hasSel.Get() && a.selected.Peek().ID == "w1:p2"
	})
	waitLoad(t, a)
	select {
	case s := <-closed:
		if s.ID != "w1:p1" {
			t.Fatalf("closed %s, want w1:p1", s.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("pane did not close")
	}
	if !a.hasSel.Get() || a.selected.Peek().ID != "w1:p2" {
		t.Fatalf("after closing w1:p1 the window is on %+v, want w1:p2", a.selected.Peek())
	}
	// Closing the last tab lands on the previous one rather than an empty page.
	tt.Frame()
	if err := tt.Click(S("pane.close")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		return a.hasSel.Get() && a.selected.Peek().ID == "w1:p1"
	})
	if a.termOpen.Get() && a.term == nil {
		t.Fatal("the terminal stayed open on a closed pane")
	}
}

// Closing one pane of a split screen keeps the screen open on the next pane in
// its own order instead of dropping the window to the list.
func TestClosingASplitPaneFocusesItsNeighbour(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	for _, tc := range []struct {
		name   string
		closed string
		want   string
	}{
		{"right pane goes to left", "w1:p2", "w1:p1"},
		{"left pane goes to right", "w1:p1", "w1:p2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestNoSource(t)
			t.Cleanup(a.client.Close)
			t.Cleanup(a.closeTerminal)
			f := attachSplitRightFixture(t, a)
			a.setInventory(inventoryHerdr)
			k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
			a.open(k)
			waitLoad(t, a)
			a.openTerminal()
			waitTerminal(t, a)
			s, _ := a.client.Session(k)
			a.splitPane(s, adapter.SplitRight)
			waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
			for _, id := range []string{"w1:p1", "w1:p2"} {
				key := core.SessionKey{Source: "herdr", ID: id}
				waitForApp(t, a, func() bool {
					p := a.terms[key]
					return p != nil && !p.readAt.IsZero() && p.native != nil
				})
			}
			if tc.closed == "w1:p1" {
				a.focusTermPane(a.terms[core.SessionKey{Source: "herdr", ID: "w1:p1"}])
				a.drainPending()
			}
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			closed := a.terms[core.SessionKey{Source: "herdr", ID: tc.closed}]
			if closed == nil {
				t.Fatalf("no pane %s on the screen", tc.closed)
			}
			wantPane := a.terms[core.SessionKey{Source: "herdr", ID: tc.want}]
			gridBefore := wantPane.native.grid.ID()
			a.closeSession(closed.pane)
			waitForApp(t, a, func() bool {
				return f.closed == tc.closed &&
					a.hasSel.Get() && a.selected.Peek().ID == tc.want &&
					a.term != nil && a.term.key.ID == tc.want &&
					len(a.terms) == 1 && !a.deckActive()
			})
			a.drainPending()
			tt.Frame()
			tt.Frame()
			if !a.termOpen.Get() || !a.originalTerminalVisible() {
				t.Fatalf("closing %s closed the terminal instead of showing %s", tc.closed, tc.want)
			}
			p := a.terms[core.SessionKey{Source: "herdr", ID: tc.want}]
			if p == nil || p.native == nil || !strings.Contains(p.native.view.Text(), "prompt "+tc.want) {
				t.Fatalf("remaining pane %s is not shown", tc.want)
			}
			if !p.nativeFocused {
				t.Fatalf("remaining pane %s did not take the keyboard (focusGrid=%v gridID=%d before=%d focused=%v)", tc.want, p.focusGrid, p.native.grid.ID(), gridBefore, p.native.grid.Focused())
			}
			rows := sidebarSessionRows(a.sidebarFeed.Get())
			for _, row := range rows {
				if row.Session.ID == tc.closed {
					t.Fatalf("closed pane %s is still listed", tc.closed)
				}
			}
		})
	}
}
