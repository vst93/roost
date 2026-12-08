package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// Sidebar navigation is local to this window. Filtering never changes the
// selected conversation or sends anything to a source.
type sidebarState struct {
	source          core.SourceID
	query           string
	filter          int
	drafts          bool
	pinned          bool
	group           string
	panel           bool
	sort            int
	location        int
	paneType        int
	grouping        int
	origin          int
	refocusFilters  bool
	expandedFilters bool
	collapsed       map[core.Bucket]bool
}

const (
	filterAll = iota
	filterNeeds
	filterWorking
	filterUnread
)

const (
	sortDefault = iota
	sortOldest
	sortName
)

const (
	locationAll = iota
	locationLocal
	locationRemote
)

const (
	paneAll = iota
	paneChat
	paneShell
)

// originPeople is the default: only conversations a person started. A schedule,
// a webhook or a tool run makes a session that reads like a chat but is not one,
// and mixing them into the list buries the sessions someone is waiting on.
const (
	originPeople = iota
	originAll
	originAutomated
)

const (
	groupNone = iota
	groupWorkspace
	groupPaneType
	groupStatus
)

func sidebarPreferenceKey(kind inventoryKind) string {
	switch kind {
	case inventoryHerdr:
		return "herdr"
	case inventoryHistory:
		return "history"
	default:
		return "hermes"
	}
}

func sidebarPreferencesOf(n sidebarState) store.SidebarPreferences {
	return store.SidebarPreferences{
		Source: n.source, Query: n.query, Filter: n.filter, Drafts: n.drafts,
		Pinned: n.pinned, Group: n.group, Sort: n.sort, Location: n.location,
		PaneType: n.paneType, Grouping: n.grouping, Origin: n.origin,
	}
}

func sidebarStateFromPreferences(p store.SidebarPreferences) sidebarState {
	return sidebarState{
		source: p.Source, query: p.Query, filter: p.Filter, drafts: p.Drafts,
		pinned: p.Pinned, group: p.Group, sort: p.Sort, location: p.Location,
		paneType: p.PaneType, grouping: p.Grouping, origin: p.Origin,
	}
}

func (a *App) restoreSidebarPreferences() {
	if a.settings == nil {
		return
	}
	saved := a.settings.Get().Sidebar
	for kind := inventoryKind(0); kind < inventoryCount; kind++ {
		a.inventoryFilters[kind] = sidebarStateFromPreferences(saved[sidebarPreferenceKey(kind)])
	}
	a.sidebarNav = a.inventoryFilters[a.inventory]
}

func (a *App) saveSidebarPreferences(sourceChanged bool) {
	if a.settings == nil {
		return
	}
	key := sidebarPreferenceKey(a.inventory)
	previous := a.settings.Get().Sidebar[key]
	prefs := sidebarPreferencesOf(a.sidebarNav)
	if !sourceChanged {
		// Connection and inventory changes can temporarily pick another source.
		prefs.Source = previous.Source
	}
	if prefs == previous {
		return
	}
	if err := a.settings.Update(func(s *store.Settings) {
		if prefs == (store.SidebarPreferences{}) {
			delete(s.Sidebar, key)
			return
		}
		if s.Sidebar == nil {
			s.Sidebar = make(map[string]store.SidebarPreferences)
		}
		s.Sidebar[key] = prefs
	}); err != nil {
		a.toastErr(err.Error())
	}
}

func (a *App) filteredGroups() []view.Group {
	return a.filterSidebarGroups(a.inventoryGroups(a.groups()))
}

func (a *App) orderedRows(groups []view.Group) []view.Row {
	var rows []view.Row
	for _, group := range groups {
		rows = append(rows, group.Rows...)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i], rows[j]
		if a.sidebarNav.sort == sortName {
			if left, right := strings.ToLower(x.Title), strings.ToLower(y.Title); left != right {
				return left < right
			}
		}
		if a.inventory == inventoryHerdr {
			if a.sidebarNav.sort == sortOldest {
				return runtimePaneLess(y.Session, x.Session)
			}
			return runtimePaneLess(x.Session, y.Session)
		}
		if !x.Session.Updated.Equal(y.Session.Updated) {
			if a.sidebarNav.sort == sortOldest {
				return x.Session.Updated.Before(y.Session.Updated)
			}
			return x.Session.Updated.After(y.Session.Updated)
		}
		if x.Session.Source != y.Session.Source {
			return x.Session.Source < y.Session.Source
		}
		return x.Session.ID < y.Session.ID
	})
	return rows
}

