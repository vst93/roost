package app

import (
	"context"
	"sync"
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
// room, and the runtime is told the row goes before the neighbour after the
// slot it landed in.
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
	select {
	case got := <-f.calls:
		if want := rows[0].Session.ID + ">" + rows[3].Session.ID; got != want {
			t.Fatalf("drag 0 -> slot 2 moved %s, want %s", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("the drag did not reach the runtime")
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	tt.Drag(center(3), center(1))
	select {
	case got := <-f.calls:
		if want := rows[3].Session.ID + ">" + rows[1].Session.ID; got != want {
			t.Fatalf("drag 3 -> slot 1 moved %s, want %s", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("the second drag did not reach the runtime")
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
		select {
		case req := <-f.calls:
			t.Fatalf("a shell dragged into the agent group reached the runtime: %+v", req)
		case <-time.After(80 * time.Millisecond):
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		tt.Drag(center(1), center(0))
		select {
		case req := <-f.calls:
			if req.Session.ID != "w1:p2" || req.Before != "w1:p1" {
				t.Fatalf("agent drag moved %s before %s, want w1:p2 before w1:p1", req.Session.ID, req.Before)
			}
		case <-time.After(time.Second):
			t.Fatal("an agent dragged inside its group did not reach the runtime")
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
		select {
		case req := <-f.calls:
			t.Fatalf("a row dragged into another workspace reached the runtime: %+v", req)
		case <-time.After(80 * time.Millisecond):
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		tt.Drag(center(1), center(0))
		select {
		case req := <-f.calls:
			if req.Session.ID != "w1:p2" || req.Before != "w1:p1" || !req.WithinWorkspace {
				t.Fatalf("workspace drag = %+v, want w1:p2 before w1:p1 inside its workspace", req)
			}
		case <-time.After(time.Second):
			t.Fatal("a row dragged inside its workspace did not reach the runtime")
		}
	})
}

type persistReorderFixture struct {
	workspaceFixture
	mu      sync.Mutex
	order   []string
	calls   chan string
	release chan struct{}
}

func (f *persistReorderFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	ids := append([]string(nil), f.order...)
	f.mu.Unlock()
	out := make([]core.Session, 0, len(ids))
	for i, id := range ids {
		out = append(out, core.Session{
			ID: id, Title: id, Agent: "pi", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
			Tab: "w1:t" + id[len(id)-1:], TabLabel: id, TabOrder: i + 1, TerminalID: "term-" + id,
		})
	}
	return out, nil
}

func (f *persistReorderFixture) Reorder(_ context.Context, req adapter.ReorderRequest) error {
	f.calls <- req.Session.ID + ">" + req.Before
	<-f.release
	f.mu.Lock()
	defer f.mu.Unlock()
	next := make([]string, 0, len(f.order))
	for _, id := range f.order {
		if id != req.Session.ID {
			next = append(next, id)
		}
	}
	at := len(next)
	if req.Before != "" {
		for i, id := range next {
			if id == req.Before {
				at = i
				break
			}
		}
	}
	f.order = append(next[:at], append([]string{req.Session.ID}, next[at:]...)...)
	return nil
}

// A dropped row shows its new place at once instead of falling back while the
// runtime and its fresh listing are in flight.
func TestDroppedRowKeepsItsPlaceWhileTheMoveIsInFlight(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &persistReorderFixture{
		workspaceFixture: workspaceFixture{sent: make(chan string, 4)},
		order:            []string{"w1:p1", "w1:p2", "w1:p3", "w1:p4"},
		calls:            make(chan string, 2),
		release:          make(chan struct{}),
	}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "herdr", client.StateConnected)
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	rows := sidebarSessionRows(a.sidebarFeed.Peek())
	center := func(i int) ui.Point {
		b := a.sidebarRows[rows[i].Session.Key()].Bounds()
		return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	}
	tt.Drag(center(0), center(2))
	select {
	case got := <-f.calls:
		if want := "w1:p1>w1:p4"; got != want {
			t.Fatalf("drag sent %s, want %s", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("the drag did not reach the runtime")
	}
	ids := func() []string {
		var out []string
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			out = append(out, row.Session.ID)
		}
		return out
	}
	if got := ids(); len(got) != 4 || got[0] != "w1:p2" || got[1] != "w1:p3" || got[2] != "w1:p1" || got[3] != "w1:p4" {
		t.Fatalf("while the move is in flight the list shows %v, want [w1:p2 w1:p3 w1:p1 w1:p4]", got)
	}
	close(f.release)
	waitForApp(t, a, func() bool { return !a.reorder.pending.ok })
	tt.Frame()
	if got := ids(); len(got) != 4 || got[0] != "w1:p2" || got[1] != "w1:p3" || got[2] != "w1:p1" || got[3] != "w1:p4" {
		t.Fatalf("after the refresh the list shows %v, want [w1:p2 w1:p3 w1:p1 w1:p4]", got)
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
