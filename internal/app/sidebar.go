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
	source         core.SourceID
	query          string
	filter         int
	drafts         bool
	pinned         bool
	panel          bool
	sort           int
	location       int
	paneType       int
	grouping       int
	origin         int
	refocusFilters bool
	collapsed      map[core.Bucket]bool
}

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
		Pinned: n.pinned, Sort: n.sort, Location: n.location,
		PaneType: n.paneType, Grouping: n.grouping, Origin: n.origin,
	}
}

func sidebarStateFromPreferences(p store.SidebarPreferences) sidebarState {
	return sidebarState{
		source: p.Source, query: p.Query, filter: p.Filter, drafts: p.Drafts,
		pinned: p.Pinned, sort: p.Sort, location: p.Location,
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

// orderedRows is the list's final order, and it differs by inventory because
// what a row *is* differs.
//
//   - herdr keeps the runtime's own arrangement: workspace, tab, split. That is
//     the order a person sees in their terminal, and re-sorting it by timestamp
//     would make the list disagree with the thing it mirrors. "Reverse" flips it
//     and "Name" sorts it alphabetically; there is no "newest first" because a
//     pane has no conversation timestamp to be newest by.
//   - Hermes and History are conversation lists, ordered by when they last had
//     something to say. History adds the tool's name as a tie-break so two files
//     saved in the same second stay grouped by the tool that wrote them.
func (a *App) orderedRows(groups []view.Group) []view.Row {
	var rows []view.Row
	for _, group := range groups {
		rows = append(rows, group.Rows...)
	}
	// The herdr list has one order, the runtime's, and no facet to change it: a live
	// list has nothing to sort by, and what a person changes is the arrangement
	// itself, by dragging. So it leaves here already ordered, and herdrItems sorts
	// it by the runtime's keys again after filtering.
	if a.inventory == inventoryHerdr {
		return rows
	}
	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i], rows[j]
		if a.sidebarNav.sort == orderName {
			left, right := strings.ToLower(x.Title), strings.ToLower(y.Title)
			if left != right {
				return left < right
			}
		}
		if !x.Session.Updated.Equal(y.Session.Updated) {
			if a.sidebarNav.sort == orderOldest {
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
	// Opening something unfolds whatever held it. A herdr list holds workspaces
	// and nothing else, so there is one key to clear; the other inventories keep
	// their sections.
	if a.inventory == inventoryHerdr {
		if pane, ok := a.session(); ok {
			delete(a.collapsedWorkspaces, workspaceKey{source: pane.Source, id: pane.Workspace})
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
	active := a.sidebarFiltersActive()
	ui.Row(c).Padding(Space8, Space16, Space12, Space16).Gap(Space8).AlignItems(ui.Center).Children(func() {
		// The heading names what this inventory holds. "Conversations", "Panes"
		// and "History" are three different things; using one word for all three
		// made the switch look like a filter rather than a change of subject.
		ui.Text(c, a.inventoryTitle()).FontSize(15).Bold().TextColor(a.pal.Text).MaxLines(1)
		// The count is a view state, not news, so it lives in the heading and
		// takes no line of its own. It appears only when something is narrowed:
		// "matched / total" describes the list against what the sources hold.
		// Unfiltered it stays away, because the group counts below already add
		// up to the same number and printing it twice was the thing that read
		// as a notification.
		//
		// The two numbers are not the same information — what you can see, and
		// what the conditions hide — so they are not the same ink. The row
		// carries one accessible name ("2 / 8 conversations"); the numbers
		// themselves are hidden from assistive technology, or the name would be
		// read twice.
		// The row is always here, even when it holds nothing: inserting it as
		// the conditions change rebuilt the heading's children while the panel
		// was open, and the keyboard focus went with them. Empty text has no
		// width, so an inactive heading looks the same as no row at all.
		matchedText, totalText, countLabel := "", "", ""
		if active {
			matchedText = fmt.Sprint(status.matched)
			totalText = "/ " + fmt.Sprint(status.total)
			countLabel = fmt.Sprintf(S("sidebar.countLabel"), fmt.Sprintf("%d / %d", status.matched, status.total))
		}
		matchedInk, totalInk := a.headingCountInks()
		ui.Row(c).Gap(Space4).AlignItems(ui.Center).Role(ui.RoleText).Label(countLabel).
			Children(func() {
				ui.Text(c, matchedText).FontSize(FontLabel).
					TextColor(matchedInk).MaxLines(1).AccessHidden(true)
				ui.Text(c, totalText).FontSize(FontLabel).
					TextColor(totalInk).MaxLines(1).AccessHidden(true)
			})
		ui.Spacer(c)
		a.sourceScope(c, conns)
		trigger := bareIconSquare(c, "filter", S("sidebar.filtersLabel"), a.actionSize()).
			Tooltip(S("sidebar.filtersLabel")).Expanded(a.sidebarNav.panel)
		// Nothing is drawn on the trigger when conditions are set. The heading
		// already says what they did ("1 / 6"), which is the stronger statement;
		// a dot counting the conditions would be the same fact in a weaker form,
		// and that is what the banner under the heading was before it went.
		if a.sidebarNav.refocusFilters {
			trigger.Focus()
			a.sidebarNav.refocusFilters = false
		}
		if trigger.Clicked() {
			a.sidebarNav.panel = !a.sidebarNav.panel
		}
		a.sidebarFilterPanel(c, trigger)
	})
}

// headingCountInks are the two inks the heading's count uses. What the list
// shows and what the conditions hide are not the same information, so they are
// not the same ink; naming the pair here keeps the view from drifting into two
// unrelated colours.
func (a *App) headingCountInks() (matched, total ui.Color) {
	return a.pal.Text2, a.pal.Text3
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
				a.popoverItem(item, item.Highlighted(), false)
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

// The popover edits the live list. Escape, the close button and outside clicks
// keep the choices, while Reset clears only the conditions this inventory
// actually offers.
//
// The controls are generated from sidebarSurfaceFor, so the panel cannot offer a
// condition the inventory does not filter on, and a facet cannot be drawn
// against the wrong field: the surface names each facet, and the value is looked
// up from the facet rather than passed in positionally.
func (a *App) sidebarFilterPanel(c *ui.Context, trigger ui.Element) {
	w, h := c.Size()
	if wide(c) {
		w = a.sidebarWidth
	}
	n := &a.sidebarNav
	kind := a.inventory
	surface := sidebarSurfaceFor(kind, n)
	before := sidebarPreferencesOf(*n)
	// The panel opens below its trigger, so the room it has is the room under
	// the trigger — not a fraction of the window. Sizing it from the window is
	// what let a short window push the bottom bar past the window's own edge:
	// the header sits at the top of the sidebar, and the panel had no idea.
	triggerBottom := trigger.Bounds().Y + trigger.Bounds().H
	room := h - triggerBottom - 3*Space8
	// The header, its caption and the pinned bottom bar are not in the scroll,
	// so the list gets what is left of that room after them.
	controls := min(h*.74, max(120, room-140))
	panel := ui.PopoverBase(c, trigger, &n.panel, func(panel ui.Element) {
		a.popoverSurface(panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			Width(w - 2*Space16).MarginTop(Space4).Radius(RadiusPanel).Clip())
		ui.Column(c).Children(func() {
			ui.Column(c).Gap(Space4).Padding(Space12, Space12, Space8, Space12).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					// The title says what the panel holds. A live list has no order
					// to set — its order is the runtime's, changed by dragging — so
					// for herdr the panel is conditions and shapes only, and its
					// title says so rather than promising a sort it does not have.
					title := S("sidebar.filtersShort")
					if kind == inventoryHerdr {
						title = S("sidebar.filtersAndGrouping")
					}
					ui.Text(c, title).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if b := bareIconSquare(c, "close", S("action.dismiss"), a.actionSize()); b.Clicked() {
						n.panel, n.refocusFilters = false, true
					}
				})
				// What this list is, on one line under the title. The same three
				// controls mean different things in the three inventories, and
				// saying which is cheaper than making the person infer it from
				// the result count. It is a caption, not a paragraph: the panel
				// is a control surface, and three lines of explanation pushed
				// the last control below the fold.
				if surface.note != "" {
					note := S(surface.note)
					ui.Text(c, note).FontSize(11).TextColor(a.pal.Text3).SingleLine().
						Ellipsis("…").Tooltip(note)
				}
			})
			// Only the conditions scroll. The tools entry and Reset stay pinned
			// to the bottom, so a panel with more facets than room can never put
			// the way out below the fold — which is what a short window did.
			ui.Scroll(c.Key("sidebar-filter-controls")).MaxHeight(controls).Children(func() {
				ui.Column(c).Gap(Space8).Padding(0, Space12, Space12, Space12).Children(func() {
					// No search field here. The sidebar has one of its own, in the row
					// above this panel's trigger, and a second field filtering the same
					// list was two answers to one question — with the worse one inside a
					// popup that has to be opened first.
					for _, section := range surface.sections {
						if section.facet != nil {
							if value := a.facetValue(kind, section.facet.label); value != nil {
								a.sidebarFacet(c, *section.facet, value)
							}
							continue
						}
						if len(section.toggles) == 0 {
							continue
						}
						ui.Row(c).Gap(Space8).Radius(RadiusCard).Material(a.pal.controlGlass()).
							Padding(Space4, Space8).Children(func() {
							for _, toggle := range section.toggles {
								if ui.Checkbox(c.Key("filter-"+toggle.key), toggle.flag, S(toggle.key)).Grow(1).
									FontSize(12).MinHeight(a.actionSize()).Changed() {
									a.sidebarList.ScrollTo(0, ui.Start)
								}
							}
						})
					}
					if surface.group != nil {
						a.sidebarFacet(c, *surface.group, &n.grouping)
					}
				})
			})
			ui.Row(c).Gap(Space4).AlignItems(ui.Center).Padding(0, Space12, Space8, Space12).Children(func() {
				tools := bareIconSquare(c, "more", S("sidebar.filterTools"), a.actionSize())
				tools.PopoverMenuButton(func(m *ui.Menu) {
					if kind != inventoryHerdr && m.Item(S("drafts.title")).Chosen() {
						n.panel = false
						a.openDrafts()
					}
				}, a.glassMenu())
				ui.Spacer(c)
				active := a.sidebarFiltersActive()
				if a.button(c, S("sidebar.filterReset")).FontSize(12).MinHeight(a.actionSize()).Disabled(!active).Clicked() {
					a.resetSidebarFilters()
				}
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

// sidebarFacet draws one grouped choice list: its heading, then its options in
// rows of the facet's own width.
func (a *App) sidebarFacet(c *ui.Context, facet sidebarFacet, value *int) {
	perRow := max(1, facet.perRow)
	ui.Column(c).Gap(Space8).Role(ui.RoleRadioGroup).Label(S(facet.label)).Children(func() {
		a.label(c, S(facet.label), a.pal.Text3)
		// One flat trough per row of choices, and the chosen one carries a glass lens.
		//
		// This used to be a pane of glass per option, so a facet of three was three pieces
		// of material side by side and a panel of five facets was fifteen — the material
		// stopped saying anything because it was everywhere. Now the trough is a tint and
		// the lens is the only material on the control, which is also what makes the choice
		// travelling worth looking at.
		for start := 0; start < len(facet.options); start += perRow {
			end := min(len(facet.options), start+perRow)
			count := end - start
			options := facet.options[start:end]
			// Which choice of this row is the current one, or -1 when the value is
			// elsewhere: a facet can hold more choices than fit on one line, and a lens on a
			// row that holds none of them would be a lens over nothing.
			selected := -1
			for i, option := range options {
				if *value == option.value {
					selected = i
				}
			}
			track := ui.Row(c).Gap(Space4).Padding(Space4).Radius(RadiusPill).
				Background(a.pal.lensTrough())
			if selected >= 0 {
				a.lensGlass(c, track, selected, count)
			}
			track.Children(func() {
				for _, option := range options {
					a.sidebarFilterChoice(c.Key(option.key), value, option.value, S(option.key))
				}
			})
		}
	})
}

// sidebarFilterChoice is one choice inside a facet's trough.
//
// The chosen one takes the lens's ink rather than a fill of its own: the lens is under it,
// and a fill on top of a lens would be two answers to "which one".
func (a *App) sidebarFilterChoice(c *ui.Context, value *int, option int, label string) {
	checked := *value == option
	b := ui.ButtonBase(c).Label(label).Role(ui.RoleRadio).Checked(checked).Grow(1).Basis(0).
		MinHeight(a.actionSize()).Radius(RadiusPill).Padding(0, Space4)
	ink := a.pal.Text2
	switch {
	case checked:
		ink = a.pal.Text
	case b.Hovered() || b.Pressed():
		ink = a.pal.Text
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

// Pinning never selects a session or modifies its runtime. A failed local save
// leaves the old ordering in place and explains why the action did not stick.
func (a *App) togglePinned(k core.SessionKey) {
	if err := a.local.Update(k, func(st *store.SessionLocal) { st.Pinned = !st.Pinned }); err != nil {
		a.toastErr(S("sidebar.pinSaveFailed") + " " + err.Error())
		return
	}
	a.refresh()
}

// inventoryTitle is the heading of the list, which is a different noun for each
// inventory because each holds a different thing.
func (a *App) inventoryTitle() string {
	switch a.inventory {
	case inventoryHerdr:
		return S("sidebar.panes")
	case inventoryHistory:
		return S("sidebar.history")
	}
	return S("sidebar.sessionsTitle")
}
