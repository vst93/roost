package app

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type snapshotScreenFixture struct {
	workspaceFixture
	reads atomic.Int32
	block chan struct{}
}

func (f *snapshotScreenFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	if f.reads.Add(1) > 1 && f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return adapter.Screen{}, ctx.Err()
		}
	}
	return f.workspaceFixture.ReadScreen(ctx, pane)
}

// After a terminal's live pane is gone, revisiting it paints the last screen
// immediately while the fresh snapshot and control stream arrive. The cached
// text is marked as cached and is not treated as ready for input until the live
// read lands.
func TestColdTerminalRevisitShowsItsCachedScreenFirst(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &snapshotScreenFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(p1)
	waitTerminal(t, a)
	// Drop every warm live pane so the next visit has to read the screen again.
	a.closeTerminal()
	f.block = make(chan struct{})
	a.open(p1)
	waitForApp(t, a, func() bool { return a.term != nil && a.term.loading })
	if a.term.screen.Text != rawShellPrompt || !a.term.snapshotCached {
		t.Fatalf("cold revisit did not show its cached screen first: %+v", a.term)
	}
	if !a.term.readAt.IsZero() {
		t.Fatal("a cached pre-detach screen was marked as a fresh read")
	}
	close(f.block)
	f.block = nil
	waitTerminal(t, a)
	if a.term.snapshotCached || a.term.screen.Text != rawShellPrompt || f.reads.Load() < 2 {
		t.Fatalf("fresh snapshot did not replace the cached screen: reads=%d pane=%+v", f.reads.Load(), a.term)
	}
}

// The terminal view's snapshot polling asks the adapter for a fresh read even
// when its brief switch cache is still warm, so typed input is not hidden by
// the revisit cache.
func TestTerminalSnapshotReadIsFreshWithinTheSwitchCache(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &snapshotScreenFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	if _, err := a.client.ReadScreen(context.Background(), p1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.ReadScreen(context.Background(), p1); err != nil {
		t.Fatal(err)
	}
	if got := f.reads.Load(); got != 2 {
		t.Fatalf("screen reads = %d, want 2: a fresh screen read was served from the switch cache", got)
	}
}
