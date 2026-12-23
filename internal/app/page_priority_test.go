package app

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// priorityFixture is a remote-like source whose data reads stay blocked while
// the test checks that local navigation switches pages first.
type priorityFixture struct {
	gate            chan struct{}
	once            sync.Once
	transcriptCalls atomic.Int32
	screenCalls     atomic.Int32
	layoutCalls     atomic.Int32
	commandCalls    atomic.Int32
}

func (f *priorityFixture) unblock() {
	if f.gate != nil {
		f.once.Do(func() { close(f.gate) })
	}
}

func (f *priorityFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *priorityFixture) Close() error { return nil }
func (f *priorityFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{
		{ID: "terminal", Title: "zsh", Runtime: "tui", Workspace: "w1", Tab: "w1:t1", TerminalID: "t1", TerminalOnly: true, Writable: true},
		{ID: "agent", Title: "Agent", Agent: "pi", Runtime: "tui", Workspace: "w1", Tab: "w1:t2", TerminalID: "t2", Updated: time.Unix(2, 0)},
	}, nil
}
func (f *priorityFixture) wait(ctx context.Context) bool {
	if f.gate == nil {
		return true
	}
	select {
	case <-f.gate:
		return true
	case <-ctx.Done():
		return false
	}
}
func (f *priorityFixture) Transcript(ctx context.Context, id string, _ int) ([]core.Event, error) {
	f.transcriptCalls.Add(1)
	if !f.wait(ctx) {
		return nil, ctx.Err()
	}
	return []core.Event{{ID: "e-" + id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: "loaded"}}, nil
}
func (f *priorityFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	f.screenCalls.Add(1)
	if !f.wait(ctx) {
		return adapter.Screen{}, ctx.Err()
	}
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: "$ ready"}, nil
}
func (f *priorityFixture) Layout(ctx context.Context, s core.Session) (adapter.Layout, error) {
	f.layoutCalls.Add(1)
	if !f.wait(ctx) {
		return adapter.Layout{}, ctx.Err()
	}
	return adapter.Layout{Workspace: s.Workspace, Tab: s.Tab, Panes: []adapter.LayoutPane{{ID: s.ID}}}, nil
}
func (f *priorityFixture) Commands(ctx context.Context, s core.Session) ([]core.Command, error) {
	f.commandCalls.Add(1)
	if !f.wait(ctx) {
		return nil, ctx.Err()
	}
	return []core.Command{{Name: "help"}}, nil
}

// The page a person picks is local state: terminal and agent pages must switch
// before any remote screen, layout, transcript or command read answers. Those
// reads (including a remote login inside them) continue in the background.
func TestSwitchingTerminalAndAgentPagesDoesNotWaitForRemoteReads(t *testing.T) {
	f := &priorityFixture{gate: make(chan struct{})}
	unblock := f.unblock
	t.Cleanup(unblock)
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	src := core.Source{ID: "remote", Kind: core.KindHerdrTUI, Name: "Remote", Remote: true, Transport: "ssh"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)

	terminal := core.SessionKey{Source: src.ID, ID: "terminal"}
	start := time.Now()
	a.open(terminal)
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("opening a terminal waited for remote data: %v", elapsed)
	}
	if a.selected.Get() != terminal || !a.termOpen.Get() || a.term == nil {
		t.Fatalf("terminal page did not switch immediately: selected=%v term=%v", a.selected.Get(), a.term != nil)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	start = time.Now()
	tt.Frame()
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("rendering the terminal page waited on remote data: %v", elapsed)
	}

	agent := core.SessionKey{Source: src.ID, ID: "agent"}
	start = time.Now()
	a.open(agent)
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("opening an agent page waited for remote data: %v", elapsed)
	}
	if a.selected.Get() != agent || a.hasSel.Peek() != true || !a.loading.Get() {
		t.Fatalf("agent page did not switch immediately: selected=%v loading=%v", a.selected.Get(), a.loading.Get())
	}
	start = time.Now()
	tt.Frame()
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("rendering the agent page waited on remote data: %v", elapsed)
	}
	// The background reads are still outstanding; releasing them completes the
	// page without changing which page was selected.
	unblock()
	waitForApp(t, a, func() bool { return !a.loading.Get() && len(a.transcript.Peek()) == 1 })
	if a.selected.Get() != agent {
		t.Fatalf("late remote data moved the selection: %v", a.selected.Get())
	}
}

// A burst of remote notices is applied in bounded turns so input and page
// switches are not starved until every event has been processed.
func TestNoticeBurstIsAppliedInBoundedTurns(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	total := noticeFlushBudget*2 + 7
	a.noticeMu.Lock()
	for i := 0; i < total; i++ {
		a.noticeQueue = append(a.noticeQueue, core.Notice{
			Source:  "remote",
			Session: "burst",
			Event:   &core.Event{ID: "e" + itoa(i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: "x"},
		})
	}
	a.noticeMu.Unlock()
	k := core.SessionKey{Source: "remote", ID: "burst"}
	a.flushNotices()
	if got := a.unreadOf(k); got != noticeFlushBudget {
		t.Fatalf("first turn applied %d notices, want bounded %d", got, noticeFlushBudget)
	}
	a.flushNotices()
	if got := a.unreadOf(k); got != noticeFlushBudget*2 {
		t.Fatalf("second turn unread = %d, want %d", got, noticeFlushBudget*2)
	}
	a.flushNotices()
	if got := a.unreadOf(k); got != total {
		t.Fatalf("final unread = %d, want %d", got, total)
	}
	if a.noticeQueue != nil {
		t.Fatalf("notice queue still has %d entries", len(a.noticeQueue))
	}
}

// While a remote source is still authenticating/listing, a cached session can
// already be opened: the page belongs to local state and does not wait for the
// login/list round trip before appearing.
func TestOpeningCachedSessionDuringRemoteLoginSwitchesPageImmediately(t *testing.T) {
	f := &priorityFixture{gate: make(chan struct{})}
	t.Cleanup(f.unblock)
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	src := core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote", Remote: true, Transport: "ssh"}
	key := core.SessionKey{Source: src.ID, ID: "agent"}
	a.client.SeedSessions(src.ID, []core.Session{{
		ID: key.ID, Source: src.ID, Title: "Cached conversation", Status: core.StatusIdle, Runtime: "tui",
	}})
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	start := time.Now()
	a.open(key)
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("opening a cached session waited for remote login/list: %v", elapsed)
	}
	if a.selected.Get() != key || !a.hasSel.Get() || !a.loading.Get() {
		t.Fatalf("cached page did not switch before login: selected=%v hasSel=%v loading=%v", a.selected.Get(), a.hasSel.Get(), a.loading.Get())
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("state.loadingTitle")) {
		t.Fatalf("loading page for the cached session missing: %v", tt.Texts())
	}
}
