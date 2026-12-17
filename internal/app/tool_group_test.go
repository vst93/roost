package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// Consecutive tool calls collapse into one disclosure that says how many ran;
// opening it shows the calls themselves, each still opening into its body.
func TestConsecutiveToolCallsCollapseIntoAGroup(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	evs := a.transcript.Get()
	var tools []int
	for i, e := range evs {
		if e.Kind == core.EventTool {
			tools = append(tools, i)
		}
	}
	if len(tools) < 2 {
		t.Fatalf("fixture has %d tool events, want a consecutive pair", len(tools))
	}
	groupLabel := fmt.Sprintf(S("event.toolGroup"), 2) + " · Read · Grep"
	groupRow, ok := tt.AccessByRole(ui.RoleButton, groupLabel)
	if !ok {
		t.Fatalf("the tool run is not one group row; the surface has %v", tt.Texts())
	}
	// The individual calls stay folded inside the closed group.
	if _, ok := tt.AccessByRole(ui.RoleButton, view.ToolLine(evs[tools[0]])); ok {
		t.Fatal("a grouped tool call drew its own row while the group was closed")
	}

	if err := tt.Click(groupLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	readRow, ok := tt.AccessByRole(ui.RoleButton, view.ToolLine(evs[tools[0]]))
	if !ok {
		t.Fatalf("opening the group did not show its tool calls: %v", tt.Texts())
	}
	// The calls sit one layer under their group, indented past its edge.
	if readRow.Bounds.X < groupRow.Bounds.X+8 {
		t.Errorf("a grouped call is not indented under its group: group X=%g call X=%g", groupRow.Bounds.X, readRow.Bounds.X)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, view.ToolLine(evs[tools[1]])); !ok {
		t.Fatal("opening the group did not show the second tool call")
	}

	// A tool row still opens into its body, and hover shows it is a control.
	before := tt.Image().RGBAAt(int(readRow.Bounds.X+4), int(readRow.Bounds.Y+readRow.Bounds.H/2))
	tt.MoveTo(ui.Point{X: readRow.Bounds.X + readRow.Bounds.W/2, Y: readRow.Bounds.Y + readRow.Bounds.H/2})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	after := tt.Image().RGBAAt(int(readRow.Bounds.X+4), int(readRow.Bounds.Y+readRow.Bounds.H/2))
	d := absInt(int(after.R)-int(before.R)) + absInt(int(after.G)-int(before.G)) + absInt(int(after.B)-int(before.B))
	if d < 12 {
		t.Errorf("the folded row has no visible hover: before=%v after=%v delta=%d", before, after, d)
	}
	if err := tt.Click(view.ToolLine(evs[tools[0]])); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("package upload_test") {
		t.Errorf("opening a tool row did not show its body: %v", tt.Texts())
	}
}

// An opened detail body in the light palette is a soft inset, not a glaring
// pure white block under the conversation.
func TestLightFoldedSurfaceIsNotPureWhite(t *testing.T) {
	if c := Light().foldedSurface(); c.R == 255 && c.G == 255 && c.B == 255 {
		t.Fatalf("the light folded surface is pure white: %+v", c)
	}
	if Light().foldedSurface() == Light().conversationCanvas() {
		t.Fatal("the folded surface does not separate from the canvas")
	}
}

// Grouping is by what a row is, not by which tool or agent wrote it: every
// agent's tool events (Read, Edit, Bash, MCP tools, a nameless runtime tool)
// group, while subagent links and thinking rows stay on their own.
func TestGroupingCoversEveryAgentsTools(t *testing.T) {
	for _, tool := range []string{"Read", "Edit", "Bash", "shell", "mcp.search", ""} {
		if !toolGroupable(core.Event{Kind: core.EventTool, Tool: tool}) {
			t.Errorf("tool %q does not join a group", tool)
		}
	}
	if toolGroupable(core.Event{Kind: core.EventTool, ChildID: "child"}) {
		t.Error("a subagent link was grouped as a tool call")
	}
	if toolGroupable(core.Event{Kind: core.EventThinking, Role: core.RoleAssistant}) {
		t.Error("a thinking row was grouped as a tool call")
	}
	group := []core.Event{
		{Kind: core.EventTool, Tool: "Read"},
		{Kind: core.EventTool, Tool: "Edit"},
		{Kind: core.EventTool, Tool: "Bash"},
		{Kind: core.EventTool, Tool: "mcp.search"},
	}
	summary, names, label := toolGroupSummary(group)
	if summary != fmt.Sprintf(S("event.toolGroup"), 4) || names != "Read · Edit · Bash · mcp.search" || !strings.Contains(label, "mcp.search") {
		t.Errorf("mixed group = %q / %q / %q", summary, names, label)
	}
}

// One repeated tool reads as "Read ×N" rather than a generic count.
func TestRepeatedToolGroupNamesTheTool(t *testing.T) {
	group := []core.Event{
		{ID: "a", Kind: core.EventTool, Tool: "Read"},
		{ID: "b", Kind: core.EventTool, Tool: "Read"},
		{ID: "c", Kind: core.EventTool, Tool: "Read"},
	}
	summary, names, label := toolGroupSummary(group)
	if summary != "Read ×3" || names != "" || label != "Read ×3" {
		t.Errorf("summary = %q, names = %q, label = %q", summary, names, label)
	}
}
