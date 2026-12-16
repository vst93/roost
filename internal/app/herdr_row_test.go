package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type herdrRowFixture struct{ workspaceFixture }

func (herdrRowFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{
		{
			ID: "w1:p2", Title: "Review the build", Agent: "pi", Status: core.StatusIdle, Runtime: "tui",
			Cwd: "/home/dev/apps/upload-service", GitBranch: "feature/sidebar",
			Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t2", TabLabel: "Agent", TabOrder: 2,
			TerminalID: "term2", TerminalTitle: "π Review the build",
		},
		{
			ID: "w1:p1", Title: "zsh", Status: core.StatusIdle, Runtime: "tui",
			Cwd: "/home/dev/apps/api", GitBranch: "main",
			Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TabLabel: "Shell", TabOrder: 1,
			TerminalID: "term1", TerminalOnly: true, Writable: true,
		},
	}, nil
}

func herdrRowApp(t *testing.T) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return herdrRowFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 1)}}, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	return a
}

func TestHerdrRowsShowTitleBranchDirectoryAndKind(t *testing.T) {
	a := herdrRowApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{"Review the build", "zsh", "feature/sidebar", "main", "upload-service", "api", "Roost"} {
		if !tt.HasText(want) {
			t.Errorf("herdr row is missing %q: %v", want, tt.Texts())
		}
	}
	if !tt.HasText("pi") {
		t.Fatalf("agent badge missing: %v", tt.Texts())
	}
	if !tt.HasText(S("tab.terminal")) {
		t.Fatalf("terminal kind mark missing: %v", tt.Texts())
	}
}

func TestHerdrRowsHideWorkspaceInsideWorkspaceGroups(t *testing.T) {
	a := herdrRowApp(t)
	a.sidebarNav.grouping = groupWorkspace
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The workspace is the heading, and the rows still carry their own facts.
	if !tt.HasText("Roost") || !tt.HasText("feature/sidebar") || !tt.HasText("upload-service") {
		t.Fatalf("grouped herdr rows lost facts: %v", tt.Texts())
	}
	row, ok := tt.AccessByRole(ui.RoleButton, "zsh · Local herdr · herdr / w1:p1")
	if !ok {
		t.Fatal("terminal row missing")
	}
	for _, info := range tt.AccessAll() {
		if info.Role != ui.RoleText || info.Name != "Roost" {
			continue
		}
		if info.Bounds.Y >= row.Bounds.Y && info.Bounds.Y < row.Bounds.Y+row.Bounds.H {
			t.Fatalf("workspace label repeated inside a grouped row: %+v in %+v", info.Bounds, row.Bounds)
		}
	}
}

func TestHerdrDirName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/home/dev/apps/upload-service", "upload-service"},
		{`C:\work\roost`, "roost"},
		{"/", ""},
		{"", ""},
		{"relative", "relative"},
	} {
		if got := herdrDirName(tc.in); got != tc.want {
			t.Errorf("herdrDirName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHerdrRowsFitTheNarrowestSidebar(t *testing.T) {
	a := herdrRowApp(t)
	a.setSidebarWidth(SidebarMinWidth)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	limit := float32(SidebarMinWidth)
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if b.W <= 0 || b.H <= 0 || b.X >= limit {
			continue
		}
		if right := b.X + b.W; right > limit+0.5 {
			t.Fatalf("%q ends at x=%g, past the narrow sidebar %g", info.Name, right, limit)
		}
	}
}
