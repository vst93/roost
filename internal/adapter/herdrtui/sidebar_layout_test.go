package herdrtui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// An agent row is drawn from the agents layout, and a pane with no agent from the
// spaces layout: two vocabularies, because an agent row can name its tab and a
// space row can name its branch.
func TestAgentAndSpaceRowsUseDifferentLayouts(t *testing.T) {
	path := writeConfig(t, `
[sidebar.agents]
rows = [["state_icon", "workspace", "tab"], ["agent"]]

[sidebar.spaces]
rows = [["workspace"], ["branch"]]
`)
	layout := readSidebarLayout(path)
	agent := core.Session{Agent: "pi", WorkspaceLabel: "roost", TabLabel: "main", GitBranch: "feature/x"}
	if got := layout.rowsFor(agent.Agent); len(got) != 2 || got[1][0].kind != tokenAgent {
		t.Errorf("agent rows = %+v, want two rows ending with the agent", got)
	}
	shell := core.Session{WorkspaceLabel: "roost", TabLabel: "main", GitBranch: "feature/x"}
	if got := layout.rowsFor(shell.Agent); len(got) != 2 || got[1][0].kind != tokenBranch {
		t.Errorf("space rows = %+v, want two rows ending with the branch", got)
	}
}

// A per-agent override wins over the shared layout, which is what herdr's
// rows_by_agent is for.
func TestAPerAgentLayoutWins(t *testing.T) {
	path := writeConfig(t, `
[sidebar.agents]
rows = [["agent"]]
[sidebar.agents.rows_by_agent]
claude = [["workspace"], ["pane"]]
`)
	layout := readSidebarLayout(path)
	rows := layout.rowsFor("claude")
	if len(rows) != 2 || rows[0][0].kind != tokenWorkspace || rows[1][0].kind != tokenPane {
		t.Errorf("claude's rows = %+v, want the override", rows)
	}
	// Another agent keeps the shared layout.
	if rows := layout.rowsFor("pi"); len(rows) != 1 || rows[0][0].kind != tokenAgent {
		t.Errorf("pi's rows = %+v, want the shared layout", rows)
	}
}

// A styled token keeps the style the config asked for.
func TestAStyledTokenKeepsItsStyle(t *testing.T) {
	path := writeConfig(t, `
[sidebar.agents]
rows = [[{ token = "workspace", fg = "#89b4fa", bold = true }]]
`)
	layout := readSidebarLayout(path)
	rows := layout.rowsFor("pi")
	if len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	token := rows[0][0]
	if token.color != "#89b4fa" || !token.bold {
		t.Errorf("token = %+v, want the configured colour and weight", token)
	}
}

// A config this window cannot parse leaves herdr's own default in place, rather
// than half of it: a row nobody asked for is worse than the one the runtime would
// have drawn.
func TestABrokenConfigIsTheDefault(t *testing.T) {
	path := writeConfig(t, "this is not toml [[[")
	layout := readSidebarLayout(path)
	want := defaultSidebarLayout()
	if len(layout.rows) != len(want.rows) || layout.rows[0][1].kind != tokenWorkspace {
		t.Errorf("rows = %+v, want herdr's default", layout.rows)
	}
}

// A missing file is the default too: a person who never opened their config still
// sees the arrangement the runtime would have given them.
func TestNoConfigIsTheDefault(t *testing.T) {
	layout := readSidebarLayout(filepath.Join(t.TempDir(), "absent.toml"))
	if len(layout.rows) == 0 || layout.rows[0][0].kind != tokenStateIcon {
		t.Errorf("rows = %+v, want herdr's default", layout.rows)
	}
}

// A token this window has no value for is dropped rather than printed as its own
// name: "$foo" in a row would be showing the config file instead of the row.
func TestAnUnknownTokenIsDropped(t *testing.T) {
	path := writeConfig(t, `
[sidebar.agents]
rows = [["workspace", "not_a_token", "$custom"]]
`)
	layout := readSidebarLayout(path)
	rows := layout.rowsFor("pi")
	if len(rows) != 1 || len(rows[0]) != 2 {
		t.Fatalf("rows = %+v, want the workspace and the custom token", rows)
	}
	if rows[0][1].kind != "$custom" {
		t.Errorf("second token = %q, want the custom one", rows[0][1].kind)
	}
}

// The rows a pane resolves are the fields the config asked for, with the values
// this window has, and empty ones left out.
func TestSidebarRowsResolveTheConfiguredFields(t *testing.T) {
	t.Setenv(herdrConfigPathEnv, writeConfig(t, `
[sidebar.agents]
rows = [["state_text", "workspace"], ["tab", "pane", "agent"]]
`))
	s := core.Session{
		Agent: "pi", Status: core.StatusWorking, WorkspaceLabel: "roost",
		TabLabel: "main", PaneLabel: "", // no pane label: that token has no value
	}
	rows := SidebarRows(s)
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want two lines", rows)
	}
	if rows[0][0].Text != "working" || rows[0][1].Text != "roost" {
		t.Errorf("first line = %+v", rows[0])
	}
	if len(rows[1]) != 2 || rows[1][0].Text != "main" || rows[1][1].Text != "pi" {
		t.Errorf("second line = %+v, want the tab and the agent without the empty pane", rows[1])
	}
}

// A custom token resolves to the metadata the runtime reported for the pane.
func TestACustomTokenIsThePaneMetadata(t *testing.T) {
	t.Setenv(herdrConfigPathEnv, writeConfig(t, `
[sidebar.agents]
rows = [["$ticket", "agent"]]
`))
	s := core.Session{Agent: "pi", Tokens: map[string]string{"ticket": "ABC-123"}}
	rows := SidebarRows(s)
	if len(rows) != 1 || rows[0][0].Text != "ABC-123" {
		t.Errorf("rows = %+v, want the reported ticket", rows)
	}
}

// writeConfig writes a config file and returns its path.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
