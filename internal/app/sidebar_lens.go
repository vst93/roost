package app

import (
	"fmt"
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
	remaining := func() float32 {
		r := 1 - min(1, float32(now.Sub(m.start))/float32(duration))
		return r * r * r
	}
	// The place the fill has reached, and a new target to reach: the slide
	// starts from where it is now, not from where the last one began. A row
	// reports its place as it paints, so a target can arrive a frame after
	// the choice that moved it.
	if m.key != key {
		current := m.baseY + m.offset*remaining()
		m.offset = current - y
		m.start = now
		m.key = key
	}
	m.baseY = y
	return y + m.offset*remaining()
}

// The highlight paints before the rows. Read the mounted element's current
// bounds, not the previous frame's paint rectangle.
func (a *App) trackSidebarRow(key core.SessionKey, row ui.Element) {
	if a.sidebarRows == nil {
		a.sidebarRows = make(map[core.SessionKey]ui.Element)
	}
	a.sidebarRows[key] = row
	ui.OnCleanup(func() {
		if a.sidebarRows[key] == row {
			delete(a.sidebarRows, key)
		}
	})
}

func (a *App) sessionInventory() {
	// The explanation for a chosen conversation the conditions hide goes
	// above the list, not in it: it is a sentence, not a row to be chosen,
	// and a row of a virtual list is a thing assistive technology focuses.
	ui.Dynamic(func() {
		a.rev.Get()
		status := a.sidebarFilterStatus()
		if a.sidebarFiltersActive() && status.currentExcluded && status.matched > 0 {
			a.filteredCurrentNotice()
		}
	})
	// The list asks a row for its content only when the row is made or its
	// item changes, so a row's own reads are once per build by design.
	// A row's content is made once, as the list mounts it, so the row's own
	// reads are not bound to anything: ui.Untrack says so.
	list := ui.List(a.sidebarFeed, sidebarItemKey, func(it sidebarItem, r ui.ListRow) {
		ui.Untrack(func() struct{} {
			a.sidebarRow(it, r.Index())
			return struct{}{}
		})
	})
	list.KeepOffset(true)
	a.sidebarList = list
	list.Key("session-sidebar").Style(s.Grow(1)).Label(S("tab.sessions")).ScrollbarInsets(s.Pad(0, Space4, 0, 0))
	if a.phone() {
		// Pulling the list past its top refreshes the sources: a phone has no
		// hover menu and no keyboard, so this is its refresh gesture.
		list.PullToRefresh(a.refreshing, func() {
			a.refreshAllSources()
		})
	}
	// The page is rebuilt when the selected session changes; restore the row
	// that was at the top so choosing an item in a long history list does not
	// throw the list back to its first row.
	if anchor := a.sidebarScrollAnchor; anchor != "" {
		for i, it := range a.sidebarFeed.Peek() {
			if sidebarItemKey(it) == anchor {
				list.ScrollTo(i, s.Start)
				break
			}
		}
	}
	list.Draw(func(p *ui.Painter, viewport ui.Rect) {
		if first, _ := list.Visible(); first >= 0 {
			if items := a.sidebarFeed.Peek(); first < len(items) {
				a.sidebarScrollAnchor = sidebarItemKey(items[first])
			}
		}
		if a.phone() {
			// The selected phone row paints its own fill with its content, so
			// the list does not need an overlay highlight that would stay put
			// during overscroll.
			return
		}
		target := a.sidebarRows[a.selected.Peek()].Bounds()
		visible := a.hasSel.Peek() && target.H > 0 && target.Y+target.H > viewport.Y && target.Y < viewport.Y+viewport.H
		y := a.sidebarIndicator.update(p.Now(), a.selected.Peek(), target.Y, visible, p.Preferences().ReduceMotion)
		if visible {
			radius := RadiusControl
			if a.phone() {
				radius = RadiusCard
			}
			p.Clip(viewport, 0, func() {
				p.Fill(ui.Rect{X: target.X, Y: y, W: target.W, H: target.H}, a.pal.Selected, radius)
			})
			if y != target.Y {
				p.AnimationFrameRate(60)
			}
		}
	})
	// The empty state is a sibling of the list, not one of its children: a
	// virtual list mounts its own rows, and a binding inside it would not run
	// again as the state it shows changes. It is the state of a list with no
	// rows left to draw, so it asks that question of the rows as they are now.
	ui.DynamicOn(func() string {
		a.rev.Get()
		if len(a.sidebarFeed.Get()) > 0 {
			return "list"
		}
		if a.sidebarFilterStatus().listed > 0 {
			return "filtered"
		}
		switch a.inventory.Peek() {
		case inventoryHerdr:
			return fmt.Sprintf("herdr/%t", len(a.inventoryConnections()) == 0)
		case inventoryHistory:
			return "history"
		}
		if len(a.client.Sessions()) > 0 {
			return "noinventory"
		}
		spec, ok := a.emptySpec()
		return fmt.Sprintf("empty/%t/%s/%s/%t/%s/%t", ok, spec.title, spec.body, spec.spinner, spec.mark, spec.actions != nil)
	}, func(key string) {
		if key == "list" {
			return
		}
		if a.sidebarFilterStatus().listed > 0 {
			a.filterNoMatchNotice()
		} else if a.inventory.Peek() == inventoryHerdr {
			a.workspaceEmpty()
		} else if a.inventory.Peek() == inventoryHistory {
			ui.Column().Style(s.Padding(Space16), s.Gap(Space8)).Children(func() {
				host := a.selectedHistoryHostOption(a.historyHosts())
				msg := S("history.empty")
				if !host.Local {
					msg = S("history.emptyRemote")
				}
				ui.Text(msg).Style(s.FontSize(FontBodySm), s.TextColor(a.pal.Text2))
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