func (a *App) filterSidebarGroups(groups []view.Group) []view.Group {
	localGroups := a.localGroups().All()
	settings := a.settings.Get()
	query := strings.ToLower(strings.TrimSpace(a.sidebarNav.query))
	for i := range groups {
		kept := groups[i].Rows[:0]
		for _, row := range groups[i].Rows {
			s := row.Session
			if !locationMatches(a.sidebarNav.location, sourceSection(settings, a.sourceOf(s.Source))) {
				continue
			}
			if a.inventory == inventoryHerdr && (a.sidebarNav.paneType == paneChat && s.TerminalOnly || a.sidebarNav.paneType == paneShell && !s.TerminalOnly) {
				continue
			}
			if !groupMatches(localGroups, a.sidebarNav.group, s.Key()) {
				continue
			}
			if a.sidebarNav.pinned && !row.Pinned {
				continue
			}
			if a.sidebarNav.drafts && !row.Draft {
				continue
			}
			if a.sidebarNav.source != "" && s.Source != a.sidebarNav.source {
				continue
			}
			// A scheduled job's run and a webhook's run are sessions the runtime
			// records like a chat. The list a person browses shows the chats they
			// started; the other runs are one choice away, never silently gone.
			switch a.sidebarNav.origin {
			case originPeople:
				if !s.StartedByPerson() {
					continue
				}
			case originAutomated:
				if s.StartedByPerson() {
					continue
				}
			}
			switch a.sidebarNav.filter {
			case filterNeeds:
				if groups[i].Bucket != core.BucketNeedsYou {
					continue
				}
			case filterWorking:
				if groups[i].Bucket != core.BucketWorking {
					continue
				}
			case filterUnread:
				if row.Unread == 0 {
					continue
				}
			}
			text := s.WorkspaceLabel + " " + s.TabLabel + " " + row.Title + " " + s.Title + " " + s.Cwd + " " + s.Agent + " " + a.sourceName(s.Source) + " " + string(s.Source) + " " + groupNames(localGroups, s.Key())
			if query != "" && !strings.Contains(strings.ToLower(text), query) {
				continue
			}
			kept = append(kept, row)
		}
		groups[i].Rows = kept
	}
	return groups
}

func (a *App) resetSidebarFilters() {
	if a.inventory != inventoryHerdr {
		a.sidebarNav.source = ""
	}
	a.sidebarNav.query = ""
	a.sidebarNav.filter = filterAll
	a.sidebarNav.drafts = false
	a.sidebarNav.pinned = false
	a.sidebarNav.group = ""
	a.sidebarNav.location, a.sidebarNav.paneType = locationAll, paneAll
	// Clearing goes back to the default view, not to "show everything": the
	// default is the list a person browses, and leaving scheduled runs in it
	// after a clear would be a filter state nobody asked for.
	a.sidebarNav.origin = originPeople
	a.sidebarList.ScrollTo(0, ui.Start)
	a.saveSidebarPreferences(a.inventory != inventoryHerdr)
}

func (a *App) needsSessions() []core.SessionKey {
	var keys []core.SessionKey
	for _, g := range a.groups() {
		if g.Bucket != core.BucketNeedsYou {
			continue
		}
		for _, row := range g.Rows {
			keys = append(keys, row.Session.Key())
		}
	}
	return keys
}

