package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func boardColumnsFixture(t *testing.T) *App {
	t.Helper()
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true, view: "board",
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list: []tasks.Task{
			{ID: "t-backlog", Title: "Backlog task", State: tasks.StateBacklog},
			{ID: "t-queued", Title: "Queued task", State: tasks.StateQueued},
			{ID: "t-running", Title: "Running task", State: tasks.StateRunning},
			{ID: "t-review", Title: "Review task", State: tasks.StateReview},
			{ID: "t-done", Title: "Done task", State: tasks.StateDone},
			{ID: "t-canceled", Title: "Canceled task", State: tasks.StateCanceled},
		},
	}
	return a
}

// A fresh board shows every lane; choosing a subset hides the rest and widens
// the remaining lanes within their bounds.
func TestTaskBoardColumnsConfigAndWidths(t *testing.T) {
	a := boardColumnsFixture(t)
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, col := range taskBoardColumns {
		if _, ok := a.taskDropGroups[col.target]; !ok {
			t.Fatalf("default board missing column %q", col.id)
		}
	}
	first := a.taskDropGroups[tasks.StateBacklog].Bounds()
	second := a.taskDropGroups[tasks.StateQueued].Bounds()
	last := a.taskDropGroups[tasks.StateCanceled].Bounds()
	board := a.taskViewport.Bounds()
	sixW := first.W
	if sixW < 112 || sixW > 420 {
		t.Fatalf("six-column width = %g, want within [112,420]", sixW)
	}
	if gap := second.X - (first.X + first.W); abs32(gap-taskBoardGap) > 1 {
		t.Fatalf("lane gap = %g, want %g", gap, taskBoardGap)
	}
	if first.X < board.X-1 || last.X+last.W > board.X+board.W+1 {
		t.Fatalf("six lanes span [%g,%g], want inside board [%g,%g]", first.X, last.X+last.W, board.X, board.X+board.W)
	}
	if used := last.X + last.W - first.X; abs32(used-board.W) > 2 {
		t.Fatalf("six lanes use %g of board width %g, want full width", used, board.W)
	}
	// The horizontal scrollbar rides in the strip under the lanes, clear of
	// their bottom edge.
	if bottom := first.Y + first.H; abs32(bottom-(board.Y+board.H-Space8)) > 1 {
		t.Fatalf("lane bottom = %g, want %g above board bottom for the scrollbar", bottom, board.Y+board.H-Space8)
	}

	a.setSettings(func(st *store.Settings) {
		st.TasksBoardColumns = []string{"backlog", "done"}
	})
	tt.Frame()
	if _, ok := a.taskDropGroups[tasks.StateBacklog]; !ok {
		t.Fatal("configured board missing backlog lane")
	}
	if _, ok := a.taskDropGroups[tasks.StateDone]; !ok {
		t.Fatal("configured board missing done lane")
	}
	for _, hidden := range []tasks.State{tasks.StateQueued, tasks.StateRunning, tasks.StateReview, tasks.StateCanceled} {
		if _, ok := a.taskDropGroups[hidden]; ok {
			t.Fatalf("hidden lane %q is still on the board", hidden)
		}
	}
	twoFirst := a.taskDropGroups[tasks.StateBacklog].Bounds()
	twoLast := a.taskDropGroups[tasks.StateDone].Bounds()
	twoW := twoFirst.W
	if twoW <= sixW {
		t.Fatalf("two-column lane width = %g, want wider than six-column %g", twoW, sixW)
	}
	if twoW > 720 {
		t.Fatalf("two-column lane width = %g, past max 720", twoW)
	}
	if used := twoLast.X + twoLast.W - twoFirst.X; abs32(used-board.W) > 2 {
		t.Fatalf("two lanes use %g of board width %g, want full width", used, board.W)
	}

	// At a wider window all six lanes grow past their narrow-window width.
	a.setSettings(func(st *store.Settings) { st.TasksBoardColumns = nil })
	tt.Resize(1920, 1080)
	tt.Frame()
	wideW := a.taskDropGroups[tasks.StateBacklog].Bounds().W
	if wideW <= sixW {
		t.Fatalf("wide six-column lane = %g, want wider than at 1240 (%g)", wideW, sixW)
	}
	if wideW > 720 {
		t.Fatalf("wide lane width = %g, past max 720", wideW)
	}
}

// The board display button opens a panel with a check box per column, and the
// choices persist in settings. The last visible column cannot be hidden.
func TestTaskBoardColumnsPanel(t *testing.T) {
	a := boardColumnsFixture(t)
	a.screen.Set(ScreenTasks)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	btn, ok := tt.AccessByRole(ui.RoleButton, S("tasks.board.columns"))
	if !ok {
		t.Fatal("board display button missing")
	}
	tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tt.Frame()
	if !tt.HasText(S("tasks.board.columnsHint")) {
		t.Fatalf("board display panel did not open; texts = %q", tt.Texts())
	}

	info, ok := tt.AccessByRole(ui.RoleCheckBox, S("tasks.board.canceled"))
	if !ok {
		// Fall back to the text hit when the checkbox role name differs.
		if err := tt.Click(S("tasks.board.canceled")); err != nil {
			t.Fatalf("click canceled checkbox: %v", err)
		}
	} else {
		tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	}
	tt.Frame()
	got := a.settings.Get().TasksBoardColumns
	if len(got) != 5 {
		t.Fatalf("saved columns = %q, want five of six", got)
	}
	if _, ok := a.taskDropGroups[tasks.StateCanceled]; ok {
		t.Fatal("canceled lane still rendered after unchecking it")
	}
	if !tt.HasText(S("tasks.board.columnsHint")) {
		t.Fatal("board display panel closed after toggling one column")
	}

	// Hiding every remaining column is refused.
	a.setSettings(func(st *store.Settings) { st.TasksBoardColumns = []string{"backlog"} })
	a.setTaskBoardColumnVisible("backlog", false)
	if sel := taskBoardSelection(a.settings.Get()); !sel["backlog"] {
		t.Fatal("hiding the last visible column was allowed")
	}

	// Show all restores the default of no override.
	a.resetTaskBoardColumns()
	if got := a.settings.Get().TasksBoardColumns; len(got) != 0 {
		t.Fatalf("reset columns = %q, want default empty", got)
	}
	if len(a.taskBoardVisibleColumns()) != len(taskBoardColumns) {
		t.Fatalf("reset left %d visible columns, want all", len(a.taskBoardVisibleColumns()))
	}
}

func TestTaskBoardSelectionFallsBackFromUnknown(t *testing.T) {
	sel := taskBoardSelection(store.Settings{TasksBoardColumns: []string{"bogus", "done", "done"}})
	if len(sel) != 1 || !sel["done"] {
		t.Fatalf("selection = %v, want only done", sel)
	}
	sel = taskBoardSelection(store.Settings{TasksBoardColumns: []string{"bogus"}})
	if len(sel) != len(taskBoardColumns) {
		t.Fatalf("unknown-only selection = %v, want all columns", sel)
	}
}
