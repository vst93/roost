package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// resetConversationFixture models an agent pane whose TUI can start a fresh
// conversation (/new) without changing the pane's session key.
type resetConversationFixture struct {
	workspaceFixture
	conversation atomic.Value // string
	lists        atomic.Int32
	commands     atomic.Int32
	runtime      string
}

func newResetConversationFixture() *resetConversationFixture {
	f := &resetConversationFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	f.conversation.Store("old conversation")
	return f
}

func (f *resetConversationFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}

func (f *resetConversationFixture) List(context.Context) ([]core.Session, error) {
	f.lists.Add(1)
	conv := f.conversation.Load().(string)
	path := "/tmp/old-pi-session.jsonl"
	if conv != "old conversation" {
		path = "/tmp/new-pi-session.jsonl"
	}
	runtime := f.runtime
	if runtime == "" {
		runtime = "tui"
	}
	return []core.Session{{
		ID: "w1:p1", Title: "Pi", Agent: "pi", Status: core.StatusIdle, Runtime: runtime,
		Workspace: "w1", WorkspaceLabel: "Work", Tab: "w1:t1", TabLabel: "Main", TabOrder: 1,
		TerminalID:   "term1",
		AgentSession: &core.SessionRef{Source: "herdr:pi", Agent: "pi", Kind: "path", Value: path},
	}}, nil
}

func (f *resetConversationFixture) Transcript(_ context.Context, _ string, _ int) ([]core.Event, error) {
	conv := f.conversation.Load().(string)
	return []core.Event{{ID: "msg-" + conv, Kind: core.EventMessage, Role: core.RoleAssistant, Text: conv}}, nil
}

func (f *resetConversationFixture) ReadScreen(_ context.Context, pane string) (adapter.Screen, error) {
	conv := f.conversation.Load().(string)
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: "screen: " + conv}, nil
}

func (f *resetConversationFixture) RunCommand(_ context.Context, _ core.Session, _, _ string) (string, error) {
	f.commands.Add(1)
	f.conversation.Store("new conversation")
	return "started a new conversation", nil
}

func transcriptText(a *App) string {
	events := a.transcript.Peek()
	if len(events) == 0 {
		return ""
	}
	return events[len(events)-1].Text
}

// Returning from the terminal must refresh the conversation even when no
// status notice marked it dirty: /new typed inside the terminal changes the
// conversation behind the chat view.
func TestReturningFromTerminalReloadsAReplacedConversation(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := newResetConversationFixture()
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(p1)
	waitLoad(t, a)
	if got := transcriptText(a); got != "old conversation" {
		t.Fatalf("initial transcript = %q", got)
	}
	a.openTerminal()
	waitTerminal(t, a)
	// The agent resets inside the terminal; the pane key does not change.
	f.conversation.Store("new conversation")
	before := f.lists.Load()
	a.returnToChat()
	waitForApp(t, a, func() bool { return transcriptText(a) == "new conversation" })
	if f.lists.Load() <= before {
		t.Fatal("returning from the terminal did not re-list the source to resolve the new session")
	}
	if s, ok := a.client.Session(p1); !ok || s.AgentSession == nil || s.AgentSession.Value != "/tmp/new-pi-session.jsonl" {
		t.Fatalf("session reference after reset = %+v", s.AgentSession)
	}
}

// Running /new through the command entry reloads the conversation and re-lists
// shortly after, so the new session appears without waiting for the periodic
// reconciliation poll.
func TestSlashNewCommandRefreshesTheConversation(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := newResetConversationFixture()
	f.runtime = "acp"
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(p1)
	waitLoad(t, a)
	if got := transcriptText(a); got != "old conversation" {
		t.Fatalf("initial transcript = %q", got)
	}
	beforeLists := f.lists.Load()
	a.submitCommand("/new")
	waitForApp(t, a, func() bool { return f.commands.Load() == 1 && transcriptText(a) == "new conversation" })
	// The delayed reconciliation list runs after the command is accepted.
	deadline := time.Now().Add(2 * time.Second)
	for f.lists.Load() <= beforeLists && time.Now().Before(deadline) {
		waitTickOf(a)
	}
	if f.lists.Load() <= beforeLists {
		t.Fatal("/new did not trigger a source re-list after the agent accepted it")
	}
}

// A TUI-backed agent resets the conversation in place without opening the
// terminal view: /new is the agent's command, not the header's New session.
func TestSlashNewInTUIRuntimeResetsInPlace(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := newResetConversationFixture()
	f.runtime = "tui"
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(p1)
	waitLoad(t, a)
	if !a.submitCommand("/new") {
		t.Fatal("/new was not handled by the window")
	}
	waitForApp(t, a, func() bool { return f.commands.Load() == 1 && transcriptText(a) == "new conversation" })
	if a.termOpen.Get() {
		t.Fatal("/new opened the terminal instead of resetting the conversation in chat")
	}
	if got := a.selected.Get(); got != p1 {
		t.Fatalf("selected = %+v, want the current pane", got)
	}
}
