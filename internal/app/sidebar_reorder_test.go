package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type reorderFixture struct {
	workspaceFixture
	calls chan string
}

func (f reorderFixture) List(context.Context) ([]core.Session, error) {
	var out []core.Session
	for i := 1; i <= 4; i++ {
		id := "w1:p" + string(rune('0'+i))
		out = append(out, core.Session{ID: id, Title: "pane " + id, Agent: "pi", Status: core.StatusIdle,
			Runtime: "tui", Workspace: "w1", WorkspaceLabel: "Roost",
			Tab: "w1:t" + string(rune('0'+i)), TabLabel: id, TabOrder: i, TerminalID: "term" + string(rune('0'+i))})
	}
	return out, nil
}

func (f reorderFixture) Reorder(_ context.Context, req adapter.ReorderRequest) error {
	f.calls <- req.Session.ID + ">" + req.Before
	return nil
}

// A drag in the herdr sidebar moves a row to a slot: the rows it crosses make
// room, and the order is recorded locally rather than asked of the runtime.
func TestSidebarDragMovesARowToASlot(t *testing.T) {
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
	if len(rows) != 4 {
		t.Fatalf("sidebar has %d rows, want 4", len(rows))
	}
	if !a.reorderable() {
		t.Fatal("the herdr sidebar is not reorderable")
	}
	center := func(i int) ui.Point {
		b := a.sidebarRows[rows[i].Session.Key()].Bounds()
		return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	}
	tt.Drag(center(0), center(2))
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	ids := func() []string {
		var out []string
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			out = append(out, row.Session.ID)
		}
		return out
	}
	if got := ids(); len(got) != 4 || got[0] != "w1:p2" || got[1] != "w1:p3" || got[2] != "w1:p1" || got[3] != "w1:p4" {
		t.Fatalf("drag 0 -> slot 2 shows %v, want [w1:p2 w1:p3 w1:p1 w1:p4]", got)
	}
	if saved := a.settings.Get().HerdrOrder; len(saved) != 4 || saved[2] != "herdr\x00w1:p1" {
		t.Errorf("saved order = %v, want the dragged row third", saved)
	}
	rows = sidebarSessionRows(a.sidebarFeed.Peek())
	tt.Drag(center(3), center(0))
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if got := ids(); len(got) != 4 || got[0] != "w1:p4" || got[1] != "w1:p2" || got[2] != "w1:p3" || got[3] != "w1:p1" {
		t.Fatalf("drag last -> slot 0 shows %v, want [w1:p4 w1:p2 w1:p3 w1:p1]", got)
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

// A grouped list drags only inside a group: a shell cannot be dropped among
// the agents, and an agent can still be reordered among agents.
func TestSidebarDragStaysInsideItsGroup(t *testing.T) {
	t.Run("by pane type", func(t *testing.T) {
		sessions := []core.Session{
			groupedPane("w1:p1", "agent one", 1, "w1", "Roost", "w1:t1", false),
			groupedPane("w1:p2", "agent two", 2, "w1", "Roost", "w1:t2", false),
			groupedPane("w1:p3", "shell", 3, "w1", "Roost", "w1:t3", true),
		}
		a, tt, f := dragApp(t, sessions, groupPaneType)
		rows := sidebarSessionRows(a.sidebarFeed.Peek())
		if len(rows) != 3 {
			t.Fatalf("sidebar has %d rows, want 3", len(rows))
		}
		center := func(i int) ui.Point {
			b := a.sidebarRows[rows[i].Session.Key()].Bounds()
			return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		}
		tt.Drag(center(2), center(0))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if got := a.settings.Get().HerdrOrder; len(got) != 0 {
			t.Fatalf("a shell dragged into the agent group changed the order: %v", got)
		}
		tt.Drag(center(1), center(0))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		ids := func() []string {
			var out []string
			for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
				out = append(out, row.Session.ID)
			}
			return out
		}
		if got := ids(); len(got) != 3 || got[0] != "w1:p2" || got[1] != "w1:p1" || got[2] != "w1:p3" {
			t.Fatalf("grouped drag shows %v, want [w1:p2 w1:p1 w1:p3]", got)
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
		center := func(i int) ui.Point {
			b := a.sidebarRows[rows[i].Session.Key()].Bounds()
			return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		}
		tt.Drag(center(2), center(0))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if got := a.settings.Get().HerdrOrder; len(got) != 0 {
			t.Fatalf("a row dragged into another workspace changed the order: %v", got)
		}
		tt.Drag(center(1), center(0))
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		ids := func() []string {
			var out []string
			for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
				out = append(out, row.Session.ID)
			}
			return out
		}
		if got := ids(); len(got) != 3 || got[0] != "w1:p2" || got[1] != "w1:p1" || got[2] != "w2:p1" {
			t.Fatalf("workspace drag shows %v, want [w1:p2 w1:p1 w2:p1]", got)
		}
		select {
		case req := <-f.calls:
			t.Fatalf("a drag reached the runtime: %+v", req)
		default:
		}
	})
}

