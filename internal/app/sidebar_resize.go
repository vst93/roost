package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// clampSidebarWidth keeps the navigation column inside its own bounds and
// leaves the conversation enough room to stay readable. A window narrower than
// the wide layout does not use this column, so the clamp still returns a legal
// width for a later resize.
func clampSidebarWidth(width, windowWidth float32) float32 {
	maxWidth := SidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = min(maxWidth, windowWidth-MainPaneMinWidth)
	}
	if maxWidth < SidebarMinWidth {
		maxWidth = SidebarMinWidth
	}
	if width < SidebarMinWidth {
		width = SidebarMinWidth
	}
	if width > maxWidth {
		width = maxWidth
	}
	return width
}

func (a *App) sidebarWidthPeek() float32 {
	if a.sidebarWidthSig != nil {
		return a.sidebarWidthSig.Peek()
	}
	if a.sidebarWidth > 0 {
		return a.sidebarWidth
	}
	return SidebarWidth
}

func (a *App) sidebarWidthValue() float32 {
	if a.sidebarWidthSig != nil {
		return a.sidebarWidthSig.Get()
	}
	return a.sidebarWidthPeek()
}

func (a *App) setSidebarWidth(width float32) {
	a.sidebarWidth = width
	if a.sidebarWidthSig == nil {
		a.sidebarWidthSig = ui.NewSignal(width)
		return
	}
	if a.sidebarWidthSig.Peek() != width {
		a.sidebarWidthSig.Set(width)
	}
}

func (a *App) saveSidebarWidth() {
	if a.settings == nil {
		return
	}
	width := a.sidebarWidth
	if err := a.settings.Update(func(s *store.Settings) {
		s.SidebarWidth = width
	}); err != nil {
		a.toastErr(err.Error())
	}
}

// sidebarResizeHandle is the seam between the session list and the
// conversation. It is a narrow strip with a hairline, a column-resize cursor,
// and a drag that follows the pointer inside the allowed range. Left and Right
// move it from the keyboard, and a double click restores the default width.
func (a *App) sidebarResizeHandle(winW float32) {
	handle := ui.Box().Style(
		style.Position(style.Absolute),
		style.Top(0),
		style.Bottom(0),
		style.Left(func() float32 { return clampSidebarWidth(a.sidebarWidthValue(), winW) - Space4 }),
		style.Width(Space4),
		style.ZIndex(8),
		style.Cursor(style.CursorResizeColumn),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash())),
		ui.Animate(colourTransition()),
	).Role(ui.RoleSeparator).Label(S("sidebar.resizeHandle"))
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if p.Hovered() || p.Pressed() {
			p.Fill(ui.Rect{X: r.X + r.W - 1, Y: r.Y + Space12, W: 1, H: r.H - 2*Space12}, a.pal.Hairline, 0)
		}
	})
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks >= 2 {
				w, _ := windowSize(ui.Current())
				a.setSidebarWidth(clampSidebarWidth(SidebarWidth, w))
				a.saveSidebarWidth()
				a.refresh()
				return
			}
			a.sidebarResizing = true
			if a.sidebarResizeActive != nil {
				a.sidebarResizeActive.Set(true)
			}
			a.sidebarResizeStartX = ev.Window.X
			a.sidebarResizeStartW = clampSidebarWidth(a.sidebarWidthPeek(), winW)
		case ui.PointerMove:
			if !a.sidebarResizing {
				return
			}
			w, _ := windowSize(ui.Current())
			next := a.sidebarResizeStartW + (ev.Window.X - a.sidebarResizeStartX)
			a.setSidebarWidth(clampSidebarWidth(next, w))
		case ui.PointerRelease, ui.PointerCancel:
			if !a.sidebarResizing {
				return
			}
			a.sidebarResizing = false
			if a.sidebarResizeActive != nil {
				a.sidebarResizeActive.Set(false)
			}
			a.saveSidebarWidth()
			a.refresh()
		}
	})
}

// sidebarResizeGuide marks the default width while the seam is being dragged:
// a dashed vertical line at SidebarWidth and a small label naming that width.
// It takes no input and disappears as soon as the drag ends.
func (a *App) sidebarResizeGuide(winW float32, bar ui.TitleBar) {
	hidden := func() bool {
		return a.sidebarResizeActive == nil || !a.sidebarResizeActive.Get()
	}
	x := func() float32 { return clampSidebarWidth(SidebarWidth, winW) }
	line := ui.Box().Style(
		style.Position(style.Absolute),
		style.Top(0),
		style.Bottom(0),
		style.Left(x),
		style.Width(1),
		style.ZIndex(9),
	).IgnoreInput(true).Hidden(hidden)
	line.DrawOver(func(p *ui.Painter, r ui.Rect) {
		ink := a.pal.AccentText.Alpha(.65)
		for y := r.Y + Space8; y < r.Y+r.H-Space8; y += Space8 {
			h := min(Space4, r.Y+r.H-Space8-y)
			if h <= 0 {
				break
			}
			p.Fill(ui.Rect{X: r.X, Y: y, W: 1, H: h}, ink, 0)
		}
	})
	top := a.headerTop(bar) + ToolbarHeight + Space8
	label := ui.Row().Style(
		style.Position(style.Absolute),
		style.Top(top),
		style.Left(func() float32 { return x() + Space8 }),
		style.ZIndex(10),
		style.Padding(Space4, Space8),
		style.Radius(RadiusPill),
		style.Background(a.pal.Elevated),
	).IgnoreInput(true).Hidden(hidden)
	label.Children(func() {
		ui.Text(fmt.Sprintf(S("sidebar.resizeDefault"), int(SidebarWidth))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1))
	})
}
