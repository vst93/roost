package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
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

func (f reorderFixture) Reorder(_ context.Context, s core.Session, before string) error {
	f.calls <- s.ID + ">" + before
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
