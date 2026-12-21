package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

type reorderFixture struct {
	workspaceFixture
	calls chan string
}

func (f reorderFixture) List(context.Context) ([]core.Session, error) {
	var out []core.Session
	for _, p := range []struct {
		id, ws, label string
		order, tab    int
	}{
		{"w1:p1", "w1", "Roost", 1, 1},
		{"w1:p2", "w1", "Roost", 2, 2},
		{"w2:p1", "w2", "Other", 1, 1},
		{"w2:p2", "w2", "Other", 2, 2},
		{"w3:p1", "w3", "Third", 1, 1},
	} {
		out = append(out, core.Session{ID: p.id, Title: "pane " + p.id, Agent: "pi", Status: core.StatusIdle,
			Runtime: "tui", Workspace: p.ws, WorkspaceLabel: p.label, WorkspaceOrder: p.order,
			Tab: p.ws + ":t" + string(rune('0'+p.tab)), TabLabel: p.id, TabOrder: p.tab, TerminalID: "term-" + p.id})
	}
	return out, nil
}

func (f reorderFixture) Reorder(_ context.Context, req adapter.ReorderRequest) error {
	f.calls <- req.Session.ID + ">" + req.Before
	return nil
}

// A drag in the herdr sidebar moves a whole workspace block: its panes have no
// order of their own, so they stay together and the whole block lands among the
// other workspaces.
func TestSidebarDragMovesAWorkspaceBlock(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := reorderFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}, calls: make(chan string, 4)}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	if len(rows) != 5 {
		t.Fatalf("sidebar has %d rows, want 5", len(rows))
	}
	if got := []string{rows[0].Session.ID, rows[1].Session.ID, rows[2].Session.ID}; got[0] != "w1:p1" || got[1] != "w1:p2" || got[2] != "w2:p1" {
		t.Fatalf("initial rows = %+v", got)
	}
	if !a.reorderable() {
		t.Fatal("the herdr sidebar is not reorderable")
	}
	center := func(i int) ui.Point {
		b := a.sidebarRows[rows[i].Session.Key()].Bounds()
		return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	}
	ids := func() []string {
		var out []string
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			out = append(out, row.Session.ID)
		}
		return out
	}
	// Drag the first workspace past the last: both of its panes move together.
	tt.Drag(center(0), center(4))
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	want := []string{"w2:p1", "w2:p2", "w3:p1", "w1:p1", "w1:p2"}
	if got := ids(); !slices.Equal(got, want) {
		t.Fatalf("drag w1 to the end shows %v, want %v", got, want)
	}
	if saved := a.settings.Get().HerdrOrder; len(saved) != 5 || saved[4] != "herdr\x00w1:p2" {
		t.Errorf("saved order = %v, want the w1 block saved together", saved)
	}
	// A small nudge inside one workspace changes nothing: its panes are a unit.
	before := a.settings.Get().HerdrOrder
	rows = sidebarSessionRows(a.sidebarFeed.Peek())
	b := a.sidebarRows[rows[0].Session.Key()].Bounds()
	start := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.Drag(start, ui.Point{X: start.X, Y: start.Y + 10})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if got := a.settings.Get().HerdrOrder; !slices.Equal(got, before) {
		t.Fatalf("dragging inside a workspace reordered it: %v -> %v", before, got)
	}
	select {
	case got := <-f.calls:
		t.Fatalf("a drag reached the runtime: %s", got)
	case <-time.After(60 * time.Millisecond):
	}
}

type groupedReorderFixture struct {
	workspaceFixture
	sessions []core.Session
	calls    chan adapter.ReorderRequest
}

func (f *groupedReorderFixture) List(context.Context) ([]core.Session, error) {
	return f.sessions, nil
}

func (f *groupedReorderFixture) Reorder(_ context.Context, req adapter.ReorderRequest) error {
	f.calls <- req
	return nil
}

func groupedPane(id, title string, order int, workspace, workspaceLabel, tab string, terminal bool) core.Session {
	agent := "pi"
	if terminal {
		agent = ""
	}
	return core.Session{
		ID: id, Title: title, Agent: agent, Status: core.StatusIdle, Runtime: "tui",
		Workspace: workspace, WorkspaceLabel: workspaceLabel, WorkspaceOrder: 1,
		Tab: tab, TabLabel: title, TabOrder: order, TerminalID: "term-" + id, TerminalOnly: terminal,
	}
}

