//go:build !android && !ios && !js

package app

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// reconnectTerminalFixture has a live terminal control stream whose close and
// resize calls the test can observe and trigger.
type reconnectTerminalFixture struct {
	workspaceFixture
	mu          sync.Mutex
	closed      func(error)
	gate        chan struct{}
	text        atomic.Value
	reads       atomic.Int32
	resizeCalls atomic.Int32
}

func (f *reconnectTerminalFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *reconnectTerminalFixture) SetTerminalOutput(_ core.Session, _ func([]byte), onClose func(error)) {
	f.mu.Lock()
	f.closed = onClose
	f.mu.Unlock()
}
func (f *reconnectTerminalFixture) ResizeTerminal(context.Context, core.Session, int, int, int, int) error {
	f.resizeCalls.Add(1)
	return nil
}
func (f *reconnectTerminalFixture) ReleaseTerminal(core.Session) {}
func (f *reconnectTerminalFixture) SendTerminalBytes(context.Context, core.Session, []byte) error {
	return nil
}
func (f *reconnectTerminalFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	f.reads.Add(1)
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return adapter.Screen{}, ctx.Err()
		}
	}
	text, _ := f.text.Load().(string)
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: text}, nil
}
func (f *reconnectTerminalFixture) closeControl(err error) {
	f.mu.Lock()
	fn := f.closed
	f.mu.Unlock()
	if fn != nil {
		fn(err)
	}
}
func (f *reconnectTerminalFixture) hasControl() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed != nil
}

// A terminal pane whose control stream drops immediately reattaches and pulls
// a fresh snapshot; the old screen stays marked cached until the new snapshot
// replaces it.
func TestTerminalControlStreamDropReattachesAndReplacesSnapshot(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &reconnectTerminalFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	f.text.Store("initial screen")
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitTerminal(t, a)
	waitForApp(t, a, f.hasControl)
	if a.term.screen.Text != "initial screen" || a.term.native == nil {
		t.Fatalf("initial terminal = %+v", a.term)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	resizesBefore, readsBefore := f.resizeCalls.Load(), f.reads.Load()

	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	f.text.Store("fresh after reconnect")
	f.closeControl(nil)
	waitForApp(t, a, func() bool {
		return a.term.snapshotCached && f.resizeCalls.Load() > resizesBefore && f.reads.Load() > readsBefore
	})
	if a.term.screen.Text != "initial screen" {
		t.Fatalf("old screen was replaced before the fresh snapshot landed: %q", a.term.screen.Text)
	}
	f.mu.Lock()
	gate = f.gate
	f.mu.Unlock()
	close(gate)
	waitForApp(t, a, func() bool {
		return a.term.screen.Text == "fresh after reconnect" && !a.term.snapshotCached && !a.term.controlLost
	})
	if f.resizeCalls.Load() < resizesBefore+1 {
		t.Fatalf("control stream was not reattached: resizes=%d", f.resizeCalls.Load())
	}
	if f.reads.Load() < readsBefore+1 {
		t.Fatalf("fresh snapshot was not fetched: reads=%d", f.reads.Load())
	}
}

// mobileReconnectFixture is the phone terminal's control sink, with a
// scripted close and blocked snapshot read.
type mobileReconnectFixture struct {
	workspaceFixture
	mu          sync.Mutex
	onFrame     func([]byte)
	onClose     func(error)
	gate        chan struct{}
	text        atomic.Value
	reads       atomic.Int32
	resizeCalls atomic.Int32
}

func (f *mobileReconnectFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *mobileReconnectFixture) SetTerminalOutput(_ core.Session, onFrame func([]byte), onClose func(error)) {
	f.mu.Lock()
	f.onFrame, f.onClose = onFrame, onClose
	f.mu.Unlock()
}
func (f *mobileReconnectFixture) ResizeTerminal(context.Context, core.Session, int, int, int, int) error {
	f.resizeCalls.Add(1)
	return nil
}
func (f *mobileReconnectFixture) ReleaseTerminal(core.Session) {}
func (f *mobileReconnectFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	f.reads.Add(1)
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return adapter.Screen{}, ctx.Err()
		}
	}
	text, _ := f.text.Load().(string)
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: text}, nil
}
func (f *mobileReconnectFixture) closeControl(err error) {
	f.mu.Lock()
	fn := f.onClose
	f.mu.Unlock()
	if fn != nil {
		fn(err)
	}
}
func (f *mobileReconnectFixture) hasControl() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.onClose != nil
}

func TestPhoneTerminalControlStreamDropReattachesAndReplacesSnapshot(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	a.platform = "ios"
	f := &mobileReconnectFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	f.text.Store("initial screen")
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	waitForApp(t, a, func() bool { return a.term.mobile != nil && f.hasControl() })
	resizesBefore, readsBefore := f.resizeCalls.Load(), f.reads.Load()

	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	f.text.Store("fresh after reconnect")
	f.closeControl(nil)
	waitForApp(t, a, func() bool {
		return a.term.snapshotCached && f.resizeCalls.Load() > resizesBefore && f.reads.Load() > readsBefore
	})
	if a.term.screen.Text != "initial screen" {
		t.Fatalf("old screen was replaced before the fresh snapshot landed: %q", a.term.screen.Text)
	}
	close(gate)
	waitForApp(t, a, func() bool {
		return a.term.screen.Text == "fresh after reconnect" && !a.term.snapshotCached && !a.term.controlLost
	})
}
