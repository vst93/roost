package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// sidebarSnapDistance is how close to the default width the seam must be
// dragged before it snaps. The guide line sits at the default width, so this is
// the magnetic band around it: close enough to catch a near miss, narrow enough
// that leaving it takes one deliberate move.
const sidebarSnapDistance float32 = 8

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

// snapSidebarWidth snaps a dragged width to the default when it lands within
// sidebarSnapDistance of the guide, so returning to the default is a gesture
// rather than pixel-hunting. The snap target is the same clamped width the
// guide is drawn at, which keeps the two agreeing at every window size.
func snapSidebarWidth(width, windowWidth float32) float32 {
	width = clampSidebarWidth(width, windowWidth)
	defaultWidth := clampSidebarWidth(SidebarWidth, windowWidth)
	if abs32(width-defaultWidth) <= sidebarSnapDistance {
		return defaultWidth
	}
	return width
}

// sidebarResizeSnapped reports whether the seam is currently caught on the
// default guide. The flag is set by the drag, so the guide repaints when the
// magnet engages or lets go rather than only when the width moves.
func (a *App) sidebarResizeSnapped() bool {
	return a.sidebarResizing && a.sidebarResizeSnap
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
			a.sidebarResizeSnap = abs32(a.sidebarResizeStartW-clampSidebarWidth(SidebarWidth, winW)) < 0.5
		case ui.PointerMove:
			if !a.sidebarResizing {
				return
			}
			w, _ := windowSize(ui.Current())
			next := a.sidebarResizeStartW + (ev.Window.X - a.sidebarResizeStartX)
			snapped := snapSidebarWidth(next, w)
			if was := a.sidebarResizeSnap; was != (abs32(snapped-clampSidebarWidth(SidebarWidth, w)) < 0.5) {
				a.sidebarResizeSnap = !was
				a.refresh()
			}
			a.setSidebarWidth(snapped)
		case ui.PointerRelease, ui.PointerCancel:
			if !a.sidebarResizing {
				return
			}
			a.sidebarResizing = false
			a.sidebarResizeSnap = false
			if a.sidebarResizeActive != nil {
				a.sidebarResizeActive.Set(false)
			}
			a.saveSidebarWidth()
			a.refresh()
		}
	})
}

// sidebarResizeGuide marks the default width while the seam is being dragged:
// a dashed vertical guide at SidebarWidth and a small label naming that width.
// The dashes are wide enough to read as a guide rather than a seam of their
// own. When the drag snaps onto it the dashes thicken and brighten and the
// label fills with the accent, so the magnet has a visible catch without the
// guide turning into a solid wall. It takes no input and disappears as soon as
// the drag ends.
func (a *App) sidebarResizeGuide(winW float32, bar ui.TitleBar) {
	hidden := func() bool {
		return a.sidebarResizeActive == nil || !a.sidebarResizeActive.Get()
	}
	x := func() float32 { return clampSidebarWidth(SidebarWidth, winW) }
	line := ui.Box().Key("sidebar-resize-guide").Style(
		style.Position(style.Absolute),
		style.Top(0),
		style.Bottom(0),
		style.Left(x),
		style.Width(2),
		style.ZIndex(9),
	).IgnoreInput(true).Hidden(hidden)
	line.DrawOver(func(p *ui.Painter, r ui.Rect) {
		top, bottom := r.Y+Space8, r.Y+r.H-Space8
		if bottom <= top {
			return
		}
		// Dashes of 8 with an 8-point gap read as a guide at 1px, where the
		// old 4/4 rhythm blurred into a solid rule. Snapping keeps the dashed
		// shape and only thickens and brightens it, so the catch is felt
		// without the line turning into a wall.
		width, dash, gap := float32(1), Space8, Space8
		ink := a.pal.AccentText.Alpha(.5)
		if a.sidebarResizeSnapped() {
			width, dash, gap = 2, Space8, Space8
			ink = a.pal.AccentText
		}
		for y := top; y < bottom; y += dash + gap {
			h := min(dash, bottom-y)
			if h <= 0 {
				break
			}
			p.Fill(ui.Rect{X: r.X, Y: y, W: width, H: h}, ink, width/2)
		}
	})
	top := a.headerTop(bar) + ToolbarHeight + Space8
	label := ui.Row().Key("sidebar-resize-guide-label").Style(
		style.Position(style.Absolute),
		style.Top(top),
		style.Left(func() float32 { return x() + Space8 }),
		style.ZIndex(10),
		style.Padding(Space4, Space8),
		style.Radius(RadiusPill),
		style.Background(func() style.Color {
			a.rev.Get()
			if a.sidebarResizeSnapped() {
				return a.pal.AccentText
			}
			return a.pal.Elevated
		}),
	).IgnoreInput(true).Hidden(hidden)
	label.Children(func() {
		ui.Text(fmt.Sprintf(S("sidebar.resizeDefault"), int(SidebarWidth))).Style(style.FontSize(FontLabel), style.TextColor(func() style.Color {
			a.rev.Get()
			if a.sidebarResizeSnapped() {
				return a.pal.OnAccent
			}
			return a.pal.Text2
		}), style.MaxLines(1))
	})
}
