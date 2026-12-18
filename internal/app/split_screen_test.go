package app

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// splitScreenFixture is a herdr runtime whose pane split really happens: the
// listing adds the second pane to the same tab, and pane.layout reports the two
// rectangles the screen has after the split.
type splitScreenFixture struct {
	workspaceFixture
	mu    sync.Mutex
	split bool
}

func (f *splitScreenFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	split := f.split
	f.mu.Unlock()
	out := []core.Session{{
		ID: "w1:p1", Title: "first shell", Status: core.StatusIdle, Runtime: "tui",
		Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
		Tab: "w1:t1", TabLabel: "Screen", TabOrder: 1, TerminalID: "term1", TerminalOnly: true,
	}}
	if split {
		out = append(out, core.Session{
			ID: "w1:p2", Title: "second shell", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
			Tab: "w1:t1", TabLabel: "Screen", TabOrder: 1, TerminalID: "term2", TerminalOnly: true,
		})
	}
	return out, nil
}

func (f *splitScreenFixture) ReadScreen(_ context.Context, pane string) (adapter.Screen, error) {
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: "prompt " + pane}, nil
}

func (f *splitScreenFixture) SplitPane(_ context.Context, s core.Session, dir adapter.SplitDirection) (string, error) {
	f.mu.Lock()
	f.split = true
	f.mu.Unlock()
	return "w1:p2", nil
}

func (f *splitScreenFixture) Layout(_ context.Context, s core.Session) (adapter.Layout, error) {
	f.mu.Lock()
	split := f.split
	f.mu.Unlock()
	layout := adapter.Layout{
		Workspace: "w1", Tab: "w1:t1", Area: adapter.LayoutRect{X: 0, Y: 0, W: 100, H: 40},
		FocusedPaneID: s.ID,
	}
	if !split {
		layout.Panes = []adapter.LayoutPane{{ID: "w1:p1", Rect: adapter.LayoutRect{W: 100, H: 40}, Focused: true}}
		return layout, nil
	}
	layout.Panes = []adapter.LayoutPane{
		{ID: "w1:p1", Rect: adapter.LayoutRect{X: 0, Y: 0, W: 100, H: 20}},
		{ID: "w1:p2", Rect: adapter.LayoutRect{X: 0, Y: 20, W: 100, H: 20}, Focused: true},
	}
	layout.Splits = []adapter.LayoutSplit{{ID: "s1", Direction: "down", Ratio: 0.5, Rect: adapter.LayoutRect{W: 100, H: 40}}}
	return layout, nil
}

func attachSplitScreenFixture(t *testing.T, a *App) *splitScreenFixture {
	t.Helper()
	f := &splitScreenFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	return f
}

// Splitting a pane shows both halves of the tab on one screen, with the new
// pane focused.
func TestSplitShowsBothPanesInOneScreen(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, ok := a.client.Session(k)
	if !ok {
		t.Fatal("no session")
	}
	a.splitPane(s, adapter.SplitDown)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	if a.term == nil || a.term.key.ID != "w1:p2" {
		t.Fatalf("focused pane = %+v, want the new pane w1:p2", a.term)
	}
	if sig := termDeckSignature(a.screenTree()); sig != "down(w1:p1,w1:p2)" {
		t.Errorf("screen layout = %q, want down(w1:p1,w1:p2)", sig)
	}
	for _, id := range []string{"w1:p1", "w1:p2"} {
		key := core.SessionKey{Source: "herdr", ID: id}
		if a.terms[key] == nil {
			t.Fatalf("screen is missing pane %s", id)
		}
	}
	waitForApp(t, a, func() bool {
		if a.terms[core.SessionKey{Source: "herdr", ID: "w1:p1"}] == nil {
			return false
		}
		return !a.terms[core.SessionKey{Source: "herdr", ID: "w1:p1"}].readAt.IsZero()
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	texts := fmt.Sprint(tt.Texts())
	if !containsText(tt.Texts(), "first shell") || !containsText(tt.Texts(), "second shell") {
		t.Errorf("the split screen shows %s, want both pane titles", texts)
	}
	_ = f
}

// Clicking another pane of the screen focuses it without closing the screen.
func TestFocusingAnotherTileKeepsTheScreen(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	if a.term.key.ID != "w1:p2" {
		t.Fatalf("focused pane after split = %s", a.term.key.ID)
	}
	// The old pane is selected through the list, not through opening a new page.
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	if a.term == nil || a.term.key.ID != "w1:p1" {
		t.Fatalf("focused pane after selecting the sibling = %+v", a.term)
	}
	if !a.originalTerminalVisible() || !a.deckActive() || len(a.terms) != 2 {
		t.Fatalf("selecting a sibling closed the screen: open=%v deck=%v panes=%d", a.originalTerminalVisible(), a.deckActive(), len(a.terms))
	}
}

// A split that the runtime answers, but whose layout cannot be read, falls back
// to the single focused pane rather than guessing a grid.
func TestSplitWithoutLayoutFallsBackToSinglePane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	f.mu.Lock()
	f.split = true
	f.mu.Unlock()
	a.rev.Set(a.rev.Peek() + 1)
	a.refresh()
	time.Sleep(10 * time.Millisecond)
	if a.deckActive() {
		t.Fatal("a deck appeared without a layout")
	}
}

func containsText(texts []string, want string) bool {
	for _, text := range texts {
		if text == want {
			return true
		}
	}
	return false
}
