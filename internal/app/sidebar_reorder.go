package app

import (
	"context"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"time"
)

type reorderState struct {
	key    core.SessionKey
	offset *ui.Signal[ui.Point]
	target core.SessionKey
}

func (a *App) reorderable() bool {
	if a.inventory.Peek() != inventoryHerdr || a.sidebarNav.sort != orderDefault {
		return false
	}
	conn, ok := a.client.Conn(a.selected.Peek().Source)
	if !ok {
		for _, c := range // The sidebar's herdr list is a list of panes in herdr's own order, and dragging a
		// row is a request to herdr to change that order. It is not a change this window
		// makes and remembers: herdr owns the arrangement, the terminal shows it, and a
		// client with its own copy would show one order while the terminal showed another.
		// So a drag asks the runtime to move the pane, then re-reads.
		//
		// Three things make that honest:
		//
		//   - The drop target is a *neighbour*, not an index. herdr's insert_index counts
		//     gaps, and its meaning shifts by one depending on whether the item moves up or
		//     down; naming the row the dragged one should come before has one meaning, and
		//     the runtime's own code decides what index that is.
		//   - The order is read fresh when the drag ends. A person may have moved something
		//     in their terminal since this list was drawn.
		//   - A runtime that cannot reorder gets no drag at all. A row that lifts and falls
		//     back would be a gesture that lied.
		// reorderState is the drag in flight, if any.
		// key is the row being dragged.
		// offset is where it shows: the pointer's displacement, which Draggable
		// animates back to zero once let go.
		// target is the row it would come before, as the pointer passes over rows.
		// Empty means "the end".
		// reorderable reports whether this list can be dragged at all: only the herdr
		// inventory, only when the runtime says it can reorder, and only in the runtime's
		// own order. A list sorted by name or reversed is a view, not the arrangement, and
		// dragging a row in a view would have to mean something this window cannot know.
		// No selection: any herdr connection will do, since the adapter is what
		// does the work.
		// reorderRow makes a row draggable and records where it would land.
		//
		// The row follows the pointer while it is held and springs back when let go, which
		// is what says the drag did not take effect here: the effect is in the terminal.
		// The rows it passes are marked as the target, so the drop is a place a person can
		// see before they let go.
		// Only the row being dragged carries the offset: Draggable moves what it is
		// given, and the others stay where the layout put them.
		// Where the pointer is over the list decides the neighbour: the row it is
		// nearest becomes the one the dragged row would come before.
		// The end of the drag is the frame the pointer lets go: Draggable has already
		// sprung the row back, and the request goes to the runtime.
		// Dragged reports the moves since the last frame, and the press ends in the
		// build after the pointer lets go: that build is the one with no drag left.
		// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
		// reorderNeighbour is the row a drag would put the dragged one before.
		//
		// The pointer's displacement decides: a row's pitch is the list's row height, so
		// the number of rows it has crossed is the displacement over that pitch. Crossing
		// past the last row means the end of the list, which herdr expresses as "after
		// everything" rather than "before a row".
		// Dropping above the row it came from means it goes before that row; below it
		// means after, which is the next row's place.
		// commitReorder asks the runtime to move a pane, then re-reads the list.
		//
		// The read is not a guess at what happened: herdr may refuse the move, or place it
		// somewhere slightly different from what the pointer suggested, and the list that
		// follows is the runtime's answer rather than this window's assumption.
		// The runtime has moved it; the list is what the runtime says now.
		// reorderTargetMark is the line a row shows while a drag would land above it.
		//
		// It is a rule rather than a highlight: the drop is a place between rows, and a
		// background on the row would say "into this row", which is not what happens.
		// TODO(mygo 1.0): .Background(a.pal.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// rowIndex is where a row sits among the rows a drag moves between.
		a.inventoryConnections() {
			if _, ok := c.Adapter.(adapter.Reorderer); ok {
				return true
			}
		}
		return false
	}
	_, ok = conn.Adapter.(adapter.Reorderer)
	return ok
}
func (a *App) reorderRow(row ui.Element, s core.Session, rows []view.Row, index int) {
	if !a.reorderable() {
		return
	}
	if a.reorder.offset == nil {
		a.reorder.offset = ui.NewSignal(ui.Point{})
	}
	if a.reorder.key != s.Key() {
		row.Draggable(nil, ui.DraggableOptions{})
	} else {
		row.Draggable(a.reorder.offset, ui.DraggableOptions{Axis: style.Vertical, Animation: ui.Snappy})
	}
	offset := a.reorder.offset.Peek()
	if offset == (ui.Point{}) {
		return
	}
	a.reorder.key = s.Key()
	if target, ok := a.reorderNeighbour(rows, index, offset.Y); ok {
		a.reorder.target = target
	}
	if a.reorder.offset.Peek() == (ui.Point{}) {
		a.commitReorder(s, a.reorder.target)
		a.reorder = reorderState{}
	}
}
func (a *App) reorderNeighbour(rows []view.Row, from int, offset float32) (core.SessionKey, bool) {
	pitch := float32(RowHeight + Space4)
	steps := int(offset / pitch)
	to := from + steps
	if to < 0 {
		to = 0
	}
	if to >= len(rows) {
		return core.SessionKey{}, false
	}
	if to == from {
		return core.SessionKey{}, false
	}
	if to < from {
		return rows[to].Session.Key(), true
	}
	if to+1 < len(rows) {
		return rows[to+1].Session.Key(), true
	}
	return core.SessionKey{}, false
}
func (a *App) commitReorder(s core.Session, target core.SessionKey) {
	conn, ok := a.client.Conn(s.Source)
	if !ok {
		return
	}
	reorderer, ok := conn.Adapter.(adapter.Reorderer)
	if !ok {
		return
	}
	before := target.ID
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := reorderer.Reorder(ctx, s, before)
		a.update(func() {
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			a.refresh()
		})
	}()
}
func (a *App) reorderTargetMark(s core.Session) {
	if a.reorder.key == (core.SessionKey{}) || a.reorder.target != s.Key() {
		return
	}
	ui.Box().Style(style.Width(style.Fill), style.Height(2), style.Radius(RadiusPill), style.Background(a.pal.Accent))
}
func rowIndex(rows []view.Row, key core.SessionKey) (int, bool) {
	for i, row := range rows {
		if row.Session.Key() == key {
			return i, true
		}
	}
	return 0, false
}
