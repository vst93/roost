package app

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

const paneInset = Space4

// paneLens is a translucent tint and a lit rim over the shared solid canvas.
// The canvas is uniform, so a costly full-height backdrop blur would look the same.
func (a *App) paneLens(c *ui.Context) {
	pane := ui.Box(c).Absolute().Top(paneInset).Bottom(paneInset).Left(paneInset).Right(paneInset).
		Radius(RadiusPanel).IgnoreInput(true).ZIndex(-1)
	if c.Preferences().ReduceTransparency {
		pane.Background(a.pal.Bg).Border(1, a.pal.Hairline)
		return
	}
	rim := ui.RGBA(255, 255, 255, .14)
	if a.pal.isLight() {
		rim = ui.RGBA(255, 255, 255, .78)
	}
	top, bottom := a.pal.lensTint()
	pane.Gradient(top, bottom, 155).
		Border(1, a.pal.Stroke).DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.Stroke(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, rim, RadiusPanel-1, 1)
	})
}

type selectionIndicator struct {
	key     core.SessionKey
	baseY   float32
	offset  float32
	start   time.Time
	visible bool
}

// update keeps the indicator relative to its target as the list scrolls. A
// fresh selection starts from the current animated position.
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

func (a *App) sessionInventory(c *ui.Context, items []sidebarItem) {
	var target ui.Rect
	list := ui.List(c.Key("session-sidebar"), &a.sidebarList, len(items)).Grow(1).Label(S("tab.sessions")).
		ScrollbarInsets(0, Space4, 0, 0)
	indicator := ui.Local(list, "selection-indicator", func() selectionIndicator { return selectionIndicator{} })
	list.Rows(func(r ui.ListRow) {
		a.sidebarRow(c, r, items, &target)
	}).Draw(func(p *ui.Painter, viewport ui.Rect) {
		visible := target.H > 0 && target.Y+target.H > viewport.Y && target.Y < viewport.Y+viewport.H
		y := indicator.update(p.Now(), a.selected, target.Y, visible, p.Preferences().ReduceMotion)
		if visible {
			p.Clip(viewport, 0, func() {
				p.Fill(ui.Rect{X: target.X, Y: y, W: target.W, H: target.H}, a.pal.Selected, RadiusControl)
			})
			if y != target.Y {
				p.AnimationFrameRate(60)
			}
		}
	}).Children(func() {
		if a.sidebarFilterStatus().listed > 0 {
			a.filterNoMatchNotice(c)
		} else if a.inventory == inventoryHerdr {
			a.workspaceEmpty(c)
		} else if a.inventory == inventoryHistory {
			ui.Column(c).Padding(Space16).Gap(Space8).Children(func() {
				ui.Text(c, S("history.empty")).FontSize(FontBodySm).TextColor(a.pal.Text2).Wrap()
				if a.button(c, S("state.openSettings")).Clicked() {
					a.openSettings()
				}
			})
		} else if len(a.client.Sessions()) > 0 {
			ui.Text(c, S("sidebar.noSessionsInInventory")).FontSize(12).TextColor(a.pal.Text2).Padding(Space16)
		} else {
			a.sidebarEmpty(c)
		}
	})
}
