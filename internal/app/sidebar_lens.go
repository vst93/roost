package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"time"
)

const paneInset = Space4

func (a *App) paneLens() {
	c := ui.Current()
	pane := ui.Box().Style(s.Position(s.Absolute), s.Top(paneInset), s.Bottom(paneInset), s.Left(paneInset), s.Right(paneInset), s.Radius(RadiusPanel), s.ZIndex(-1)).IgnoreInput(true)
	if ui.Untrack(c.Preferences).ReduceTransparency {
		pane.Style(s.Background(a.pal.Bg), s.BorderWidth(1), s.BorderColor(a.pal.Hairline))
		return
	}
	rim := s.RGBA(255, 255, 255, .14)
	if a.pal.isLight() {
		rim = s.RGBA(255, 255, 255, .78)
	}
	top, bottom := a.pal.lensTint()
	pane.Style(ui.GradientFill(ui.LinearGradient{From: top, To: bottom, Angle: 155}), s.BorderWidth(1), s.BorderColor(a.pal.Stroke)).DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.Border(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, rim, 1, RadiusPanel-1)
	})
}

type selectionIndicator struct {
	key     core.SessionKey
	baseY   float32
	offset  float32
	start   time.Time
	visible bool
}

func (m *selectionIndicator) update(now time.Time, key core.SessionKey, y float32, visible, reduce bool) float32 {
	if !visible {
		*m = selectionIndicator{}
		return y
	}
	if !m.visible || reduce {
		*m = selectionIndicator{key: key, baseY: y, visible: true}
		return y
	}
	const duration = 220 * time.Millisecond
	progress := min(1, float32(now.Sub(m.start))/float32(duration))
	remaining := 1 - progress
	delta := m.offset * remaining * remaining * remaining
	if m.key != key {
		m.offset = m.baseY + delta - y
		m.start = now
		m.key = key
		delta = m.offset
	}
	m.baseY = y
	return y + delta
}
func (a *App) sessionInventory(items []sidebarItem) { // paneLens is a translucent tint and a lit rim over the shared solid canvas.
	// The canvas is uniform, so a costly full-height backdrop blur would look the same.
	// update keeps the indicator relative to its target as the list scrolls. A
	// fresh selection starts from the current animated position.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})

	var target ui.Rect
	// The list asks a row for its content only when the row is made or its
	// item changes, so a row's own reads are once per build by design.
	// A row's content is made once, as the list mounts it, so the row's own
	// reads are not bound to anything: ui.Untrack says so.
	list := ui.List(a.sidebarFeed, sidebarItemKey, func(it sidebarItem, r ui.ListRow) {
		ui.Untrack(func() struct{} {
			a.sidebarRow(it, r.Index(), &target)
			return struct{}{}
		})
	})
	list.KeepOffset(true)
	a.sidebarList = list
	list.Key("session-sidebar").Style(s.Grow(1)).Label(S("tab.sessions")).ScrollbarInsets(s.Pad(0, Space4, 0, 0))
	indicator := newLocal(func() selectionIndicator {
		return selectionIndicator{}
	})
	list.Draw(func(p *ui.Painter, viewport ui.Rect) {
		visible := target.H > 0 && target.Y+target.H > viewport.Y && target.Y < viewport.Y+viewport.H
		y := indicator.update(p.Now(), a.selected.Peek(), target.Y, visible, p.Preferences().ReduceMotion)
		if visible {
			p.Clip(viewport, 0, func() {
				p.Fill(ui.Rect{X: target.X, Y: y, W: target.W, H: target.H}, a.pal.Selected, RadiusControl)
			})
			if y != target.Y {
				p.AnimationFrameRate(60)
			}
		}
	})
	// The empty state is a sibling of the list, not one of its children: a
	// virtual list mounts its own rows, and a binding inside it would not run
	// again as the state it shows changes.
	ui.Dynamic(func() {
		a.rev.Get()
		if a.sidebarFilterStatus().listed > 0 {
			a.filterNoMatchNotice()
		} else if a.inventory.Get() == inventoryHerdr {
			a.workspaceEmpty()
		} else if a.inventory.Get() == inventoryHistory {
			ui.Column().Style(s.Padding(Space16), s.Gap(Space8)).Children(func() {
				ui.Text(S("history.empty")).Style(s.FontSize(FontBodySm), s.TextColor(a.pal.Text2))
				a.button(S("state.openSettings")).OnClick(func() {
					a.openSettings()
				})
			})
		} else if len(a.client.Sessions()) > 0 {
			ui.Text(S("sidebar.noSessionsInInventory")).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.Padding(Space16))
		} else {
			a.sidebarEmpty()
		}
	})
}