func dragApp(t *testing.T, sessions []core.Session, grouping int) (*App, *ui.Tester, *groupedReorderFixture) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &groupedReorderFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}, sessions: sessions, calls: make(chan adapter.ReorderRequest, 4)}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "herdr", client.StateConnected)
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = grouping
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	return a, tt, f
}

// Grouped by pane type, a drag stays inside that kind's section, but the
// workspace block it moves still carries every pane of that workspace.
func TestSidebarDragStaysInsideItsGroup(t *testing.T) {
	t.Run("by pane type", func(t *testing.T) {
		sessions := []core.Session{
			groupedPane("w1:a1", "agent one", 1, "w1", "Roost", "w1:t1", false),
			groupedPane("w1:s1", "shell one", 2, "w1", "Roost", "w1:t2", true),
			groupedPane("w2:a1", "agent two", 1, "w2", "Other", "w2:t1", false),
			groupedPane("w2:s1", "shell two", 2, "w2", "Other", "w2:t2", true),
		}
		a, tt, f := dragApp(t, sessions, groupPaneType)
		rows := sidebarSessionRows(a.sidebarFeed.Peek())
		if len(rows) != 4 {
			t.Fatalf("sidebar has %d rows, want 4", len(rows))
		}
		center := func(row view.Row) ui.Point {
			b := a.sidebarRows[row.Session.Key()].Bounds()
			return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		}
		findRow := func(id string) view.Row {
			for _, row := range sidebarSessionRows(a.sidebarFeed.Peek()) {
				if row.Session.ID == id {
					return row
				}
			}
			t.Fatalf("no row %s", id)
			return view.Row{}
		}
		// Dragging shell two over shell one moves the whole w2 workspace before
		// w1 inside the shells group only: the agents group keeps its order,
		// and the flat order is untouched.
		tt.Drag(center(findRow("w2:s1")), center(findRow("w1:s1")))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		prefs := a.settings.Get().HerdrGrouping["paneType"]
		saved := prefs.Rows["sidebar.shells"]
		wantShells := []string{herdrOrderKey(core.SessionKey{Source: "herdr", ID: "w2:s1"}), herdrOrderKey(core.SessionKey{Source: "herdr", ID: "w1:s1"})}
		if !slices.Equal(saved, wantShells) {
			t.Fatalf("shells row order = %v, want %v", saved, wantShells)
		}
		if got := a.settings.Get().HerdrOrder; len(got) != 0 {
			t.Fatalf("a grouped drag rewrote the flat order: %v", got)
		}
		if got := prefs.Rows["sidebar.agents"]; len(got) != 0 {
			t.Fatalf("a shells drag rewrote the agents order: %v", got)
		}
		after := sidebarSessionRows(a.sidebarFeed.Get())
		if len(after) != 4 || after[0].Session.ID != "w1:a1" || after[1].Session.ID != "w2:a1" ||
			after[2].Session.ID != "w2:s1" || after[3].Session.ID != "w1:s1" {
			t.Fatalf("rows after the shells drag = %+v, want agents untouched and shells w2 before w1", after)
		}
		select {
		case req := <-f.calls:
			t.Fatalf("a drag reached the runtime: %+v", req)
		default:
		}
	})
	t.Run("by workspace", func(t *testing.T) {
		sessions := []core.Session{
			groupedPane("w1:p1", "one", 1, "w1", "Roost", "w1:t1", false),
			groupedPane("w1:p2", "two", 2, "w1", "Roost", "w1:t2", false),
			groupedPane("w2:p1", "other", 1, "w2", "Other", "w2:t1", false),
		}
		a, tt, f := dragApp(t, sessions, groupWorkspace)
		rows := sidebarSessionRows(a.sidebarFeed.Peek())
		if len(rows) != 3 {
			t.Fatalf("sidebar has %d rows, want 3", len(rows))
		}
		center := func(row view.Row) ui.Point {
			b := a.sidebarRows[row.Session.Key()].Bounds()
			return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		}
		findRow := func(id string) view.Row {
			for _, row := range sidebarSessionRows(a.sidebarFeed.Peek()) {
				if row.Session.ID == id {
					return row
				}
			}
			t.Fatalf("no row %s", id)
			return view.Row{}
		}
		// Dragging inside w1 changes nothing: the panes of one workspace are
		// one block, and the view's groups are reordered by their headings.
		tt.Drag(center(findRow("w1:p2")), center(findRow("w1:p1")))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if got := a.settings.Get().HerdrOrder; len(got) != 0 {
			t.Fatalf("a drag inside one workspace changed the order: %v", got)
		}
		headerPoint := func(title string) ui.Point {
			for _, it := range a.sidebarItems() {
				if it.header && it.group.Title == title {
					b := a.sidebarGroupHeaders[it.workspace].Bounds()
					return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
				}
			}
			t.Fatalf("no group heading %q", title)
			return ui.Point{}
		}
		// Dragging the w2 heading above w1 records the group order for this
		// grouping only; the flat row order stays untouched.
		tt.Drag(headerPoint("Other"), headerPoint("Roost"))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		order := a.settings.Get().HerdrGrouping["workspace"].Order
		if !slices.Equal(order, []string{"workspace:w2", "workspace:w1"}) {
			t.Fatalf("workspace group order = %v, want w2 before w1", order)
		}
		if got := a.settings.Get().HerdrOrder; len(got) != 0 {
			t.Fatalf("a group drag rewrote the flat order: %v", got)
		}
		ids := func() []string {
			var out []string
			for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
				out = append(out, row.Session.ID)
			}
			return out
		}
		if got := ids(); !slices.Equal(got, []string{"w2:p1", "w1:p1", "w1:p2"}) {
			t.Fatalf("workspace header drag shows %v, want [w2:p1 w1:p1 w1:p2]", got)
		}
		select {
		case req := <-f.calls:
			t.Fatalf("a drag reached the runtime: %+v", req)
		default:
		}
	})
}

