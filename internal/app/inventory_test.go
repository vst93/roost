package app

import (
	"context"
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const rawShellPrompt = "$ git status\nOn branch main\nnothing to commit, working tree clean\n$ "

type workspaceFixture struct{ sent chan string }

func (w workspaceFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (w workspaceFixture) List(context.Context) ([]core. // The herdr list is its panes, in the runtime's order: the fixture's two are
	// the shell first and the agent second, by tab.
	// The shortcut cycles Hermes -> herdr -> History -> Hermes, so one press
	// lands on History, not back on Hermes. Each mode keeps its own filters:
	// the History step must not inherit the query set for Hermes, and coming
	// full circle must bring the query back.
	// Grouped by workspace, the workspace is a heading and its panes are the rows
	// under it.
	// The pane-type filter narrows the rows, and the grouping is what shapes them.
	Session, error) {
	return []core.Session{{ID: "w1:p2", Title: "Review the build", Agent: "pi", Status: core.StatusIdle, Runtime: "tui", Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t2", TabLabel: "Agent", TabOrder: 2, TerminalID: "term2"}, {ID: "w1:p1", Title: "zsh", Status: core.StatusIdle, Runtime: "tui", Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TabLabel: "Shell", TabOrder: 1, TerminalID: "term1", TerminalOnly: true}}, nil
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
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: tab, Text: output, ANSI: "\x1b[36m" + output + "\x1b[0m"}, nil
}
func (w workspaceFixture) SendTerminalInput(_ context.Context, session core.Session, line string) error {
	w.sent <- session.ID + ":" + line
	return nil
}
func (w workspaceFixture) Close() error {
	return nil
}
func attachWorkspaceFixture(t *testing.T, a *App) workspaceFixture {
	t.Helper()
	w := workspaceFixture{make(chan string, 2)}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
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
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return fixture, nil
	})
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
		if item.row.Session.Source == "herdr" {
			t.Fatal("a herdr pane in Hermes mode")
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("Herdr")
	items := a.sidebarItems()
	if a.inventory.Get() != inventoryHerdr || len(items) != 2 || items[0].row.Session.ID != "w1:p1" {
		t.Fatalf("wrong pane order: %+v", items)
	}
	click("zsh · Local herdr · herdr / w1:p1")
	waitTerminal(t, a)
	tt.Frame()
	t.Cleanup(a.closeTerminal)
	if a.term.screen.Text != rawShellPrompt || a.loading.Get() || len(a.transcript.Get()) != 0 {
		t.Fatalf("shell did not open directly in terminal: %+v", a.term)
	}
	if _, ok := tt.AccessNamed(S("composer.label")); ok {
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
	if len(w.sent) != 1 || <-w.sent != "w1:p1:echo test" || a.term.input.text.Get() != "" {
		t.Fatal("terminal input did not go to the selected shell once")
	}
	click("Review the build · Local herdr · herdr / w1:p2")
	waitLoad(t, a)
	tt.Frame()
	if a.termOpen.Get() || len(a.transcript.Get()) != 35 {
		t.Fatal("agent did not open in Chat")
	}
	click(S("composer.label"))
	tt.Type("unfinished reply")
	tt.Frame()
	a.following.Set(false)
	a.list.ScrollTo(5, s.Start)
	tt.Frame()
	before, _ := a.list.Visible()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
	waitTerminal(t, a)
	tt.Frame()
	if _, ok := tt.AccessNamed(S("composer.label")); ok {
		t.Fatal("composer is accessible over terminal")
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
	tt.Frame()
	after, _ := a.list.Visible()
	if a.termOpen.Get() || a.composer.Get() != "unfinished reply" || before != after {
		t.Fatalf("Chat state reset on return: term=%v draft=%q rows=%d/%d", a.termOpen.Get(), a.composer.Get(), before, after)
	}
	click(S("composer.label"))
	tt.Command("undo")
	tt.Frame()
	if a.composer.Get() != "" {
		t.Fatalf("Chat undo lost after switching panes: %q", a.composer.Get())
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyH)
	tt.Frame()
	if a.inventory.Get() != inventoryHistory {
		t.Fatalf("one cycle from herdr landed on inventory %d, want History", a.inventory.Get())
	}
	if a.sidebarNav.query != "" {
		t.Fatalf("History inherited another mode's query %q", a.sidebarNav.query)
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyH)
	tt.Frame()
	if a.inventory.Get() != inventoryHermes || a.sidebarNav.query != "upload" {
		t.Fatalf("switching modes lost Hermes filters: inventory=%d query=%q", a.inventory.Get(), a.sidebarNav.query)
	}
	other := core.Source{ID: "other-herdr", Kind: core.KindHerdrTUI, Name: "Other herdr", Remote: true}
	a.client.Add(t.Context(), other, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitConnState(t, a, other.ID, client.StateConnected)
	click("Herdr")
	if got := a.sidebarFilterStatus(); got.listed != 4 {
		t.Fatalf("herdr mode should show both connections by default: %+v", got)
	}
	target := a.selected.Get()
	click(S("sidebar.filtersLabel"))
	click(other.Name)
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{other.ID}) {
		t.Fatalf("herdr chip chose %v, want only %q", got, other.ID)
	}
	for _, item := range a.sidebarItems() {
		if item.row.Session.ID != "" && item.row.Session.Source != other.ID {
			t.Fatal("a pane from the previous connection is still listed")
		}
	}
	// A second chip adds the local host back instead of replacing the remote.
	click("Local herdr")
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{"herdr", other.ID}) {
		t.Fatalf("multi-select kept %v, want local and remote", got)
	}
	seen := map[core.SourceID]bool{}
	rows := 0
	for _, item := range a.sidebarItems() {
		if item.header {
			t.Fatalf("flat multi-host list added a heading: %+v", item.group.Title)
		}
		if item.row.Session.ID != "" {
			rows++
			seen[item.row.Session.Source] = true
			remote := item.row.Session.Source == other.ID
			if item.showRemote != remote {
				t.Fatalf("flat row %v remote mark=%t, want %t", item.row.Session.Key(), item.showRemote, remote)
			}
			if item.remoteName != "" {
				t.Fatalf("single remote host named %q; the name is only for several remote hosts", item.remoteName)
			}
		}
	}
	if !seen["herdr"] || !seen[other.ID] || rows != 4 {
		t.Fatalf("multi-select did not show panes from both connections: rows=%d seen=%v", rows, seen)
	}
	if a.selected.Get() != target {
		t.Fatal("changing source scope changed the selected pane")
	}
	// Drop the local chip again so the grouping assertions below cover one host.
	click("Local herdr")
	if got := a.sidebarNav.sources.Get(); !slices.Equal(got, []core.SourceID{other.ID}) {
		t.Fatalf("removing one source kept %v, want only %q", got, other.ID)
	}
	click(S("sidebar.groupWorkspace"))
	items = a.sidebarItems()
	if len(items) != 3 || !items[0].header || items[0].group.Title != "Roost" {
		t.Fatalf("workspace grouping: %+v", items)
	}
	a.sidebarNav.grouping = groupPaneType
	a.sidebarNav.paneType = paneShell
	items = a.sidebarItems()
	if len(items) != 2 || items[0].group.Title != S("sidebar.shells") || !items[1].row.Session.TerminalOnly {
		t.Fatalf("pane type grouping and filtering: %+v", items)
	}
	a.sidebarNav.paneType = paneAny
	a.sidebarNav.grouping = groupNone
}

func TestHerdrMultiSourceMergesKindGroupsWithSourceMarks(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	w := attachWorkspaceFixture(t, a)
	other := core.Source{ID: "other-herdr", Kind: core.KindHerdrTUI, Name: "Other herdr", Remote: true}
	a.client.Add(t.Context(), other, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitConnState(t, a, other.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupPaneType
	items := a.sidebarItems()
	headings := map[string]int{}
	agentsByHost := map[core.SourceID]int{}
	shellsByHost := map[core.SourceID]int{}
	current := ""
	for _, item := range items {
		switch {
		case item.header:
			headings[item.group.Title]++
			current = item.workspace.id
		case item.row.Session.ID != "":
			remote := item.row.Session.Source == other.ID
			if item.showRemote != remote {
				t.Errorf("row %v remote mark=%t, want %t", item.row.Session.Key(), item.showRemote, remote)
			}
			if item.workspace.source != "" {
				t.Errorf("kind group %v is split by host %q", item.workspace, item.workspace.source)
			}
			switch current {
			case "sidebar.agents":
				agentsByHost[item.row.Session.Source]++
			case "sidebar.shells":
				shellsByHost[item.row.Session.Source]++
			}
		}
	}
	if len(headings) != 2 || headings[S("sidebar.agents")] != 1 || headings[S("sidebar.shells")] != 1 {
		t.Fatalf("kind headings = %v, want one merged Agents and one Shells", headings)
	}

	for _, host := range []core.SourceID{"herdr", other.ID} {
		if agentsByHost[host] != 1 || shellsByHost[host] != 1 {
			t.Errorf("host %q rows: agents=%d shells=%d, want one each", host, agentsByHost[host], shellsByHost[host])
		}
	}
	// The same workspace name on two hosts is one section with host marks.
	a.sidebarNav.grouping = groupWorkspace
	items = a.sidebarItems()
	workspaceHeadings := 0
	workspaceRows := 0
	for _, item := range items {
		if item.header {
			workspaceHeadings++
			if item.group.Title != "Roost" {
				t.Errorf("workspace heading = %q, want Roost", item.group.Title)
			}
			continue
		}
		if item.row.Session.ID != "" {
			workspaceRows++
			remote := item.row.Session.Source == other.ID
			if item.showRemote != remote {
				t.Errorf("workspace row %v remote mark=%t, want %t", item.row.Session.Key(), item.showRemote, remote)
			}
		}
	}
	if workspaceHeadings != 1 || workspaceRows != 4 {
		t.Fatalf("merged workspace: headings=%d rows=%d, want 1 and 4", workspaceHeadings, workspaceRows)
	}
	// Grouped by source, each host is its own heading and owns only its rows.
	a.sidebarNav.grouping = groupSource
	items = a.sidebarItems()
	sourceHeadings := map[string]int{}
	sourceRows := map[core.SourceID]int{}
	source := core.SourceID("")
	for _, item := range items {
		if item.header {
			sourceHeadings[item.group.Title]++
			source = item.workspace.source
			continue
		}
		if item.row.Session.ID == "" {
			continue
		}
		sourceRows[item.row.Session.Source]++
		if item.row.Session.Source != source {
			t.Errorf("row %v is under source %q, want its own %q", item.row.Session.Key(), source, item.row.Session.Source)
		}
	}
	if sourceHeadings["Local herdr"] != 1 || sourceHeadings["Other herdr"] != 1 {
		t.Fatalf("source headings = %v, want one per host", sourceHeadings)
	}
	if sourceRows["herdr"] != 2 || sourceRows[other.ID] != 2 {
		t.Fatalf("source rows = %v, want two under each host", sourceRows)
	}
}

func TestHerdrNamesRemoteHostsOnlyWhenThereAreSeveral(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	w := attachWorkspaceFixture(t, a)
	for _, src := range []core.Source{
		{ID: "stage", Kind: core.KindHerdrTUI, Name: "Stage", Remote: true},
		{ID: "prod", Kind: core.KindHerdrTUI, Name: "Prod", Remote: true},
	} {
		a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
			return w, nil
		})
		waitConnState(t, a, src.ID, client.StateConnected)
	}
	a.setInventory(inventoryHerdr)
	names := map[core.SourceID]string{}
	marked := map[core.SourceID]bool{}
	for _, item := range a.sidebarItems() {
		if item.row.Session.ID == "" {
			continue
		}
		source := item.row.Session.Source
		marked[source] = item.showRemote
		names[source] = item.remoteName
	}
	if marked["herdr"] {
		t.Error("local rows should carry no remote mark")
	}
	for _, id := range []core.SourceID{"stage", "prod"} {
		if !marked[id] || names[id] == "" {
			t.Errorf("remote host %q mark=%t name=%q, want marked and named", id, marked[id], names[id])
		}
	}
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
		if a.termOpen.Get() {
			waitTerminal(t, a)
		}
		tt.Frame()
		labels := []string{S("header.sidebar")}
		if pane == "w1:p2" {
			events := slices.Clone(a.transcript.Get())
			events[0].Role, events[2].Role = core.RoleUser, core.RoleUser
			a.transcript.Set(events)
			tt.Frame()
			// The chat pane carries the chat/terminal switch and the turn rail.
			labels = append(labels, S("tab.terminal"), S("turn.title"))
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
	if a.hasSel.Get() || a.termOpen.Get() || a.inventory.Get() != inventoryHerdr {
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
	}{{"herdr-terminal-dark", 1240, 820, false, false}, {"herdr-terminal-light", 640, 820, true, false}, {"herdr-terminal-phone-zh", 390, 844, true, true}} {
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		attachKeyboardFixture(t, a)
		if scene.light {
			a.pal = Light()
			a.theme = Light().Theme(false)
		}
		if scene.phone {
			a.platform = "ios"
			i18n.Set(i18n.ZH)
			defer i18n.Set(i18n.EN)
		}
		a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
		t.Cleanup(a.closeTerminal)
		waitTerminal(t, a)
		tt := ui.NewTester(a.View, float32(scene.w), float32(scene.h))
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