// nextNeeds walks all sources, not just the visible/expanded filtered rows.
func (a *App) nextNeeds() {
	keys := a.needsSessions()
	if len(keys) == 0 {
		a.toast(S("sidebar.noNeeds"))
		return
	}
	next := keys[0]
	for i, k := range keys {
		if a.hasSel && k == a.selected {
			next = keys[(i+1)%len(keys)]
			break
		}
	}
	a.screen = ScreenChat
	a.open(next)
	if !a.hasSel || a.selected != next {
		return
	}
	a.resetSidebarFilters()
	if a.inventory == inventoryHerdr {
		if pane, ok := a.session(); ok {
			for _, key := range a.paneSections(pane) {
				delete(a.collapsedWorkspaces, key)
			}
		}
	} else {
		delete(a.sidebarNav.collapsed, core.BucketNeedsYou)
	}
	for i, item := range a.sidebarItems() {
		if !item.header && item.row.Session.Key() == next {
			a.sidebarList.ScrollTo(i, ui.Start)
			break
		}
	}
	a.refresh()
}

func (a *App) sidebarControls(c *ui.Context) {
	a.resolveWorkspaceSource()
	conns := a.locationConnections()
	status := a.sidebarFilterStatus()
	ui.Row(c).Padding(Space8, Space16, Space12, Space16).Gap(Space8).AlignItems(ui.Center).Children(func() {
		title := S("sidebar.sessionsTitle")
		if a.inventory == inventoryHerdr {
			title = S("sidebar.panes")
		}
		ui.Text(c, title).FontSize(15).Bold().TextColor(a.pal.Text).MaxLines(1)
		count := status.listed
		if a.sidebarFiltersActive() {
			count = status.matched
		}
		ui.Text(c, fmt.Sprint(count)).FontSize(FontLabel).TextColor(a.pal.Text3)
		ui.Spacer(c)
		a.sourceScope(c, conns)
		trigger := bareIconSquare(c, "filter", S("sidebar.filtersLabel"), a.actionSize()).
			Tooltip(S("sidebar.filtersLabel")).Expanded(a.sidebarNav.panel)
		// No dot on the trigger. Filtering, sorting and grouping are standing
		// choices, not news: the panel already says what is set, and the list
		// already shows the result. A permanent badge would be a notification
		// that never stops.
		if a.sidebarNav.refocusFilters {
			trigger.Focus()
			a.sidebarNav.refocusFilters = false
		}
		if trigger.Clicked() {
			a.sidebarNav.panel = !a.sidebarNav.panel
		}
		a.sidebarFilterPanel(c, trigger)
	})
	a.sidebarFilterSummary(c, false)
}

// sourceScope is the only range entry. A single source is a static label: a
// dropdown that cannot change anything is noise, and each row already says
// which source it belongs to.
func (a *App) sourceScope(c *ui.Context, conns []*client.Conn) {
	if len(conns) <= 1 {
		if len(conns) == 1 {
			ui.Text(c, view.SourceLabel(conns[0].Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(1)
		}
		return
	}
	sel := ui.SelectBase(c, &a.sidebarNav.source)
	label := S("sidebar.allSources")
	if a.sidebarNav.source != "" {
		label = a.sourceName(a.sidebarNav.source)
	}
	sel.Trigger.Label(S("sidebar.sourceFilter")).Padding(0, Space8).Radius(RadiusPill).
		Shrink(1).MinWidth(0).
		MinHeight(a.actionSize()).
		Children(func() {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(11).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
				ui.Icon(c, icon("chevron-down")).Size(10, 10).TextColor(a.pal.Text3)
			})
		})
	sel.Popup(func(panel ui.Element) {
		a.popoverSurface(panel.Padding(Space4).Radius(RadiusControl).Clip())
		_, height := c.Size()
		ui.Scroll(c.Key("source-filter-options")).MaxHeight(min(float32(360), height/2)).Children(func() {
			option := func(id core.SourceID, name string) {
				item := sel.Item(id).Label(name).Padding(Space8, Space12).Radius(RadiusControl).MinHeight(a.tapMin())
				if item.Highlighted() {
					item.Background(a.pal.Selected)
				}
				item.Children(func() { ui.Text(c, name).FontSize(12).TextColor(a.pal.Text).MaxLines(1) })
			}
			if a.inventory != inventoryHerdr {
				option("", S("sidebar.allSources"))
			}
			settings := a.settings.Get()
			for _, section := range []settingsSection{settingsLocal, settingsRemote} {
				heading := false
				for _, conn := range conns {
					if sourceSection(settings, conn.Source) != section {
						continue
					}
					if !heading {
						a.label(c, section.title(), a.pal.Text3).Padding(Space8, Space12)
						heading = true
					}
					option(conn.Source.ID, view.SourceLabel(conn.Source))
				}
			}
		})
	})
	if sel.Trigger.Changed() {
		a.sidebarList.ScrollTo(0, ui.Start)
		a.saveSidebarPreferences(true)
	}
}

