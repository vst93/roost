package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// splitFixture records the cuts a person asked for.
type splitFixture struct {
	workspaceFixture
	mu         sync.Mutex
	directions []adapter.SplitDirection
}

func (f *splitFixture) SplitPane(_ context.Context, s core.Session, dir adapter.SplitDirection) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.directions = append(f.directions, dir)
	return "w1:p9", nil
}

func (f *splitFixture) cuts() []adapter.SplitDirection {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]adapter.SplitDirection(nil), f.directions...)
}

// The two cuts go to the runtime as the runtime's own two directions: a split is always
// from the pane you are in, so there is no left and no up.
func TestSplittingAsksTheRuntimeForTheRightCut(t *testing.T) {
	f := &splitFixture{}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitSessions(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	// The fixture returns the same pane id, so the second cut is asked of the same
	// pane; what matters is that each call carries the direction it was given.
	for i, dir := range []adapter.SplitDirection{adapter.SplitRight, adapter.SplitDown} {
		s, ok := a.client.Session(k)
		if !ok {
			t.Fatal("no session")
		}
		want := i + 1
		a.splitPane(s, dir)
		// The request goes out on its own goroutine, and this window has no event loop
		// in a test: wait for the fixture to be asked rather than draining the queue,
		// which would also run the callback that opens the new pane.
		deadline := time.Now().Add(5 * time.Second)
		for len(f.cuts()) < want && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		if len(f.cuts()) < want {
			t.Fatalf("cut %d never reached the runtime", want)
		}
		// The callback that clears the in-flight mark is queued behind the request:
		// drain it, or the second cut is refused as a double press.
		waitForApp(t, a, func() bool { return !a.splittingPane })
	}
	got := f.cuts()
	if got[0] != adapter.SplitRight || got[1] != adapter.SplitDown {
		t.Errorf("the cuts were %v, want right then down", got)
	}
}

// The buttons are on the terminal's header, one per cut, each named by what it does.
func TestTheSplitButtonsAreOnTheTerminalHeader(t *testing.T) {
	f := &splitFixture{}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	for _, label := range []string{S("pane.splitRight"), S("pane.splitDown")} {
		if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
			t.Errorf("the terminal header has no %q control: %v", label, tt.Texts())
		}
	}
}

// A runtime that cannot split offers no buttons at all, rather than buttons that fail.
func TestNoSplitterMeansNoButtons(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return workspaceFixture{}, nil })
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.splitRight")); ok {
		t.Error("a runtime that cannot split offered a split button")
	}
}

// Clicking a split button asks for that cut, once.
func TestASplitButtonAsksForItsCut(t *testing.T) {
	f := &splitFixture{}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	down, ok := tt.AccessByRole(ui.RoleButton, S("pane.splitDown"))
	if !ok {
		t.Fatalf("no split-down control: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: down.Bounds.X + down.Bounds.W/2, Y: down.Bounds.Y + down.Bounds.H/2})
	waitForApp(t, a, func() bool { return len(f.cuts()) > 0 })
	if got := f.cuts(); len(got) != 1 || got[0] != adapter.SplitDown {
		t.Errorf("the cut was %v, want one down", got)
	}
}