// Grouping by pane type, a group heading drags the whole group, including
// across the other kind: the view's own group order changes, while each group's
// rows stay where they were.
func TestGroupHeadingDragReordersGroupsWithinOneView(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:a1", "agent one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:s1", "shell one", 2, "w1", "Roost", "w1:t2", true),
		groupedPane("w2:a1", "agent two", 1, "w2", "Other", "w2:t1", false),
		groupedPane("w2:s1", "shell two", 2, "w2", "Other", "w2:t2", true),
	}
	a, tt, f := dragApp(t, sessions, groupPaneType)
	headerPoint := func(kind string) ui.Point {
		for _, it := range a.sidebarItems() {
			if it.header && it.workspace.id == kind {
				b := a.sidebarGroupHeaders[it.workspace].Bounds()
				return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
			}
		}
		t.Fatalf("no %s group heading", kind)
		return ui.Point{}
	}
	shells := headerPoint("sidebar.shells")
	agents := headerPoint("sidebar.agents")
	// While the heading is dragged, the group is active and its rows stay in
	// the list (they collapse under the heading through their own transforms).
	tt.PressButton(shells, 0, 1)
	tt.MoveTo(ui.Point{X: shells.X, Y: shells.Y - 10})
	if !a.groupReorder.active || a.groupReorder.from != 1 {
		t.Fatalf("heading drag did not start: active=%v from=%d", a.groupReorder.active, a.groupReorder.from)
	}
	if got := len(sidebarSessionRows(a.sidebarFeed.Get())); got != 4 {
		t.Fatalf("dragging a group removed rows: %d left", got)
	}
	tt.MoveTo(agents)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if a.groupReorder.to != 0 {
		t.Fatalf("dragged group target = %d, want 0", a.groupReorder.to)
	}
	tt.ReleaseButton(agents, 0)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	order := a.settings.Get().HerdrGrouping["paneType"].Order
	if !slices.Equal(order, []string{"sidebar.shells", "sidebar.agents"}) {
		t.Fatalf("pane type group order = %v, want shells before agents", order)
	}
	if got := a.settings.Get().HerdrOrder; len(got) != 0 {
		t.Fatalf("a group drag rewrote the flat order: %v", got)
	}
	var titles []string
	for _, it := range a.sidebarItems() {
		if it.header {
			titles = append(titles, it.group.Title)
		}
	}
	if !slices.Equal(titles, []string{S("sidebar.shells"), S("sidebar.agents")}) {
		t.Fatalf("headings after drag = %v", titles)
	}
	// The drop is not a click: the heading stays open.
	if a.collapsedWorkspaces[workspaceKey{id: "sidebar.shells", mode: groupPaneType}] {
		t.Fatal("releasing a dragged heading folded the group")
	}
	// A plain click on a heading still folds it.
	tt.ClickAt(headerPoint("sidebar.agents"))
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !a.collapsedWorkspaces[workspaceKey{id: "sidebar.agents", mode: groupPaneType}] {
		t.Fatal("clicking a heading did not fold the group")
	}
	select {
	case req := <-f.calls:
		t.Fatalf("a group drag reached the runtime: %+v", req)
	default:
	}
}

