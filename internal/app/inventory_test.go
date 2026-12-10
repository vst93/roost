package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

const rawShellPrompt = "$ git status\nOn branch main\nnothing to commit, working tree clean\n$ "

type workspaceFixture struct {
	sent chan string
}

func (w workspaceFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (w workspaceFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{
		{ID: "w1:p2", Title: "Review the build", Agent: "pi", Status: core.StatusIdle, Runtime: "tui", Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t2", TabLabel: "Agent", TabOrder: 2, TerminalID: "term2"},
		{ID: "w1:p1", Title: "zsh", Status: core.StatusIdle, Runtime: "tui", Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TabLabel: "Shell", TabOrder: 1, TerminalID: "term1", TerminalOnly: true},
	}, nil
}
func (w workspaceFixture) Transcript(_ context.Context, pane string, _ int) ([]core.Event, error) {
	if pane != "w1:p2" {
		return nil, fmt.Errorf("unexpected transcript request for %s", pane)
	}
	events := make([]core.Event, 35)
	for i := range events {
		events[i] = core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: fmt.Sprintf("Build log message %02d", i+1)}
	}
	return events, nil
}
func (w workspaceFixture) ReadScreen(_ context.Context, pane string) (adapter.Screen, error) {
	tab, output := "w1:t1", rawShellPrompt
	if pane == "w1:p2" {
		tab, output = "w1:t2", "π Review the build\n  Waiting for input"
	}
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: tab, Text: output,
		ANSI: "\x1b[36m" + output + "\x1b[0m"}, nil
}
func (w workspaceFixture) SendTerminalInput(_ context.Context, session core.Session, line string) error {
	w.sent <- session.ID + ":" + line
	return nil
}
func (w workspaceFixture) Close() error { return nil }

func attachWorkspaceFixture(t *testing.T, a *App) workspaceFixture {
	t.Helper()
	w := workspaceFixture{make(chan string, 2)}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return w, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	return w
}

type terminalKeyboardFixture struct{ workspaceFixture }

func (f terminalKeyboardFixture) SendTerminalKeys(_ context.Context, pane core.Session, text string, keys ...string) error {
	f.sent <- pane.ID + ":" + text + ":" + strings.Join(keys, ",")
	return nil
}

