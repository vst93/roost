package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

const (
	tasksDrawerDefault float32 = 380
	tasksDrawerMin     float32 = 300
	tasksDrawerMax     float32 = 760
)

// tasksDrawerWidth is the width of the desktop detail pane: the width being
// dragged, else the saved one, else the default, clamped so the list keeps
// room to breathe.
func (a *App) tasksDrawerWidth() float32 {
	w := a.tasksDrawerW
	if w <= 0 && a.settings != nil {
		if v := a.settings.Get().TasksDrawerWidth; v > 0 {
			w = v
		}
	}
	if w <= 0 {
		w = tasksDrawerDefault
	}
	return a.clampTasksDrawerWidth(w)
}

// windowWidth is the window's width while a view is being built, else zero: the
// clamp runs from callbacks too, where no frame is under the pointer.
func (a *App) windowWidth() float32 {
	if c := a.viewCtx.Load(); c != nil {
		if sz := c.Size().Peek(); sz.Width > 0 {
			return sz.Width
		}
	}
	return 0
}

func (a *App) clampTasksDrawerWidth(w float32) float32 {
	if ww := a.windowWidth(); ww > 0 {
		if max := ww*0.9 - 560; max > tasksDrawerMin && w > max {
			w = max
		}
	}
	if w < tasksDrawerMin {
		w = tasksDrawerMin
	}
	if w > tasksDrawerMax {
		w = tasksDrawerMax
	}
	return w
}

func (a *App) saveTasksDrawerWidth() {
	if a.settings == nil {
		return
	}
	w := a.tasksDrawerWidth()
	if err := a.settings.Update(func(st *store.Settings) {
		st.TasksDrawerWidth = w
	}); err != nil {
		a.toastErr(err.Error())
	}
}

// tasksDrawerHandle is the seam on the left edge of the detail pane: drag it
// to change the pane's width, double-click to return to the default. The
// width is saved when the drag ends, so reopening keeps it.
func (a *App) tasksDrawerHandle() {
	handle := ui.Box().Style(
		s.Width(6), s.NoShrink(true), s.Height(s.Fill),
		s.Cursor(s.CursorResizeColumn),
		s.Hover(s.Background(a.pal.hoverWash())),
		s.Pressed(s.Background(a.pal.pressWash())),
	).Role(ui.RoleSeparator).Label(S("tasks.drawer.resizeHandle"))
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if p.Hovered() || p.Pressed() || a.tasksDrawerDragging {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 1, H: r.H}, a.pal.Hairline, 0)
		}
	})
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks >= 2 {
				a.tasksDrawerW = tasksDrawerDefault
				a.saveTasksDrawerWidth()
				a.refresh()
				return
			}
			a.tasksDrawerDragging = true
			a.tasksDrawerStartX = ev.Window.X
			a.tasksDrawerStartW = a.tasksDrawerWidth()
		case ui.PointerMove:
			if !a.tasksDrawerDragging {
				return
			}
			next := a.tasksDrawerStartW - (ev.Window.X - a.tasksDrawerStartX)
			w := a.clampTasksDrawerWidth(next)
			if w != a.tasksDrawerW {
				a.tasksDrawerW = w
				a.refresh()
			}
		case ui.PointerRelease, ui.PointerCancel:
			if !a.tasksDrawerDragging {
				return
			}
			a.tasksDrawerDragging = false
			a.saveTasksDrawerWidth()
			a.refresh()
		}
	})
}