// The popover edits the live list. Escape, the close button and outside clicks keep the
// choices, while Reset clears only the controls available in this panel.
func (a *App) sidebarFilterPanel(c *ui.Context, trigger ui.Element) {
	w, h := c.Size()
	if wide(c) {
		w = a.sidebarWidth
	}
	n := &a.sidebarNav
	before := sidebarPreferencesOf(*n)
	panel := ui.PopoverBase(c, trigger, &n.panel, func(panel ui.Element) {
		a.popoverSurface(panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			Width(w - 2*Space16).MarginTop(Space4).Radius(RadiusPanel).Clip())
		ui.Scroll(c.Key("sidebar-filter-controls")).MaxHeight(h * .62).Children(func() {
			ui.Column(c).Gap(Space12).Padding(Space12).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("sidebar.filtersShort")).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if b := bareIconSquare(c, "close", S("action.dismiss"), a.actionSize()); b.Clicked() {
						n.panel, n.refocusFilters = false, true
					}
				})
				in := a.panelSearch(c, ui.Row(c.Key("sidebar-filter-query")).Shrink(0), &n.query, S("sidebar.filter"), S("sidebar.filterHint"))
				if in.Changed() {
					a.sidebarList.ScrollTo(0, ui.Start)
				}
				if a.inventory == inventoryHerdr {
					a.sidebarChoices(c, "sidebar.paneType", &n.paneType, [][]string{{"sidebar.all", "sidebar.sessionsTitle", "tab.terminal"}})
					a.sidebarChoices(c, "sidebar.groupBy", &n.grouping, [][]string{{"sidebar.groupNone", "sidebar.groupWorkspace"}, {"sidebar.paneType", "sidebar.filterStatus"}})
				} else {
					ui.Column(c).Gap(Space4).Role(ui.RoleRadioGroup).Label(S("sidebar.filterStatus")).Children(func() {
						a.label(c, S("sidebar.filterStatus"), a.pal.Text3)
						ui.Row(c).Gap(Space4).Children(func() {
							a.sidebarFilterChoice(c, &n.filter, filterAll, S("sidebar.all"))
							a.sidebarFilterChoice(c, &n.filter, filterNeeds, S("bucket.needsYou"))
						})
						ui.Row(c).Gap(Space4).Children(func() {
							a.sidebarFilterChoice(c, &n.filter, filterWorking, S("bucket.working"))
							a.sidebarFilterChoice(c, &n.filter, filterUnread, S("sidebar.unread"))
						})
					})
				}
				if a.inventory != inventoryHerdr {
					ui.Row(c).Gap(Space8).Radius(RadiusCard).Material(a.pal.controlGlass()).Padding(Space4, Space8).Children(func() {
						if ui.Checkbox(c.Key("filter-drafts"), &n.drafts, S("sidebar.hasDraft")).Grow(1).
							FontSize(12).MinHeight(a.actionSize()).Changed() {
							a.sidebarList.ScrollTo(0, ui.Start)
						}
						if ui.Checkbox(c.Key("filter-pinned"), &n.pinned, S("sidebar.pinnedOnly")).Grow(1).
							FontSize(12).MinHeight(a.actionSize()).Changed() {
							a.sidebarList.ScrollTo(0, ui.Start)
						}
					})
				}
				if a.inventory == inventoryHerdr {
					a.sidebarChoices(c, "sidebar.sort", &n.sort, [][]string{{"sidebar.sortRuntime", "sidebar.sortReverse", "sidebar.sortName"}})
				} else {
					a.sidebarChoices(c, "sidebar.sort", &n.sort, [][]string{{"sidebar.sortRecent", "sidebar.sortOldest", "sidebar.sortName"}})
				}
				a.sidebarChoices(c, "sidebar.location", &n.location, [][]string{{"sidebar.all", "sidebar.local", "sidebar.remote"}})
				if a.inventory != inventoryHerdr {
					// What started a session, which is the difference between a
					// conversation and a scheduled run. Only Hermes reports it;
					// the other inventories have nothing to filter on.
					a.sidebarChoices(c, "sidebar.origin", &n.origin,
						[][]string{{"sidebar.originPeople", "sidebar.originAutomated", "sidebar.all"}})
				}
				ui.Row(c).Gap(Space4).AlignItems(ui.Center).Children(func() {
					tools := bareIconSquare(c, "more", S("sidebar.filterTools"), a.actionSize())
					tools.PopoverMenuButton(func(m *ui.Menu) {
						if m.Item(S("drafts.title")).Chosen() {
							n.panel = false
							a.openDrafts()
						}
						if m.Item(S("groups.legacyLabel")).Chosen() {
							n.panel = false
							k := core.SessionKey{}
							if a.hasSel {
								k = a.selected
							}
							a.openGroupManager(k)
						}
					}, a.glassMenu())
					ui.Spacer(c)
					changed := n.query != "" || n.filter != filterAll || n.drafts || n.pinned || n.sort != sortDefault || n.location != locationAll || n.grouping != groupNone || n.paneType != paneAll
					if a.button(c, S("sidebar.filterReset")).FontSize(12).MinHeight(a.actionSize()).Disabled(!changed).Clicked() {
						n.query, n.filter, n.drafts, n.pinned, n.sort = "", filterAll, false, false, sortDefault
						n.location, n.grouping, n.paneType = locationAll, groupNone, paneAll
						a.sidebarList.ScrollTo(0, ui.Start)
					}
				})
			})
		})
	})
	if panel.Dismissed() {
		n.refocusFilters = true
		c.Invalidate()
	}
	if sidebarPreferencesOf(*n) != before {
		a.saveSidebarPreferences(false)
	}
}