// Dragging one source heading moves that source's whole group, and the saved
// order belongs to the source grouping view only.
func TestSourceHeadingDragReordersSourceGroups(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	w := attachWorkspaceFixture(t, a)
	other := core.Source{ID: "other-herdr", Kind: core.KindHerdrTUI, Name: "Other herdr", Remote: true}
	a.client.Add(t.Context(), other, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitConnState(t, a, other.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupSource
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var keys []workspaceKey
	for _, it := range a.sidebarItems() {
		if it.header {
			keys = append(keys, it.workspace)
		}
	}
	if len(keys) != 2 {
		t.Fatalf("source headings = %d, want 2", len(keys))
	}
	point := func(k workspaceKey) ui.Point {
		b := a.sidebarGroupHeaders[k].Bounds()
		return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	}
	tt.Drag(point(keys[1]), point(keys[0]))
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	want := []string{herdrGroupPersistKey(groupSource, keys[1]), herdrGroupPersistKey(groupSource, keys[0])}
	if got := a.settings.Get().HerdrGrouping["source"].Order; !slices.Equal(got, want) {
		t.Fatalf("source group order = %v, want %v", got, want)
	}
	if got := a.settings.Get().HerdrOrder; len(got) != 0 {
		t.Fatalf("a source group drag rewrote the flat order: %v", got)
	}
}

// A dropped workspace block keeps its place across later refreshes without the
// runtime knowing about the move: the saved local order is laid over each new
// listing.
func TestDroppedRowKeepsItsPlaceInTheLocalOrder(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "two", 2, "w1", "Roost", "w1:t2", false),
		groupedPane("w2:p1", "other", 1, "w2", "Other", "w2:t1", false),
		groupedPane("w3:p1", "third", 1, "w3", "Third", "w3:t1", false),
	}
	a, tt, f := dragApp(t, sessions, groupNone)
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	center := func(i int) ui.Point {
		b := a.sidebarRows[rows[i].Session.Key()].Bounds()
		return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	}
	tt.Drag(center(0), center(3))
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	ids := func() []string {
		var out []string
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			out = append(out, row.Session.ID)
		}
		return out
	}
	want := []string{"w2:p1", "w3:p1", "w1:p1", "w1:p2"}
	if got := ids(); !slices.Equal(got, want) {
		t.Fatalf("after the drop the list shows %v, want %v", got, want)
	}
	// A fresh listing in the runtime's order must not undo the drag.
	a.rev.Set(a.rev.Peek() + 1)
	tt.Frame()
	if got := ids(); !slices.Equal(got, want) {
		t.Fatalf("after a refresh the list shows %v, want %v", got, want)
	}
	select {
	case req := <-f.calls:
		t.Fatalf("the move reached the runtime: %+v", req)
	default:
	}
}

// The lifted workspace block follows the pointer between slots instead of
// jumping from one slot to the next: every row of the workspace moves together.
func TestDraggingFollowsThePointer(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "two", 2, "w1", "Roost", "w1:t2", false),
		groupedPane("w2:p1", "other", 1, "w2", "Other", "w2:t1", false),
	}
	a, tt, _ := dragApp(t, sessions, groupNone)
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	b := a.sidebarRows[rows[0].Session.Key()].Bounds()
	b2 := a.sidebarRows[rows[1].Session.Key()].Bounds()
	start := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.PressButton(start, 0, 1)
	tt.MoveTo(ui.Point{X: start.X, Y: start.Y + 12})
	if !a.reorder.active {
		t.Fatal("moving past the slop did not lift the block")
	}
	if abs32(a.reorder.dragY-12) > 1 {
		t.Errorf("lifted block is at %g, want to follow the pointer to 12", a.reorder.dragY)
	}
	moved := a.sidebarRows[rows[0].Session.Key()].Bounds()
	moved2 := a.sidebarRows[rows[1].Session.Key()].Bounds()
	if abs32((moved.Y-b.Y)-12) > 1.5 {
		t.Errorf("first row of the block moved %g on screen, want 12", moved.Y-b.Y)
	}
	if abs32((moved2.Y-b2.Y)-12) > 1.5 {
		t.Errorf("second row of the block moved %g on screen, want 12", moved2.Y-b2.Y)
	}
	tt.ReleaseButton(ui.Point{X: start.X, Y: start.Y + 12}, 0)
}
