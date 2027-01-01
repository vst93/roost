package app

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"slices"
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
	case core.KindCodex, core.KindClaude, core.KindPi, core.KindDSH, core.KindHistory:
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
	if s.ReadOnly {
		if _, ok := history.AgentKind(s.Agent); ok {
			return inventoryHistory
		}
	}
	return inventoryOf(a.sourceOf(s.Source).Kind)
}
func (a *App) inventoryChoices() []inventoryKind { // herdr shows one connection's workspace tree at a time.
	if a.settings == nil {
		return defaultInventoryOrder()
	}
	order, hidden := inventorySettingsFrom(a.settings.Get())
	out := make([]inventoryKind, 0, len(order))
	for _, kind := range order {
		if !hidden[kind] {
			out = append(out, kind)
		}
	}
	if len(out) == 0 {
		return defaultInventoryOrder()
	}
	return out
}
func (a *App) setInventory(kind inventoryKind) {
	if !a.inventoryVisible(kind) {
		choices := a.inventoryChoices()
		if len(choices) == 0 {
			return
		}
		if choices[0] == a.inventory.Get() {
			return
		}
		kind = choices[0]
	}
	if kind == a.inventory.Get() {
		return
	}
	a.ensureSidebarSignals()
	a.cancelSidebarSearch()
	a.sidebarSearch.hits = nil
	a.sidebarSearch.err = nil
	a.sidebarSearch.capped = false
	a.sidebarSearch.choice = 0
	a.sidebarNav.panel.Set(false)
	a.sidebarNav.refocusFilters = false
	a.inventoryFilters[a.inventory.Get()] = a.sidebarNav
	a.inventory.Set(kind)
	a.sidebarNav = a.inventoryFilters[kind]
	a.ensureSidebarSignals()
	if a.sidebarNav.querySig.Peek() != a.sidebarNav.query {
		a.sidebarNav.querySig.Set(a.sidebarNav.query)
	}
	a.sidebarScrollAnchor = ""
	if a.sidebarList != nil {
		a.sidebarList.ScrollTo(0, style.Start)
	}
	a.autoSelect = false
	a.syncHistoryHosts()
	a.resolveWorkspaceSource()
	if strings.TrimSpace(a.sidebarNav.query) != "" {
		a.runSidebarSearch(a.sidebarNav.query)
	} else {
		a.refresh()
	}
}
func (a *App) selectSessionInventory(s core.Session) {
	a.setInventory(a.sessionInventoryKind(s))
	if a.inventory.Get() == inventoryHerdr {
		selected := a.sidebarNav.sources.Peek()
		if len(selected) > 0 && !slices.Contains(selected, s.Source) {
			a.setSidebarSources(append(slices.Clone(selected), s.Source))
		}
	}
}

// resolveWorkspaceSource keeps the chosen sources to this inventory's
// connections: a removed or disabled host must not leave a filter that hides
// everything. An empty choice means all sources, so it needs no repair.
func (a *App) resolveWorkspaceSource() {
	conns := a.inventoryConnections()
	if len(conns) == 0 {
		return
	}
	selected := a.sidebarNav.sources.Peek()
	if len(selected) == 0 {
		return
	}
	kept := make([]core.SourceID, 0, len(selected))
	for _, conn := range conns {
		if slices.Contains(selected, conn.Source.ID) {
			kept = append(kept, conn.Source.ID)
		}
	}
	if !slices.Equal(kept, selected) {
		a.sidebarNav.sources.Set(kept)
	}
}
func (a *App) cycleInventory() {
	choices := a.inventoryChoices()
	a.setInventory(choices[(slices.Index(choices, a.inventory.Get())+1)%len(choices)])
}

const paneSelectorMaxWidth float32 = 176

// paneSelectorSignal is the switch's own selection, wired both ways so a
// choice opens the terminal or returns to chat and a change made elsewhere
// (Escape, the page menu) moves the switch with it.
func (a *App) paneSelectorSignal(initial int) *ui.Signal[int] {
	selected := ui.NewSignal(initial)
	ui.Watch(func() int { return selected.Get() }, func(v, _ int) {
		if v == 1 && !a.originalTerminalVisible() {
			a.openTerminal()
		} else if v == 0 && a.originalTerminalVisible() {
			a.returnToChat()
		}
	})
	// Terminal state can also change from the tab bar, Escape or the page's
	// menu without remaking the page; keep the switch in step with it.
	ui.Watch(func() int {
		a.rev.Get()
		if a.originalTerminalVisible() {
			return 1
		}
		return 0
	}, func(v, _ int) {
		if selected.Peek() != v {
			selected.Set(v)
		}
	})
	return selected
}

