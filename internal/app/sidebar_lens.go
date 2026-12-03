package app

import (
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func (a *App) sidebarLens(c *ui.Context, windowMaterial bool) {
	if !wide(c) {
		return
	}
	// The on-screen lens has an edge even when the window has a uniform backdrop.
	pane := ui.Box(c).Absolute().Top(Space4).Bottom(Space4).Left(Space4).Right(Space4).
		Radius(RadiusPanel).IgnoreInput(true).ZIndex(-1)
	if c.Preferences().ReduceTransparency {
		pane.Background(a.pal.Bg).Border(1, a.pal.Hairline)
		return
	}
	pane.Material(sidebarGlass{a.pal, windowMaterial})
	rim := ui.RGBA(255, 255, 255, .24)
	if a.pal.isLight() {
		rim = ui.RGBA(255, 255, 255, .94)
	}
	pane.Border(1, a.pal.Stroke).DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.Stroke(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, rim, RadiusPanel-1, 1)
	})
}

type sidebarGlass struct {
	palette        Palette
	windowMaterial bool
}

// NativeGlass implements ui.NativeGlassMaterial for system-provided lenses.
func (g sidebarGlass) NativeGlass() (ui.NativeGlassSpec, bool) {
	return ui.NativeGlassSpec{Tint: g.palette.Bg.Alpha(.48)}, g.windowMaterial
}

func (g sidebarGlass) PaintMaterial(p *ui.Painter, bounds ui.Rect, radii [4]float32) {
	if g.windowMaterial && !p.NativeGlassSupported() {
		p.FillRadii(bounds, radii, g.palette.Glass)
		return
	}
	glass.Glass{Native: g.windowMaterial, Clarity: .84, Tint: g.palette.Bg.Alpha(.48)}.PaintMaterial(p, bounds, radii)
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
	list := ui.List(c.Key("session-sidebar"), &a.sidebarList, len(items)).Grow(1)
	indicator := ui.Local(list, "selection-indicator", func() selectionIndicator { return selectionIndicator{} })
	list.Rows(func(r ui.ListRow) {
		a.sidebarRow(c, r, items, &target)
	}).Draw(func(p *ui.Painter, viewport ui.Rect) {
		visible := target.H > 0 && target.Y+target.H > viewport.Y && target.Y < viewport.Y+viewport.H
		y := indicator.update(c.Now(), a.selected, target.Y, visible, c.Preferences().ReduceMotion || c.Instant())
		if visible {
			p.Clip(viewport, 0, func() {
				p.Fill(ui.Rect{X: target.X, Y: y, W: target.W, H: target.H}, a.pal.Selected, RadiusControl)
			})
			if y != target.Y {
				c.AnimationFrame()
			}
		}
	}).Children(func() {
		if len(a.client.Sessions()) > 0 {
			a.filterNoMatchNotice(c)
		} else {
			a.sidebarEmpty(c)
		}
	})
}
