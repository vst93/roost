package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type herdrRowFixture struct {
	workspaceFixture
	sessions []core.Session
}

func (f herdrRowFixture) List(context.Context) ([]core.Session, error) {
	if len(f.sessions) > 0 {
		return f.sessions, nil
	}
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
	return herdrRowsApp(t, nil)
}

func herdrRowsApp(t *testing.T, sessions []core.Session) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return herdrRowFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 1)}, sessions: sessions}, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	return a
}

func TestHerdrRowsShowTitleBranchDirectoryAndKind(t *testing.T) {
	a := herdrRowApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{"Review the build", "zsh", herdrClip("feature/sidebar", herdrMetaMax), "main", "upload-service", "api", "Roost"} {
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
	if !tt.HasText("Roost") || !tt.HasText(herdrClip("feature/sidebar", herdrMetaMax)) || !tt.HasText("upload-service") {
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

func TestHerdrTerminalTitleKeepsOnlyThePath(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"devbox: ~/apps/api", "~/apps/api"},
		{"devbox:/home/dev/apps/api", "/home/dev/apps/api"},
		{"tar@devbox: /home/dev/apps/api", "/home/dev/apps/api"},
		{"host: C:\\work\\roost", `C:\work\roost`},
		{`C:\work\roost`, `C:\work\roost`},
		{"https://example.com/docs", "https://example.com/docs"},
		{"fish: interactive", "fish: interactive"},
		{"π - roost", "π - roost"},
		{"zsh", "zsh"},
		{"", ""},
	} {
		if got := herdrTerminalTitle(tc.in); got != tc.want {
			t.Errorf("herdrTerminalTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHerdrTerminalRowShowsPathWithoutMachinePrefix(t *testing.T) {
	a := herdrRowsApp(t, []core.Session{{
		ID: "w1:p1", Title: "devbox: ~/apps/api", TerminalTitle: "devbox: ~/apps/api",
		Status: core.StatusIdle, Runtime: "tui", Cwd: "/home/dev/apps/api", GitBranch: "main",
		Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TabLabel: "Shell",
		TerminalID: "term1", TerminalOnly: true, Writable: true,
	}})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find("~/apps/api"); !ok {
		t.Fatalf("terminal path missing: %v", tt.Texts())
	}
	if _, ok := tt.Find("devbox: ~/apps/api"); ok {
		t.Fatalf("machine prefix still shown as the title: %v", tt.Texts())
	}
}

func TestHerdrAgentRowLeadsWithItsNameAndDropsTheBadge(t *testing.T) {
	a := herdrRowsApp(t, []core.Session{{
		ID: "w1:p1", Title: "Review the build", Agent: "custom-agent", Status: core.StatusIdle, Runtime: "tui",
		Cwd: "/home/dev/apps/upload-service", GitBranch: "main",
		Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TabLabel: "Agent",
		TerminalID: "term1",
	}})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	name, ok := tt.Find("custom-agent")
	if !ok {
		t.Fatalf("agent name missing: %v", tt.Texts())
	}
	title, ok := tt.Find("Review the build")
	if !ok {
		t.Fatalf("title missing: %v", tt.Texts())
	}
	if name.X >= title.X || name.Y >= title.Y+8 {
		t.Fatalf("agent name %+v is not at the start of the title line %+v", name, title)
	}
}

func TestHerdrMetaFieldsClipAndPutDirectoryBeforeBranch(t *testing.T) {
	cwd := "/home/dev/apps/a-really-long-directory-name"
	branch := "feature/a-very-long-branch-name"
	a := herdrRowsApp(t, []core.Session{{
		ID: "w1:p1", Title: "shell", Status: core.StatusIdle, Runtime: "tui",
		Cwd: cwd, GitBranch: branch,
		Workspace: "w1", WorkspaceLabel: "very-long-workspace-name", Tab: "w1:t1", TabLabel: "Shell",
		TerminalID: "term1", TerminalOnly: true, Writable: true,
	}})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	workspace := herdrClip("very-long-workspace-name", herdrMetaMax)
	dir := herdrClip("a-really-long-directory-name", herdrMetaMax)
	branchText := herdrClip(branch, herdrMetaMax)
	for _, want := range []string{workspace, dir, branchText} {
		if !tt.HasText(want) {
			t.Fatalf("clipped field %q missing: %v", want, tt.Texts())
		}
	}
	wr, ok := tt.Find(workspace)
	if !ok {
		t.Fatalf("workspace missing: %v", tt.Texts())
	}
	dr, ok := tt.Find(dir)
	if !ok {
		t.Fatalf("directory missing: %v", tt.Texts())
	}
	br, ok := tt.Find(branchText)
	if !ok {
		t.Fatalf("branch missing: %v", tt.Texts())
	}
	if !(wr.X < dr.X && dr.X < br.X) {
		t.Fatalf("second line order = workspace %g, directory %g, branch %g", wr.X, dr.X, br.X)
	}
}

func TestHerdrClip(t *testing.T) {
	for _, tc := range []struct {
		in   string
		max  int
		want string
	}{
		{"upload-service", 14, "upload-service"},
		{"feature/sidebar", 14, "feature/sideb…"},
		{"a-really-long-directory-name", 14, "a-really-long…"},
		{"anything", 1, "…"},
		{"short", 0, "short"},
	} {
		if got := herdrClip(tc.in, tc.max); got != tc.want {
			t.Errorf("herdrClip(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}

func TestHerdrScreenTagNamesTheSharedTab(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    core.Session
		want string
	}{
		{"numbered default", core.Session{TabLabel: "2", TabOrder: 2}, "T2"},
		{"named tab", core.Session{TabLabel: "review", TabOrder: 2}, "review"},
		{"number without order", core.Session{TabLabel: "3"}, "T3"},
		{"empty label uses order", core.Session{TabOrder: 4}, "T4"},
		{"named tab clips", core.Session{TabLabel: "a-very-long-tab-name"}, "a-very-lo…"},
	} {
		if got := herdrScreenTag(tc.s); got != tc.want {
			t.Errorf("%s: herdrScreenTag = %q, want %q", tc.name, got, tc.want)
		}
	}
}