// A dropped row keeps its place across later refreshes without the runtime
// knowing about the move: the saved local order is laid over each new listing.
func TestDroppedRowKeepsItsPlaceInTheLocalOrder(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "two", 2, "w1", "Roost", "w1:t2", false),
		groupedPane("w1:p3", "three", 3, "w1", "Roost", "w1:t3", false),
		groupedPane("w1:p4", "four", 4, "w1", "Roost", "w1:t4", false),
	}
	a, tt, f := dragApp(t, sessions, groupNone)
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	center := func(i int) ui.Point {
		b := a.sidebarRows[rows[i].Session.Key()].Bounds()
		return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	}
	tt.Drag(center(0), center(2))
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	ids := func() []string {
		var out []string
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			out = append(out, row.Session.ID)
		}
		return out
	}
	if got := ids(); len(got) != 4 || got[0] != "w1:p2" || got[1] != "w1:p3" || got[2] != "w1:p1" || got[3] != "w1:p4" {
		t.Fatalf("after the drop the list shows %v, want [w1:p2 w1:p3 w1:p1 w1:p4]", got)
	}
	// A fresh listing in the runtime's order must not undo the drag.
	a.rev.Set(a.rev.Peek() + 1)
	tt.Frame()
	if got := ids(); len(got) != 4 || got[2] != "w1:p1" {
		t.Fatalf("after a refresh the list shows %v, want the dragged row third", got)
	}
	select {
	case req := <-f.calls:
		t.Fatalf("the move reached the runtime: %+v", req)
	default:
	}
}

// The lifted row follows the pointer between slots instead of jumping from one
// slot to the next.
func TestDraggingFollowsThePointer(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "two", 2, "w1", "Roost", "w1:t2", false),
		groupedPane("w1:p3", "three", 3, "w1", "Roost", "w1:t3", false),
	}
	a, tt, _ := dragApp(t, sessions, groupNone)
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	b := a.sidebarRows[rows[0].Session.Key()].Bounds()
	start := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.PressButton(start, 0, 1)
	tt.MoveTo(ui.Point{X: start.X, Y: start.Y + 12})
	if !a.reorder.active {
		t.Fatal("moving past the slop did not lift the row")
	}
	if abs32(a.reorder.dragY-12) > 1 {
		t.Errorf("lifted row is at %g, want to follow the pointer to 12", a.reorder.dragY)
	}
	moved := a.sidebarRows[rows[0].Session.Key()].Bounds()
	if abs32((moved.Y-b.Y)-12) > 1.5 {
		t.Errorf("lifted row moved %g on screen, want 12", moved.Y-b.Y)
	}
	tt.ReleaseButton(ui.Point{X: start.X, Y: start.Y + 12}, 0)
}
