package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// taskMoveAllowed reports whether the board and list accept dropping a ticket
// from one stage onto another. The server still decides; refusing early lets
// the palette say why instead of posting a request that bounces.
func taskMoveAllowed(from, to tasks.State) bool {
	if from == to || to == "" {
		return false
	}
	switch from {
	case tasks.StateBacklog:
		return to == tasks.StateQueued || to == tasks.StateCanceled
	case tasks.StateQueued:
		return to == tasks.StateBacklog || to == tasks.StateCanceled
	case tasks.StateRunning, tasks.StateIntegrating:
		return to == tasks.StateCanceled
	case tasks.StateReview, tasks.StateBlocked:
		return to == tasks.StateDone || to == tasks.StateQueued || to == tasks.StateBacklog
	case tasks.StateDone:
		return to == tasks.StateReview
	}
	return false
}

// noteTaskDropSlot records the rectangle of one drop target as it is painted,
// so a drag can ask which stage sits under the pointer.
func (a *App) noteTaskDropSlot(st tasks.State, r ui.Rect) {
	if a.taskDropRect == nil {
		a.taskDropRect = map[tasks.State]ui.Rect{}
	}
	a.taskDropRect[st] = r
}

// taskDropTargetAt returns the stage whose drop rectangle holds the point.
func (a *App) taskDropTargetAt(x, y float32) tasks.State {
	for st, r := range a.taskDropRect {
		if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return st
		}
	}
	return ""
}

// taskDragPointer is the drag gesture on a card: press, move past a small
// slop, then release over another stage to move the ticket there.
func (a *App) taskDragPointer(t *tasksOverview, tk tasks.Task) func(ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if a.phone() {
			// A finger drag on a card fights the list's scroll; phones move
			// tickets from the card menu instead.
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			a.taskDragID = tk.ID
			a.taskDragFrom = tk.State
			a.taskDragStartX = ev.Window.X
			a.taskDragStartY = ev.Window.Y
			a.taskDragActive = false
			a.taskDragTarget = ""
		case ui.PointerMove:
			if a.taskDragID != tk.ID {
				return
			}
			if !a.taskDragActive {
				if abs32(ev.Window.X-a.taskDragStartX) < 8 && abs32(ev.Window.Y-a.taskDragStartY) < 8 {
					return
				}
				a.taskDragActive = true
				a.taskDragHint = ""
			}
			target := a.taskDropTargetAt(ev.Window.X, ev.Window.Y)
			if target != a.taskDragTarget {
				a.taskDragTarget = target
				a.refresh()
			}
		case ui.PointerRelease, ui.PointerCancel:
			if a.taskDragID != tk.ID {
				return
			}
			id, from, active, target := a.taskDragID, a.taskDragFrom, a.taskDragActive, a.taskDragTarget
			a.taskDragID = ""
			a.taskDragActive = false
			a.taskDragTarget = ""
			if !active {
				return
			}
			a.refresh()
			if target == "" || target == from {
				return
			}
			if !taskMoveAllowed(from, target) {
				a.showTaskDragHint(S("tasks.drag.blocked"))
				return
			}
			a.runTaskMove(id, string(target))
		}
	}
}

// showTaskDragHint flashes a one-line hint for a moment, then clears it.
func (a *App) showTaskDragHint(msg string) {
	a.taskDragHint = msg
	a.taskDragHintSeq++
	seq := a.taskDragHintSeq
	time.AfterFunc(1600*time.Millisecond, func() {
		a.updateQuiet(func() {
			if a.taskDragHintSeq == seq {
				a.taskDragHint = ""
				a.refresh()
			}
		})
	})
	a.refresh()
}

// taskDropBackground is the wash a stage shows while a dragged card hangs over
// it: the accent when the drop would be accepted, a soft danger when not.
func (a *App) taskDropBackground(st tasks.State) (style.Color, bool) {
	if !a.taskDragActive || a.taskDragTarget != st {
		return style.Color{}, false
	}
	if taskMoveAllowed(a.taskDragFrom, st) {
		return a.pal.AccentTint, true
	}
	return a.pal.Danger.Alpha(.14), true
}
