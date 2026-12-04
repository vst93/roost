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
	conns := a.locationConnections()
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
		b.Material(a.pal.controlGlassPressed())
		ink = a.pal.AccentText
	} else if b.Hovered() || b.Pressed() {
		b.Material(a.pal.controlGlassHover())
	} else {
		b.Material(a.pal.controlGlass())
	}
	return b.AlignItems(ui.Center).Justify(ui.Center).Children(func() { ui.Text(c, label).FontSize(FontBodySm).Bold().TextColor(ink).MaxLines(1) })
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
	ui.Row(c).Grow(1).MinWidth(0).Gap(Space4).Padding(Space4).Radius(RadiusPill).
		Material(a.pal.chrome()).Children(func() {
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

func locationMatches(location int, section settingsSection) bool {
	return location == locationAll || (location == locationRemote) == (section == settingsRemote)
}

func (a *App) locationConnections() []*client.Conn {
	settings := a.settings.Get()
	return slices.DeleteFunc(a.inventoryConnections(), func(c *client.Conn) bool {
		return !locationMatches(a.sidebarNav.location, sourceSection(settings, c.Source))
	})
}

type workspaceKey struct {
	source core.SourceID
	id     string
	mode   int
}

func runtimePaneLess(x, y core.Session) bool {
	return cmp.Or(cmp.Compare(x.WorkspaceOrder, y.WorkspaceOrder), cmp.Compare(x.TabOrder, y.TabOrder),
		cmp.Compare(x.PaneOrder, y.PaneOrder), cmp.Compare(x.ID, y.ID)) < 0
}

func inventoryRows(rows []view.Row) []sidebarItem {
	out := make([]sidebarItem, len(rows))
	for i, row := range rows {
		out[i].row = row
	}
	return out
}

func (a *App) paneSections(s core.Session) [3]workspaceKey {
	kind := "sidebar.sessionsTitle"
	if s.TerminalOnly {
		kind = "tab.terminal"
	}
	status := core.BucketOf(s.Status).Title()
	if s.Status == core.StatusUnknown {
		status = "sidebar.unknown"
	} else if core.BucketOf(s.Status) == core.BucketDone {
		status = "sidebar.quiet"
	}
	return [3]workspaceKey{
		{s.Source, s.Workspace, groupWorkspace},
		{s.Source, kind, groupPaneType},
		{s.Source, status, groupStatus},
	}
}

func (a *App) workspaceItems(rows []view.Row) []sidebarItem {
	mode := a.sidebarNav.grouping
	if mode == groupNone {
		return inventoryRows(rows)
	}
	var keys []workspaceKey
	groups := map[workspaceKey][]view.Row{}
	for _, row := range rows {
		key := a.paneSections(row.Session)[mode-1]
		if groups[key] == nil {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], row)
	}
	if mode == groupWorkspace {
		slices.SortStableFunc(keys, func(x, y workspaceKey) int {
			return cmp.Compare(groups[x][0].Session.WorkspaceOrder, groups[y][0].Session.WorkspaceOrder)
		})
	}
	var out []sidebarItem
	for _, key := range keys {
		var label string
		if mode == groupWorkspace {
			label = groups[key][0].Session.WorkspaceLabel
			if label == "" {
				label = a.sourceName(key.source)
			}
		} else {
			label = S(key.id)
		}
		out = append(out, sidebarItem{header: true, workspace: key, group: view.Group{Title: label, Rows: groups[key]}})
		if !a.collapsedWorkspaces[key] {
			out = append(out, inventoryRows(groups[key])...)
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
