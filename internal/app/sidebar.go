package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"sort"
	"strings"
)

type sidebarState struct {
	source         *ui.Signal[core.SourceID]
	query          string
	filter         int
	drafts         *ui.Signal[bool]
	pinned         *ui.Signal[bool]
	panel          *ui.Signal[bool]
	sort           int
	location       int
	paneType       int
	grouping       int
	origin         int
	refocusFilters bool
	collapsed      map[ // Sidebar navigation is local to this window. Filtering never changes the
	// selected conversation or sends anything to a source.
	// Connection and inventory changes can temporarily pick another source.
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
	// The herdr list has one order, the runtime's, and no facet to change it: a live
	// list has nothing to sort by, and what a person changes is the arrangement
	// itself, by dragging. So it leaves here already ordered, and herdrItems sorts
	// it by the runtime's keys again after filtering.
	// nextNeeds walks all sources, not just the visible/expanded filtered rows.
	// Opening something unfolds whatever held it. A herdr list holds workspaces
	// and nothing else, so there is one key to clear; the other inventories keep
	// their sections.
	// The heading names what this inventory holds. "Conversations", "Panes"
	// and "History" are three different things; using one word for all three
	// made the switch look like a filter rather than a change of subject.
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
	// TODO(mygo 1.0): .TextColor(matchedInk) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(totalInk) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// Nothing is drawn on the trigger when conditions are set. The heading
	// already says what they did ("1 / 6"), which is the stronger statement;
	// a dot counting the conditions would be the same fact in a weaker form,
	// and that is what the banner under the heading was before it went.
	// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
	// TODO(mygo 1.0): this handler changes a.sidebarNav.panel.Get(), which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	// headingCountInks are the two inks the heading's count uses. What the list
	// shows and what the conditions hide are not the same information, so they are
	// not the same ink; naming the pair here keeps the view from drifting into two
	// unrelated colours.
	// sourceScope is the only range entry. A single source is a static label: a
	// dropdown that cannot change anything is noise, and each row already says
	// which source it belongs to.
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): ui.SelectBase takes a signal in 1.0, not a pointer: keep a.sidebarNav.source.Get() in a *ui.Signal and pass it
	// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): .MaxHeight(min(float32(360), height/2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// The popover edits the live list. Escape, the close button and outside clicks
	// keep the choices, while Reset clears only the conditions this inventory
	// actually offers.
	//
	// The controls are generated from sidebarSurfaceFor, so the panel cannot offer a
	// condition the inventory does not filter on, and a facet cannot be drawn
	// against the wrong field: the surface names each facet, and the value is looked
	// up from the facet rather than passed in positionally.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// The panel opens below its trigger, so the room it has is the room under
	// the trigger — not a fraction of the window. Sizing it from the window is
	// what let a short window push the bottom bar past the window's own edge:
	// the header sits at the top of the sidebar, and the panel had no idea.
	// The header, its caption and the pinned bottom bar are not in the scroll,
	// so the list gets what is left of that room after them.
	// The title says what the panel holds. A live list has no order
	// to set — its order is the runtime's, changed by dragging — so
	// for herdr the panel is conditions and shapes only, and its
	// title says so rather than promising a sort it does not have.
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// What this list is, on one line under the title. The same three
	// controls mean different things in the three inventories, and
	// saying which is cheaper than making the person infer it from
	// the result count. It is a caption, not a paragraph: the panel
	// is a control surface, and three lines of explanation pushed
	// the last control below the fold.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// Only the conditions scroll. The tools entry and Reset stay pinned
	// to the bottom, so a panel with more facets than room can never put
	// the way out below the fold — which is what a short window did.
	// TODO(mygo 1.0): .MaxHeight(controls) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// No search field here. The sidebar has one of its own, in the row
	// above this panel's trigger, and a second field filtering the same
	// list was two answers to one question — with the worse one inside a
	// popup that has to be opened first.
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .MinHeight(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): .MinHeight(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// sidebarFacet draws one grouped choice list: its heading, then its options in
	// rows of the facet's own width.
	// The facet is one or more rows of choices, and a row with the current value on it
	// carries the lens. A facet whose options do not fit one line is several rows, and
	// only the row holding the choice gets a lens — see lensControl.
	// A pick names a row and a place in it; the facet's options are one list, so the
	// row's offset in it is added back here.
	// Pinning never selects a session or modifies its runtime. A failed local save
	// leaves the old ordering in place and explains why the action did not stick.
	// inventoryTitle is the heading of the list, which is a different noun for each
	// inventory because each holds a different thing.
	core.Bucket]bool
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
	return store.SidebarPreferences{Source: n.source.Peek(), Query: n.query, Filter: n.filter, Drafts: n.drafts.Peek(), Pinned: n.pinned.Peek(), Sort: n.sort, Location: n.location, PaneType: n.paneType, Grouping: n.grouping, Origin: n.origin}
}
func sidebarStateFromPreferences(p store.SidebarPreferences) sidebarState {
	return sidebarState{source: ui.NewSignal(p.Source), query: p.Query, filter: p.Filter, drafts: ui.NewSignal(p.Drafts), pinned: ui.NewSignal(p.Pinned), panel: ui.NewSignal(false), sort: p.Sort, location: p.Location, paneType: p.PaneType, grouping: p.Grouping, origin: p.Origin}
}
func (a *App) restoreSidebarPreferences() {
	if a.settings == nil {
		return
	}
	saved := a.settings.Get().Sidebar
	for kind := inventoryKind(0); kind < inventoryCount; kind++ {
		a.inventoryFilters[kind] = sidebarStateFromPreferences(saved[sidebarPreferenceKey(kind)])
	}
	a.sidebarNav = a.inventoryFilters[a.inventory.Get()]
}
func (a *App) saveSidebarPreferences(sourceChanged bool) {
	if a.settings == nil {
		return
	}
	key := sidebarPreferenceKey(a.inventory.Get())
	previous := a.settings.Get().Sidebar[key]
	prefs := sidebarPreferencesOf(a.sidebarNav)
	if !sourceChanged {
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
	if a.inventory.Peek() == inventoryHerdr {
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
func (a *App) nextNeeds() {
	keys := a.needsSessions()
	if len(keys) == 0 {
		a.toast(S("sidebar.noNeeds"))
		return
	}
	next := keys[0]
	for i, k := range keys {
		if a.hasSel.Get() && k == a.selected.Get() {
			next = keys[(i+1)%len(keys)]
			break
		}
	}
	a.screen.Set(ScreenChat)
	a.open(next)
	if !a.hasSel.Get() || a.selected.Get() != next {
		return
	}
	a.resetSidebarFilters()
	if a.inventory.Get() == inventoryHerdr {
		if pane, ok := a.session(); ok {
			delete(a.collapsedWorkspaces, workspaceKey{source: pane.Source, id: pane.Workspace})
		}
	} else {
		delete(a.sidebarNav.collapsed, core.BucketNeedsYou)
	}
	for i, item := range a.sidebarItems() {
		if !item.header && item.row.Session.Key() == next {
			a.sidebarList.ScrollTo(i, style.Start)
			break
		}
	}
	a.refresh()
}
func (a *App) sidebarControls() {
	a.resolveWorkspaceSource()
	status := a.sidebarFilterStatus()
	active := a.sidebarFiltersActive()
	ui.Row().Style(style.Padding(Space8, Space16, Space12, Space16), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		ui.Text(a.inventoryTitle()).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.MaxLines(1))
		matchedText, totalText, countLabel := "", "", ""
		if active {
			matchedText = fmt.Sprint(status.matched)
			totalText = "/ " + fmt.Sprint(status.total)
			countLabel = fmt.Sprintf(S("sidebar.countLabel"), fmt.Sprintf("%d / %d", status.matched, status.total))
		}
		matchedInk, totalInk := a.headingCountInks()
		ui.Row().Style(style.Gap(Space4), style.Align(style.Center)).Role(ui.RoleText).Label(countLabel).Children(func() {
			ui.Text(matchedText).Style(style.FontSize(FontLabel), style.TextColor(matchedInk), style.MaxLines(1)).AccessHidden(true)
			ui.Text(totalText).Style(style.FontSize(FontLabel), style.TextColor(totalInk), style.MaxLines(1)).AccessHidden(true)
		})
		ui.Spacer()
		a.sourceScope()
		trigger := bareIconSquare("filter", S("sidebar.filtersLabel"), a.actionSize()).Tooltip(S("sidebar.filtersLabel")).Expanded(a.sidebarNav.panel.Peek())
		if a.sidebarNav.refocusFilters {
			trigger.Focus()
			a.sidebarNav.refocusFilters = false
		}
		trigger.OnClick(func() {
			a.sidebarNav.panel.Set(!a.sidebarNav.panel.Peek())
		})
		a.sidebarFilterPanel(trigger)
	})
}
func (a *App) headingCountInks() (matched, total style.Color) {
	return a.pal.Text2, a.pal.Text3
}
func (a *App) sourceScope() {
	// The sources come and go as connections do: this one control is remade
	// with them, so a second source's filter appears without remaking the
	// heading around it and losing the focus in it.
	ui.Dynamic(func() {
		a.rev.Get()
		a.sourceScopeBody(a.locationConnections())
	})
}

func (a *App) sourceScopeBody(conns []*client.Conn) {
	c := ui.Current()
	if len(conns) <= 1 {
		if len(conns) == 1 {
			ui.Text(view.SourceLabel(conns[0].Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(1))
		}
		return
	}
	sel := ui.SelectBase(a.sidebarNav.source)
	label := S("sidebar.allSources")
	if a.sidebarNav.source.Peek() != "" {
		label = a.sourceName(a.sidebarNav.source.Peek())
	}
	sel.Trigger.Label(S("sidebar.sourceFilter")).Style(style.Padding(0, Space8), style.Radius(RadiusPill), style.NoShrink(true), style.MinWidth(0), style.MinHeight(a.actionSize())).Children(func() {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
			ui.Icon(icon("chevron-down")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3))
		})
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(style.Padding(Space4), style.Radius(RadiusControl), style.Overflow(style.Clip))
		a.popoverSurface(panel)
		_, height := windowSize(c)
		ui.ScrollView().Key("source-filter-options").Style(style.MaxHeight(min(float32(360), height/2))).Children(func() {
			option := func(id core.SourceID, name string) {
				item := sel.Item(id).Label(name).Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.MinHeight(a.tapMin()))
				a.popoverItem(item, false, false)
				item.Children(func() {
					ui.Text(name).Style(style.FontSize(12), style.TextColor(a.pal.Text), style.MaxLines(1))
				})
			}
			if a.inventory.Peek() != inventoryHerdr {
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
						a.label(section.title(), a.pal.Text3).Style(style.Padding(Space8, Space12))
						heading = true
					}
					option(conn.Source.ID, view.SourceLabel(conn.Source))
				}
			}
		})
	})
	ui.Watch(func() core.SourceID {
		return a.sidebarNav.source.Get()
	}, func(v, _ core.SourceID) {
		if a.sidebarList != nil {
			a.sidebarList.ScrollTo(0, style.Start)
		}
		a.saveSidebarPreferences(true)
	})
}
func (a *App) sidebarFilterPanel(trigger ui.Element) {
	c := ui.Current()
	w, h := windowSize(c)
	if wide() {
		w = a.sidebarWidth
	}
	n := &a.sidebarNav
	kind := a.inventory.Peek()
	surface := sidebarSurfaceFor(kind, n)
	before := sidebarPreferencesOf(*n)
	triggerBottom := trigger.Bounds().Y + trigger.Bounds().H
	room := h - triggerBottom - 3*Space8
	controls := min(h*.74, max(120, room-140))
	ui.PopoverBase(trigger, n.panel, func(panel ui.Element) {
		panel.Style(style.Width(w-2*Space16), style.Margin(Space4, 0, 0, 0), style.Radius(RadiusPanel), style.Overflow(style.Clip))
		a.popoverSurface(panel)
		ui.Column().Children(func() {
			ui.Column().Style(style.Gap(Space4), style.Padding(Space12, Space12, Space8, Space12)).Children(func() {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					title := S("sidebar.filtersShort")
					if kind == inventoryHerdr {
						title = S("sidebar.filtersAndGrouping")
					}
					ui.Text(title).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
					bareIconSquare("close", S("action.dismiss"), a.actionSize()).OnClick(func() {
						n.panel.Set(false)
						n.refocusFilters = true
					})
				})
				if surface.note != "" {
					note := S(surface.note)
					ui.Text(note).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.SingleLine(true), style.Ellipsis("…")).Tooltip(note)
				}
			})
			ui.ScrollView().Key("sidebar-filter-controls").Style(style.MaxHeight(controls)).Children(func() {
				ui.Column().Style(style.Gap(Space8), style.Padding(0, Space12, Space12, Space12)).Children(func() {
					for _, section := range surface.sections {
						if section.facet != nil {
							if value := a.facetValue(kind, section.facet.label); value != nil {
								a.sidebarFacet(*section.facet, value)
							}
							continue
						}
						if len(section.toggles) == 0 {
							continue
						}
						ui.Row().Style(style.Gap(Space8), style.Radius(RadiusCard), style.Padding(Space4, Space8)).Material(a.pal.controlGlass()).Children(func() {
							for _, toggle := range section.toggles {
								ui.Checkbox(toggle.flag, S(toggle.key)).Key("filter-"+toggle.key).Style(style.Grow(1), style.FontSize(12), style.MinHeight(a.actionSize()))
								ui.Watch(func() bool {
									return toggle.flag.Get()
								}, func(v, _ bool) {
									if a.sidebarList != nil {
										a.sidebarList.ScrollTo(0, style.Start)
									}
								})
							}
						})
					}
					if surface.group != nil {
						a.sidebarFacet(*surface.group, &n.grouping)
					}
				})
			})
			ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Padding(0, Space12, Space8, Space12)).Children(func() {
				tools := bareIconSquare("more", S("sidebar.filterTools"), a.actionSize())
				tools.PopoverMenuButton(func(m *ui.Menu) {
					if kind != inventoryHerdr {
						m.Item(S("drafts.title")).OnClick(func() {
							n.panel.Set(false)
							a.openDrafts()
						})
					}
				}, a.glassMenu())
				ui.Spacer()
				active := a.sidebarFiltersActive()
				a.button(S("sidebar.filterReset")).Style(style.FontSize(12), style.MinHeight(a.actionSize())).Disabled(!active).OnClick(func() {
					a.resetSidebarFilters()
				})
			})
		})
	})
	ui.Watch(func() bool {
		return n.panel.Get()
	}, func(v, wasOpen bool) {
		// The watch runs once as it is made: a panel that closes asks for
		// the filters back, one that was never open does not.
		if !v && wasOpen {
			n.refocusFilters = true
		}
	})
	if sidebarPreferencesOf(*n) != before {
		a.saveSidebarPreferences(false)
	}
}
func (a *App) sidebarFacet(facet sidebarFacet, value *int) {
	perRow := max(1, facet.perRow)
	ui.Column().Style(style.Gap(Space8)).Role(ui.RoleRadioGroup).Label(S(facet.label)).Children(func() {
		a.label(S(facet.label), a.pal.Text3)
		var rows []lensRow
		for start := 0; start < len(facet.options); start += perRow {
			end := min(len(facet.options), start+perRow)
			options := facet.options[start:end]
			row := lensRow{key: "facet-" + facet.label + "-" + itoa(start), selected: -1}
			for i, option := range options {
				row.options = append(row.options, lensOption{key: option.key, label: S(option.key)})
				if *value == option.value {
					row.selected = i
				}
			}
			rows = append(rows, row)
		}
		a.lensControl(rows, func(row, option int) {
			at := row * perRow
			if at+option < len(facet.options) {
				*value = facet.options[at+option].value
				if a.sidebarList != nil {
					a.sidebarList.ScrollTo(0, style.Start)
				}
			}
		})
	})
}
func (a *App) togglePinned(k core.SessionKey) {
	if err := a.local.Update(k, func(st *store.SessionLocal) {
		st.Pinned = !st.Pinned
	}); err != nil {
		a.toastErr(S("sidebar.pinSaveFailed") + " " + err.Error())
		return
	}
	a.refresh()
}
func (a *App) inventoryTitle() string {
	switch a.inventory.Peek() {
	case inventoryHerdr:
		return S("sidebar.panes")
	case inventoryHistory:
		return S("sidebar.history")
	}
	return S("sidebar.sessionsTitle")
}
