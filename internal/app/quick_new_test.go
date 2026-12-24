package app

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type quickNewFixture struct {
	workspaceFixture
	mu      sync.Mutex
	cloned  []core.Session
	tabs    int
	fromCwd string
	fromAgt string
	runs    []string
}

func (f *quickNewFixture) List(ctx context.Context) ([]core.Session, error) {
	list, err := f.workspaceFixture.List(ctx)
	if err != nil {
		return nil, err
	}
	list[0].Cwd = "/repo"
	f.mu.Lock()
	defer f.mu.Unlock()
	return append(list, f.cloned...), nil
}

func (f *quickNewFixture) RunCommand(_ context.Context, _ core.Session, name, arg string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, "/"+name+" "+arg)
	return "", nil
}

func (f *quickNewFixture) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.runs...)
}

func (f *quickNewFixture) CreateTerminal(_ context.Context, from core.Session) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fromCwd, f.fromAgt = from.Cwd, from.Agent
	f.tabs++
	return "w1:p9", nil
}

func (f *quickNewFixture) CloneSession(_ context.Context, from core.Session) (core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fromCwd, f.fromAgt = from.Cwd, from.Agent
	if from.Cwd != "/repo" || from.Agent != "pi" {
		return core.Session{}, fmt.Errorf("clone saw cwd=%q agent=%q", from.Cwd, from.Agent)
	}
	s := core.Session{
		ID: "w2:p1", Source: from.Source, Title: "Cloned agent", Agent: from.Agent, Cwd: from.Cwd,
		Runtime: "tui", Workspace: "w2", Tab: "w2:t1", TerminalID: "term9", Status: core.StatusIdle,
	}
	f.cloned = append(f.cloned, s)
	return s, nil
}

func TestAgentChatHeaderNewCreatesATabBesideTheCurrentPane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	fixture := &quickNewFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 2)}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return fixture, nil
	})
	waitConnState(t, a, src.ID, client.StateConnected)
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("header.new"))
	if !ok {
		t.Fatalf("agent chat header has no New control: %v", tt.Texts())
	}
	if btn.Bounds.W == 0 {
		t.Fatal("New control has no size")
	}
	if err := tt.Click(S("header.new")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		return fixture.tabs == 1
	})
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.fromCwd != "/repo" || fixture.fromAgt != "pi" {
		t.Fatalf("new tab saw cwd=%q agent=%q", fixture.fromCwd, fixture.fromAgt)
	}
	if len(fixture.cloned) != 0 {
		t.Fatalf("header New cloned a workspace instead of opening a tab: %+v", fixture.cloned)
	}
}

// The composer's /new is the agent's own command: it resets the conversation
// in the current pane, unlike the header's New control, which opens another
// session beside it.
func TestSlashNewResetsTheCurrentAgentConversation(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	fixture := &quickNewFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 2)}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return fixture, nil
	})
	waitConnState(t, a, src.ID, client.StateConnected)
	waitSessions(t, a)
	open := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(open)
	waitLoad(t, a)
	if !a.submitCommand("/new") {
		t.Fatal("/new was not handled by the window")
	}
	waitForApp(t, a, func() bool { return len(fixture.commands()) == 1 })
	if got := fixture.commands(); len(got) != 1 || got[0] != "/new " {
		t.Fatalf("ran %v, want /new in the current pane", got)
	}
	if got := a.selected.Get(); got != open {
		t.Fatalf("selected = %+v, want the current pane", got)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.cloned) != 0 {
		t.Fatalf("slash /new cloned a session: %+v", fixture.cloned)
	}
}
