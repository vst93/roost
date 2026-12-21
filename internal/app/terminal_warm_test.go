package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type warmScreenFixture struct {
	workspaceFixture
	reads atomic.Int32
}

func (f *warmScreenFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	f.reads.Add(1)
	return f.workspaceFixture.ReadScreen(ctx, pane)
}

// Switching from a terminal to another session and straight back reuses the
// warm terminal pane: the same emulator and control stream stay mounted, and
// the screen is not fetched again inside the brief revisit window.
func TestTerminalPaneStaysWarmAcrossASwitch(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &warmScreenFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	p2 := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(p1)
	waitTerminal(t, a)
	first := a.term
	if first == nil || first.native == nil {
		t.Fatal("first terminal did not mount a native screen")
	}
	reads := f.reads.Load()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	a.open(p2)
	waitLoad(t, a)
	if a.term != nil || a.termOpen.Get() {
		t.Fatal("switching to the chat left the terminal open")
	}
	if len(a.warmTerms) != 1 {
		t.Fatalf("warm terminals = %d after a switch, want 1", len(a.warmTerms))
	}

	a.open(p1)
	waitTerminal(t, a)
	if a.term != first || a.term.native != first.native {
		t.Fatal("returning to the terminal rebuilt its native pane instead of reusing the warm one")
	}
	if got := f.reads.Load(); got != reads {
		t.Fatalf("screen reads = %d across a rapid revisit, want %d: the warm screen was fetched again", got, reads)
	}

	// Once the cached screen is old enough, revisiting refreshes it without
	// rebuilding the emulator.
	first.readAt = first.readAt.Add(-2 * time.Second)
	a.open(p2)
	waitLoad(t, a)
	a.open(p1)
	waitTerminal(t, a)
	if a.term != first || a.term.native != first.native {
		t.Fatal("refresh after the warm window rebuilt the native pane")
	}
	if got := f.reads.Load(); got <= reads {
		t.Fatalf("stale warm screen was not refreshed: reads=%d", got)
	}

	// An explicit close releases the warm cache too.
	a.open(p2)
	waitLoad(t, a)
	a.closeTerminal()
	if len(a.warmTerms) != 0 {
		t.Fatalf("explicit close kept %d warm terminal(s)", len(a.warmTerms))
	}
}

// A split screen also comes back warm: both panes keep their native screens
// and the layout is restored without building either terminal again.
func TestSplitScreenReturnsWarm(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	p2 := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(p1)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(p1)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	for _, k := range []core.SessionKey{p1, p2} {
		waitForApp(t, a, func() bool {
			t := a.terms[k]
			return t != nil && !t.readAt.IsZero() && t.native != nil
		})
	}
	first1, first2 := a.terms[p1], a.terms[p2]
	n1, n2 := first1.native, first2.native
	a.stashTerminal()
	if len(a.warmTerms) != 2 || a.term != nil || a.termOpen.Get() {
		t.Fatalf("stash left term=%v open=%v warm=%d", a.term != nil, a.termOpen.Get(), len(a.warmTerms))
	}
	a.open(p1)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	if a.terms[p1] != first1 || a.terms[p2] != first2 || a.terms[p1].native != n1 || a.terms[p2].native != n2 {
		t.Fatal("split restore rebuilt a warm pane")
	}
	if a.term == nil || a.term.key != p1 {
		t.Fatalf("restored focus = %+v, want p1", a.term)
	}
	_ = f
}