func (a *App) paneSelector() {
	showing := a.termOpen.Peek() && a.term != nil && a.term.original
	initial := 0
	if showing {
		initial = 1
	}
	selected := a.paneSelectorSignal(initial)
	// Icons, not words: "Terminal" does not fit a two-segment switch in the
	// header, and a clipped label names nothing. The label still carries the
	// word for assistive technology and the tooltip.
	parts := ui.SegmentedBase(selected)
	// The Chat/Terminal switch is a primary control, so it is given room:
	// a fixed share of the window keeps it in the same place when the
	// actions beside it change between Chat and Terminal.
	w, _ := windowSize()
	minTrack := a.actionSize()*2 + Space8
	if a.phone() {
		// The tracked segments sit inside padding and a gap: keep each one a
		// full 44-point thumb target.
		minTrack = a.actionSize()*2 + Space12
	}
	width := min(a.actionSize()*3+Space24, max(minTrack, w*0.12))
	track := a.glassSegmentTrack(parts.Group, selected, 2).Style(style.Width(width), style.NoShrink(true)).Label(S("tab.chat") + " / " + S("tab.terminal"))
	track.Children(func() {
		for i, glyph := range []string{"chat", "terminal"} {
			label := S("tab.chat")
			if i == 1 {
				label = S("tab.terminal")
			}
			seg := withTip(parts.Segment().Label(label), label).Group()
			seg.Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.NoShrink(true), style.MinHeight(a.actionSize()), style.Justify(style.Center), style.Align(style.Center), style.Radius(RadiusPill), style.Background(style.Transparent), style.When(func() bool { return selected.Get() != i }, style.Hover(style.Background(a.pal.Hover.Alpha(.58)))))
			seg.FocusRing(true)
			seg.Children(func() {
				ui.Icon(icon(glyph)).Style(style.Width(Space16), style.Height(Space16), style.TextColor(a.pal.Text2), style.GroupHover(style.TextColor(a.pal.Text)))
			})
		}
	})
}

func (a *App) inventorySelector() {
	choices := a.inventoryChoices()
	index := max(slices.Index(choices, a.inventory.Peek()), 0)
	labels := make([]string, len(choices))
	for i, kind := range choices {
		labels[i] = inventoryLabel(kind)
	}
	// One signal for the selector and the app: a mode chosen with the
	// keyboard or opened from elsewhere moves the capsule too, and a click
	// that lands on the mode already shown asks for nothing.
	sig := ui.NewSignal(index)
	ui.Watch(func() int { return sig.Get() }, func(v, _ int) {
		if v >= 0 && v < len(choices) && choices[v] != a.inventory.Get() {
			a.setInventory(choices[v])
		}
	})
	ui.Watch(func() inventoryKind { return a.inventory.Get() }, func(kind, _ inventoryKind) {
		if i := slices.Index(a.inventoryChoices(), kind); i >= 0 && i != sig.Peek() {
			sig.Set(i)
		}
	})
	a.glassSegmented(sig, nil, func(i int) (int, bool) {
		if i < 0 || i >= len(choices) {
			return 0, false
		}
		return a.inventoryAttention(choices[i])
	}, labels...).Style(style.Grow(1))
}

// inventoryLabel is the tab's name: the sources it groups, or the history.
func inventoryLabel(kind inventoryKind) string {
	switch kind {
	case inventoryHermes:
		return "Hermes"
	case inventoryHerdr:
		return "Herdr"
	default:
		return S("sidebar.history")
	}
}
func (a *App) inventoryConnections() []*client.Conn {
	conns := slices.DeleteFunc(a.client.Conns(), func(c *client.Conn) bool {
		return inventoryOf(c.Source.Kind) != a.inventory.Peek()
	})
	if a.inventory.Peek() == inventoryHistory {
		host := a.activeHistoryHostID()
		conns = slices.DeleteFunc(conns, func(c *client.Conn) bool {
			return a.historyHostOfSource(c.Source) != host
		})
	}
	return conns
}
func (a *App) inventoryGroups(groups []view.Group) []view.Group {
	for i := range groups {
		groups[i].Rows = slices.DeleteFunc(groups[i].Rows, func(row view.Row) bool {
			return a.sessionInventoryKind(row.Session) != a.inventory.Peek()
		})
	}
	return groups
}

type workspaceKey struct {
	source core.SourceID
	id     string
	mode   int
}

func runtimePaneLess(x, y core.Session) bool {
	return cmp.Or(cmp.Compare(x.WorkspaceOrder, y.WorkspaceOrder), cmp.Compare(x.TabOrder, y.TabOrder), cmp.Compare(x.PaneOrder, y.PaneOrder), cmp.Compare(x.ID, y.ID)) < 0
}
func inventoryRows(rows []view.Row) []sidebarItem {
	out := make([]sidebarItem, len(rows))
	for i, row := range rows {
		out[i].row = row
	}
	return out
}
func (a *App) workspaceEmpty() {
	conns := a.inventoryConnections()
	message := "sidebar.noPanes"
	if len(conns) == 0 {
		message = "sidebar.connectHerdr"
	}
	ui.Column().Style(style.Padding(Space16), style.Gap(Space8)).Children(func() {
		ui.Text(S(message)).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text2))
		if len(conns) == 0 {
			a.button(S("state.openSettings")).OnClick(func() {
				a.openSettings()
			})
		}
	})
}
