package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// reconnectRefreshFixture is a connected source whose List can be made to fail
// and recover, and whose transcript/screen reads are counted.
type reconnectRefreshFixture struct {
	failing         atomic.Bool
	chat            bool
	transcriptReads atomic.Int32
	screenReads     atomic.Int32
	transcriptText  atomic.Value
	screenText      atomic.Value
}

func (f *reconnectRefreshFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *reconnectRefreshFixture) List(context.Context) ([]core.Session, error) {
	if f.failing.Load() {
		return nil, errors.New("link down")
	}
	if f.chat {
		return []core.Session{{
			ID: "s1", Title: "Chat", Agent: "pi", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Work", Tab: "w1:t1", TabLabel: "Main", TerminalID: "term1",
		}}, nil
	}
	return []core.Session{{
		ID: "w1:p1", Title: "zsh", Status: core.StatusIdle, Runtime: "tui",
		Workspace: "w1", WorkspaceLabel: "Work", Tab: "w1:t1", TabLabel: "Main", TerminalID: "term1",
		TerminalOnly: true,
	}}, nil
}
func (f *reconnectRefreshFixture) Transcript(_ context.Context, _ string, _ int) ([]core.Event, error) {
	f.transcriptReads.Add(1)
	text, _ := f.transcriptText.Load().(string)
	return []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: text}}, nil
}
func (f *reconnectRefreshFixture) ReadScreen(_ context.Context, pane string) (adapter.Screen, error) {
	f.screenReads.Add(1)
	text, _ := f.screenText.Load().(string)
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: text}, nil
}
func (f *reconnectRefreshFixture) SendTerminalInput(context.Context, core.Session, string) error {
	return nil
}
func (f *reconnectRefreshFixture) Close() error { return nil }

// A source moving from non-connected to connected refreshes the open
// transcript immediately instead of waiting for the next list interval.
func TestReconnectRefreshesOpenTranscriptImmediately(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &reconnectRefreshFixture{chat: true}
	f.transcriptText.Store("old reply")
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: src.ID, ID: "s1"}
	a.open(k)
	waitForApp(t, a, func() bool {
		return len(a.transcript.Peek()) == 1 && a.transcript.Peek()[0].Text == "old reply"
	})

	f.failing.Store(true)
	if err := a.client.Refresh(t.Context(), src.ID); err == nil {
		t.Fatal("failing refresh reported success")
	}
	waitConnState(t, a, src.ID, client.StateReconnecting)
	before := f.transcriptReads.Load()
	f.transcriptText.Store("new reply")
	f.failing.Store(false)
	if err := a.client.Refresh(t.Context(), src.ID); err != nil {
		t.Fatal(err)
	}
	waitConnState(t, a, src.ID, client.StateConnected)
	waitForApp(t, a, func() bool {
		return f.transcriptReads.Load() > before && len(a.transcript.Peek()) == 1 && a.transcript.Peek()[0].Text == "new reply"
	})
}

// The same transition refreshes an open terminal pane's screen immediately.
func TestReconnectRefreshesOpenTerminalScreenImmediately(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &reconnectRefreshFixture{}
	f.screenText.Store("old screen")
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: src.ID, ID: "w1:p1"}
	a.open(k)
	waitTerminal(t, a)
	if a.term.screen.Text != "old screen" {
		t.Fatalf("initial screen = %q", a.term.screen.Text)
	}

	f.failing.Store(true)
	if err := a.client.Refresh(t.Context(), src.ID); err == nil {
		t.Fatal("failing refresh reported success")
	}
	waitConnState(t, a, src.ID, client.StateReconnecting)
	before := f.screenReads.Load()
	f.screenText.Store("new screen")
	f.failing.Store(false)
	if err := a.client.Refresh(t.Context(), src.ID); err != nil {
		t.Fatal(err)
	}
	waitConnState(t, a, src.ID, client.StateConnected)
	waitForApp(t, a, func() bool {
		return f.screenReads.Load() > before && a.term != nil && a.term.screen.Text == "new screen"
	})
}