func (a *App) sidebarChoices(c *ui.Context, label string, value *int, rows [][]string) {
	ui.Column(c).Gap(Space4).Role(ui.RoleRadioGroup).Label(S(label)).Children(func() {
		a.label(c, S(label), a.pal.Text3)
		index := 0
		for _, row := range rows {
			ui.Row(c).Gap(Space4).Children(func() {
				for _, key := range row {
					a.sidebarFilterChoice(c.Key(key), value, index, S(key))
					index++
				}
			})
		}
	})
}

func (a *App) sidebarFilterChoice(c *ui.Context, value *int, option int, label string) {
	checked := *value == option
	b := ui.ButtonBase(c).Label(label).Role(ui.RoleRadio).Checked(checked).Grow(1).Basis(0).
		MinHeight(a.actionSize()).Radius(RadiusPill).Padding(0, Space4)
	ink := a.pal.Text2
	if checked {
		ink = a.pal.AccentText
	}
	if b.Hovered() || b.Pressed() {
		b.Material(a.pal.controlGlassHover())
	} else {
		b.Material(a.pal.controlGlass())
	}
	b.Children(func() {
		text := ui.Text(c, label).FontSize(12).TextColor(ink).MaxLines(1)
		if checked {
			text.Bold()
		}
	})
	if b.Clicked() && !checked {
		*value = option
		a.sidebarList.ScrollTo(0, ui.Start)
	}
}

func (a *App) sidebarNoMatches(c *ui.Context) {
	ui.Column(c).Padding(Space24, Space16).Gap(Space8).Children(func() {
		ui.Text(c, S("sidebar.noMatches")).FontSize(12).TextColor(a.pal.Text2)
	})
}

// Pinning never selects a session or modifies its runtime. A failed local save
// leaves the old ordering in place and explains why the action did not stick.
func (a *App) togglePinned(k core.SessionKey) {
	if err := a.local.Update(k, func(st *store.SessionLocal) { st.Pinned = !st.Pinned }); err != nil {
		a.toastErr(S("sidebar.pinSaveFailed") + " " + err.Error())
		return
	}
	a.refresh()
}
