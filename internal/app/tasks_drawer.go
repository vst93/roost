package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

const (
	tasksDrawerMin      float32 = 320
	tasksDrawerMax      float32 = 760 // fallback when the window size is unknown
	tasksDrawerListMin  float32 = 320
	tasksDrawerMaxRatio float32 = 0.8
)

// tasksDrawerDefaultWidth is half the tasks page: the detail is a peer of the
// list, not a narrow sidebar beside it.
func (a *App) tasksDrawerDefaultWidth() float32 {
	if ww := a.windowWidth(); ww > 0 {
		return tasksWindowWidth(ww) * 0.5
	}
	return 520
}

// tasksDrawerWidth is the width of the desktop detail drawer: the width being
// dragged, else the saved one, else half the tasks page, clamped so the list
// keeps room to breathe and the drawer stops at 80% of the tasks page.
func (a *App) tasksDrawerWidth() float32 {
	w := a.tasksDrawerW
	if w <= 0 && a.settings != nil {
		if v := a.settings.Get().TasksDrawerWidth; v > 0 {
			w = v
		}
	}
	if w <= 0 {
		w = a.tasksDrawerDefaultWidth()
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
		pw := tasksWindowWidth(ww)
		if pw < tasksDrawerMin+tasksDrawerListMin {
			return pw
		}
		if maxW := pw * tasksDrawerMaxRatio; w > maxW {
			w = maxW
		}
	} else if w > tasksDrawerMax {
		w = tasksDrawerMax
	}
	if w < tasksDrawerMin {
		w = tasksDrawerMin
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

// tasksDrawerWidthNow is the width the drawer's style functions follow: it
// reads the signal, so a drag moves the drawer without rebuilding the element
// under the pointer (a rebuild would drop the pointer's capture).
func (a *App) tasksDrawerWidthNow() float32 {
	return a.tasksDrawerSig.Get()
}

// setTasksDrawerWidth records a new width during a drag and wakes the layout.
func (a *App) setTasksDrawerWidth(w float32) {
	a.tasksDrawerW = w
	if a.tasksDrawerSig == nil {
		a.tasksDrawerSig = ui.NewSignal(w)
	} else if a.tasksDrawerSig.Peek() != w {
		a.tasksDrawerSig.Set(w)
	}
}

// tasksDrawerHandle is the seam on the left edge of the detail drawer: drag it
// left to widen the drawer, right to narrow it, double-click to return to half
// the page. The width is saved when the drag ends, so reopening keeps it.
func (a *App) tasksDrawerHandle() {
	handle := ui.Box().Style(
		s.Width(6), s.NoShrink(true), s.Height(s.Fill),
		s.Cursor(s.CursorResizeColumn),
		s.Hover(s.Background(a.pal.hoverWash())),
		s.Pressed(s.Background(a.pal.pressWash())),
	).Role(ui.RoleSeparator).Label(S("tasks.drawer.resizeHandle"))
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if p.Hovered() || p.Pressed() || a.tasksDrawerDragging {
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + Space12, W: 1, H: r.H - 2*Space12}, a.pal.Hairline, 0)
		}
	})
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks >= 2 {
				a.setTasksDrawerWidth(a.clampTasksDrawerWidth(a.tasksDrawerDefaultWidth()))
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
			// Dragging left widens the drawer, dragging right narrows it.
			next := a.tasksDrawerStartW - (ev.Window.X - a.tasksDrawerStartX)
			w := a.clampTasksDrawerWidth(next)
			if w != a.tasksDrawerW {
				a.setTasksDrawerWidth(w)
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
