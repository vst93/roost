package app

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

type inventoryKind int

const (
	inventoryHermes inventoryKind = iota
	inventoryHerdr
	inventoryHistory
	inventoryCount
)

func inventoryOf(kind core.SourceKind) inventoryKind {
	switch kind {
	case core.KindHerdrTUI, core.KindHerdrCore:
		return inventoryHerdr
	case core.KindCodex, core.KindClaude:
		return inventoryHistory
	default:
		return inventoryHermes
	}
}

func (a *App) sessionInventoryKind(s core.Session) inventoryKind {
	if c, ok := a.client.Conn(s.Source); ok {
		return inventoryOf(c.Source.Kind)
	}
	if s.Runtime == "tui" || s.Runtime == "core" {
		return inventoryHerdr
	}
	return inventoryOf(a.sourceOf(s.Source).Kind)
}

func (a *App) inventoryChoices() []inventoryKind {
	choices := []inventoryKind{inventoryHermes, inventoryHerdr}
	for _, c := range a.client.Conns() {
		if inventoryOf(c.Source.Kind) == inventoryHistory {
			return append(choices, inventoryHistory)
		}
	}
	return choices
}

func (a *App) setInventory(kind inventoryKind) {
	if kind == a.inventory {
		return
	}
	a.sidebarNav.panel, a.sidebarNav.refocusFilters = false, false
	a.inventoryFilters[a.inventory] = a.sidebarNav
	a.inventory, a.sidebarNav = kind, a.inventoryFilters[kind]
	a.resolveWorkspaceSource()
	a.sidebarList.ScrollTo(0, ui.Start)
	a.autoSelect = false
	a.refresh()
}

func (a *App) selectSessionInventory(s core.Session) {
	a.setInventory(a.sessionInventoryKind(s))
	if a.inventory == inventoryHerdr && a.sidebarNav.source != s.Source {
		a.sidebarNav.source = s.Source
		a.sidebarList.ScrollTo(0, ui.Start)
	}
}

// herdr shows one connection's workspace tree at a time.
func (a *App) resolveWorkspaceSource() {
	if a.inventory != inventoryHerdr {
		return
	}
	conns := a.inventoryConnections()
	for _, conn := range conns {
		if conn.Source.ID == a.sidebarNav.source {
			return
		}
	}
	a.sidebarNav.source = ""
	if len(conns) > 0 {
		a.sidebarNav.source = conns[0].Source.ID
	}
}

func (a *App) cycleInventory() {
	choices := a.inventoryChoices()
	a.setInventory(choices[(slices.Index(choices, a.inventory)+1)%len(choices)])
}

func (a *App) segment(c *ui.Context, label string, active bool) ui.Element {
	b := ui.ButtonBase(c).Label(label).AccessSelected(active).Height(a.actionSize()).Radius(RadiusPill)
	ink := a.pal.Text2
	if active {
		b.Background(a.pal.Selected)
		ink = a.pal.AccentText
	} else if b.Hovered() || b.Pressed() {
		b.Background(a.pal.Hover)
	}
	return b.Children(func() { ui.Text(c, label).FontSize(FontBodySm).Bold().TextColor(ink).MaxLines(1) })
}

func (a *App) paneSelector(c *ui.Context) {
	ui.Row(c).Shrink(0).Gap(Space4).Padding(Space4).Radius(RadiusPill).Material(a.pal.chrome()).Children(func() {
		showing := a.originalTerminalVisible()
		if a.segment(c.Key("chat-pane"), S("tab.chat"), !showing).Padding(0, Space8).Clicked() && showing {
			a.closeTerminal()
		}
		if a.segment(c.Key("terminal-pane"), S("tab.terminal"), showing).Padding(0, Space8).Clicked() && !showing {
			a.openTerminal()
		}
	})
}

func (a *App) inventorySelector(c *ui.Context) {
	ui.Row(c).Grow(1).MinWidth(0).Gap(Space4).Children(func() {
		labels := []string{"Hermes", "herdr", S("sidebar.history")}
		for _, kind := range a.inventoryChoices() {
			if a.segment(c.Key(kind), labels[kind], kind == a.inventory).Grow(1).Basis(0).Clicked() {
				a.setInventory(kind)
			}
		}
	})
}

func (a *App) inventoryConnections() []*client.Conn {
	return slices.DeleteFunc(a.client.Conns(), func(c *client.Conn) bool {
		return inventoryOf(c.Source.Kind) != a.inventory
	})
}

func (a *App) inventoryGroups(groups []view.Group) []view.Group {
	for i := range groups {
		groups[i].Rows = slices.DeleteFunc(groups[i].Rows, func(row view.Row) bool {
			return a.sessionInventoryKind(row.Session) != a.inventory ||
				a.inventory == inventoryHerdr && a.sidebarNav.source != "" && row.Session.Source != a.sidebarNav.source
		})
	}
	return groups
}

type workspaceKey struct {
	source core.SourceID
	id     string
}

func (a *App) workspaceItems(groups []view.Group) []sidebarItem {
	byWorkspace := map[workspaceKey][]view.Row{}
	for _, group := range groups {
		for _, row := range group.Rows {
			s := row.Session
			key := workspaceKey{s.Source, s.Workspace}
			byWorkspace[key] = append(byWorkspace[key], row)
		}
	}
	keys := make([]workspaceKey, 0, len(byWorkspace))
	for key := range byWorkspace {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(x, y workspaceKey) int {
		if order := cmp.Compare(x.source, y.source); order != 0 {
			return order
		}
		return cmp.Or(cmp.Compare(byWorkspace[x][0].Session.WorkspaceOrder, byWorkspace[y][0].Session.WorkspaceOrder), cmp.Compare(x.id, y.id))
	})
	var out []sidebarItem
	for _, key := range keys {
		rows := byWorkspace[key]
		label := rows[0].Session.WorkspaceLabel
		if label == "" {
			label = key.id
		}
		if label == "" {
			label = a.sourceName(key.source)
		}
		slices.SortStableFunc(rows, func(x, y view.Row) int {
			return cmp.Or(cmp.Compare(x.Session.TabOrder, y.Session.TabOrder), cmp.Compare(x.Session.Tab, y.Session.Tab))
		})
		out = append(out, sidebarItem{header: true, workspace: key, group: view.Group{Title: label, Rows: rows}})
		if !a.collapsedWorkspaces[key] {
			for _, row := range rows {
				out = append(out, sidebarItem{row: row})
			}
		}
	}
	return out
}

func (a *App) workspaceEmpty(c *ui.Context) {
	conns := a.inventoryConnections()
	message := "sidebar.noPanes"
	if len(conns) == 0 {
		message = "sidebar.connectHerdr"
	}
	ui.Column(c).Padding(Space16).Gap(Space8).Children(func() {
		ui.Text(c, S(message)).FontSize(FontBodySm).TextColor(a.pal.Text2)
		if len(conns) == 0 && a.button(c, S("state.openSettings")).Clicked() {
			a.openSettings()
		}
	})
}