func attachKeyboardFixture(t *testing.T, a *App) terminalKeyboardFixture {
	t.Helper()
	fixture := terminalKeyboardFixture{workspaceFixture{sent: make(chan string, 8)}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return fixture, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	return fixture
}

func waitTerminal(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for a.term != nil && (a.term.loading || a.term.input.sending) && time.Now().Before(deadline) {
		waitTickOf(a)
	}
	if a.term == nil || a.term.readAt.IsZero() || a.term.err != nil || a.term.loading || a.term.input.sending {
		t.Fatalf("terminal did not settle: %+v", a.term)
	}
}

func TestSidebarModesOpenShellAndPreserveAgentChat(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	w := attachWorkspaceFixture(t, a)
	a.sidebarNav.query = "upload"
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, item := range a.sidebarItems() {
		if item.wsRow != nil {
			t.Fatal("a herdr workspace in Hermes mode")
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("herdr")
	// The herdr list holds workspaces, one row each: the fixture's panes are all
	// in w1, so the list is one row named after it.
	items := a.sidebarItems()
	if a.inventory != inventoryHerdr || len(items) != 1 || items[0].wsRow == nil ||
		items[0].wsRow.key.id != "w1" {
		t.Fatalf("wrong workspace list: %+v", items)
	}
	click(items[0].wsRow.label + " · 2 tabs")
	waitTerminal(t, a)
	tt.Frame()
	t.Cleanup(a.closeTerminal)
	if a.term.screen.Text != rawShellPrompt || a.loading || len(a.transcript) != 0 {
		t.Fatalf("shell did not open directly in terminal: %+v", a.term)
	}
	if _, ok := tt.Access(S("composer.label")); ok {
		t.Fatal("chat composer is accessible in terminal")
	}
	click(S("terminal.input"))
	tt.Type("echo test")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(w.sent) != 0 {
		t.Fatal("editing sent terminal input")
	}
	click(S("terminal.submit"))
	waitTerminal(t, a)
	if len(w.sent) != 1 || <-w.sent != "w1:p1:echo test" || a.term.input.text != "" {
		t.Fatal("terminal input did not go to the selected shell once")
	}
	// The second pane of the same workspace is a tab of it, so it is reached from
	// the strip above the terminal rather than from the list.
	click(S("sidebar.tab") + ": Agent")
	waitLoad(t, a)
	tt.Frame()
	if a.termOpen || len(a.transcript) != 35 {
		t.Fatal("agent did not open in Chat")
	}
	click(S("composer.label"))
	tt.Type("unfinished reply")
	tt.Frame()
	a.following, a.list.FollowEnd = false, false
	a.list.ScrollTo(5, ui.Start)
	tt.Frame()
	before, _ := a.list.Visible()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
	waitTerminal(t, a)
	tt.Frame()
	if _, ok := tt.Access(S("composer.label")); ok {
		t.Fatal("composer is accessible over terminal")
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
	tt.Frame()
	after, _ := a.list.Visible()
	if a.termOpen || a.composer != "unfinished reply" || before != after {
		t.Fatalf("Chat state reset on return: term=%v draft=%q rows=%d/%d", a.termOpen, a.composer, before, after)
	}
	click(S("composer.label"))
	tt.Command("undo")
	tt.Frame()
	if a.composer != "" {
		t.Fatalf("Chat undo lost after switching panes: %q", a.composer)
	}
	// The shortcut cycles Hermes -> herdr -> History -> Hermes, so one press
	// lands on History, not back on Hermes. Each mode keeps its own filters:
	// the History step must not inherit the query set for Hermes, and coming
	// full circle must bring the query back.
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyH)
	tt.Frame()
	if a.inventory != inventoryHistory {
		t.Fatalf("one cycle from herdr landed on inventory %d, want History", a.inventory)
	}
	if a.sidebarNav.query != "" {
		t.Fatalf("History inherited another mode's query %q", a.sidebarNav.query)
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyH)
	tt.Frame()
	if a.inventory != inventoryHermes || a.sidebarNav.query != "upload" {
		t.Fatalf("switching modes lost Hermes filters: inventory=%d query=%q", a.inventory, a.sidebarNav.query)
	}
	other := core.Source{ID: "other-herdr", Kind: core.KindHerdrTUI, Name: "Other herdr", Remote: true}
	a.client.Add(t.Context(), other, func(core.Source) (adapter.Adapter, error) { return w, nil })
	waitConnState(t, a, other.ID, client.StateConnected)
	click("herdr")
	if got := a.sidebarFilterStatus(); got.listed != 2 {
		t.Fatalf("herdr mode mixed two connections: %+v", got)
	}
	click(S("sidebar.sourceFilter"))
	click(other.Name)
	if a.sidebarNav.source != other.ID {
		t.Fatal("herdr connection cannot be switched")
	}
	for _, item := range a.sidebarItems() {
		if item.wsRow != nil && item.wsRow.key.source != other.ID {
			t.Fatal("a workspace from the previous connection is still listed")
		}
	}
	target := a.selected
	click(S("sidebar.filtersLabel"))
	remote, ok := tt.AccessByRole(ui.RoleRadio, S("sidebar.remote"))
	if !ok || remote.Bounds.W == 0 || remote.Bounds.H == 0 {
		t.Fatal("connection location filter is missing")
	}
	tt.ClickAt(remote.Bounds.X+remote.Bounds.W/2, remote.Bounds.Y+remote.Bounds.H/2)
	tt.Frame()
	if a.sidebarNav.location != scopeRemote || a.sidebarNav.source != other.ID || a.selected != target {
		t.Fatal("remote filter did not preserve the current pane and narrow connections")
	}
	// The list holds workspaces, and its only grouping is the workspace itself:
	// the runtime already has that level, so grouping by anything else would be
	// this window's idea laid over it.
	items = a.sidebarItems()
	if len(items) != 1 || items[0].wsRow == nil || items[0].wsRow.key.id != "w1" {
		t.Fatalf("workspace list: %+v", items)
	}
	// The pane-type filter still narrows what is inside the workspace, because it
	// is a condition on the panes rather than a regrouping of them.
	a.sidebarNav.paneType = paneShell
	items = a.sidebarItems()
	if len(items) != 1 || items[0].wsRow == nil || len(items[0].wsRow.rows) != 1 ||
		!items[0].wsRow.rows[0].Session.TerminalOnly {
		t.Fatalf("pane type filter: %+v", items)
	}
	a.sidebarNav.paneType = paneAny

}

func TestHerdrPhoneTerminalHeaderFits(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachWorkspaceFixture(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 390, 844)
	for _, pane := range []string{"w1:p2", "w1:p1"} {
		a.open(core.SessionKey{Source: "herdr", ID: pane})
		waitLoad(t, a)
		if a.termOpen {
			waitTerminal(t, a)
		}
		tt.Frame()
		labels := []string{S("header.back"), S("tab.terminal")}
		if pane == "w1:p2" {
			events := slices.Clone(a.transcript)
			events[0].Role, events[2].Role = core.RoleUser, core.RoleUser
			a.transcript = events
			tt.Frame()
			labels = append(labels, S("turn.title"), S("header.more"))
		}
		for _, label := range labels {
			b, ok := tt.Find(label)
			if !ok || b.X < 0 || b.X+b.W > 390 {
				t.Fatalf("%s offscreen in %s: %+v", label, pane, b)
			}
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.hasSel || a.termOpen || a.inventory != inventoryHerdr {
		t.Fatal("Escape did not return to herdr sidebar")
	}
}

func TestHerdrWorkspaceShots(t *testing.T) {
	dir := os.Getenv("ROOST_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, scene := range []struct {
		name         string
		w, h         int
		light, phone bool
	}{
		{"herdr-terminal-dark", 1240, 820, false, false},
		{"herdr-terminal-light", 640, 820, true, false},
		{"herdr-terminal-phone-zh", 390, 844, true, true},
	} {
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		attachKeyboardFixture(t, a)
		if scene.light {
			a.pal, a.theme = Light(), Light().Theme(false)
		}
		if scene.phone {
			a.platform = "ios"
			i18n.Set(i18n.ZH)
			defer i18n.Set(i18n.EN)
		}
		a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
		t.Cleanup(a.closeTerminal)
		waitTerminal(t, a)
		tt := ui.NewTester(a.View, scene.w, scene.h)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, scene.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, tt.Image())
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}
