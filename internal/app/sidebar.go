package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"slices"
	"sort"
	"strings"
)

type sidebarState struct {
	// sources are the chosen hosts/tools for this inventory. An empty slice
	// means every source, so clearing the last chip returns to the full list.
	sources        *ui.Signal[[]core.SourceID]
	query          string
	querySig       *ui.Signal[string]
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
	//   - herdr starts in the runtime's own arrangement (workspace, tab, pane) and
	//     lays the person's local order over it (see herdr_order.go). A pane has no
	//     conversation timestamp to sort by, so there is no sort facet: what a
	//     person changes is the arrangement itself, by dragging. herdrItems sorts
	//     the filtered rows by the runtime's keys and then applies the local order,
	//     so the grouping is a view over one ordered list.
	//   - Hermes and History are conversation lists, ordered by when they last had
	//     something to say. History adds the tool's name as a tie-break so two files
	//     saved in the same second stay grouped by the tool that wrote them.
	// nextNeeds walks all sources, not just the visible/expanded filtered rows.
	// Opening something unfolds whatever held it. A herdr list holds workspaces
	// and nothing else, so there is one key to clear; the other inventories keep
	// their sections.
	// The heading names what this inventory holds. "Conversations", "Panes"
	// and "History" are three different things; using one word for all three
	// made the switch look like a filter rather than a change of subject.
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
	// Nothing is drawn on the trigger when conditions are set. The heading
	// already says what they did ("1 / 6"), which is the stronger statement;
	// a dot counting the conditions would be the same fact in a weaker form,
	// and that is what the banner under the heading was before it went.
	// headingCountInks are the two inks the heading's count uses. What the list
	// shows and what the conditions hide are not the same information, so they are
	// not the same ink; naming the pair here keeps the view from drifting into two
	// unrelated colours.
	// sourceScope is the only range entry. A single source is a static label: a
	// dropdown that cannot change anything is noise, and each row already says
	// which source it belongs to.
	// The popover edits the live list. Escape, the close button and outside clicks
	// keep the choices, while Reset clears only the conditions this inventory
	// actually offers.
	//
	// The controls are generated from sidebarSurfaceFor, so the panel cannot offer a
	// condition the inventory does not filter on, and a facet cannot be drawn
	// against the wrong field: the surface names each facet, and the value is looked
	// up from the facet rather than passed in positionally.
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
	// What this list is, on one line under the title. The same three
	// controls mean different things in the three inventories, and
	// saying which is cheaper than making the person infer it from
	// the result count. It is a caption, not a paragraph: the panel
	// is a control surface, and three lines of explanation pushed
	// the last control below the fold.
	// Only the conditions scroll. The tools entry and Reset stay pinned
	// to the bottom, so a panel with more facets than room can never put
	// the way out below the fold — which is what a short window did.
	// No search field here. The sidebar has one of its own, in the row
	// above this panel's trigger, and a second field filtering the same
	// list was two answers to one question — with the worse one inside a
	// popup that has to be opened first.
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

// A sidebarState zero value carries no signals: tests build one by setting
// just the fields they care about. These helpers read the zero value as the
// default, so such a state behaves like a fresh list.
func peekSignal[T any](s *ui.Signal[T]) T {
	var zero T
	if s == nil {
		return zero
	}
	return s.Peek()
}

func getSignal[T any](s *ui.Signal[T]) T {
	var zero T
	if s == nil {
		return zero
	}
	return s.Get()
}

func newSourcesSignal(ids []core.SourceID) *ui.Signal[[]core.SourceID] {
	return ui.NewSignalFunc(slices.Clone(ids), slices.Equal)
}

// sourceInScope reports whether id is shown by the chosen sources: an empty
// choice is every source.
func sourceInScope(selected []core.SourceID, id core.SourceID) bool {
	return len(selected) == 0 || slices.Contains(selected, id)
}

// multiSourceShown reports whether the current scope draws more than one
// connection, so a herdr row can say which host it came from.
func (a *App) multiSourceShown() bool {
	selected := peekSignal(a.sidebarNav.sources)
	if len(selected) > 1 {
		return true
	}
	if len(selected) == 1 {
		return false
	}
	return len(a.inventoryConnections()) > 1
}

func rowsHaveMultipleSources(rows []view.Row) bool {
	first := core.SourceID("")
	for _, row := range rows {
		if first == "" {
			first = row.Session.Source
			continue
		}
		if row.Session.Source != first {
			return true
		}
	}
	return false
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
	return store.SidebarPreferences{Sources: slices.Clone(peekSignal(n.sources)), Query: n.query, Filter: n.filter, Drafts: peekSignal(n.drafts), Pinned: peekSignal(n.pinned), Sort: n.sort, Location: n.location, PaneType: n.paneType, Grouping: n.grouping, Origin: n.origin}
}
func sidebarStateFromPreferences(p store.SidebarPreferences) sidebarState {
	// Older files stored one source in Source; read it as a one-source choice.
	sources := slices.Clone(p.Sources)
	if len(sources) == 0 && p.Source != "" {
		sources = []core.SourceID{p.Source}
	}
	return sidebarState{sources: newSourcesSignal(sources), query: p.Query, querySig: ui.NewSignal(p.Query), filter: p.Filter, drafts: ui.NewSignal(p.Drafts), pinned: ui.NewSignal(p.Pinned), panel: ui.NewSignal(false), sort: p.Sort, location: p.Location, paneType: p.PaneType, grouping: p.Grouping, origin: p.Origin}
}

func sidebarPreferencesEqual(x, y store.SidebarPreferences) bool {
	x.Source, y.Source = "", ""
	return x.Query == y.Query && x.Filter == y.Filter && x.Drafts == y.Drafts && x.Pinned == y.Pinned &&
		x.Sort == y.Sort && x.Location == y.Location && x.PaneType == y.PaneType &&
		x.Grouping == y.Grouping && x.Origin == y.Origin && slices.Equal(x.Sources, y.Sources)
}

// ensureSidebarSignals fills in the signals a hand-built sidebarState (the way
// tests make one) leaves nil, so reading or writing them is safe.
func (a *App) ensureSidebarSignals() {
	if a.sidebarNav.panel == nil {
		a.sidebarNav.panel = ui.NewSignal(false)
	}
	if a.sidebarNav.sources == nil {
		a.sidebarNav.sources = newSourcesSignal(nil)
	}
	if a.sidebarNav.querySig == nil {
		a.sidebarNav.querySig = ui.NewSignal(a.sidebarNav.query)
	}
	if a.sidebarNav.drafts == nil {
		a.sidebarNav.drafts = ui.NewSignal(false)
	}
	if a.sidebarNav.pinned == nil {
		a.sidebarNav.pinned = ui.NewSignal(false)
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
	if a.inventory == nil {
		// A bare App, as tests build one, has no inventory signal until
		// initSignals runs; the default list is the hermes one.
		a.sidebarNav = a.inventoryFilters[inventoryHermes]
		return
	}
	if !a.inventoryVisible(a.inventory.Get()) {
		choices := a.inventoryChoices()
		if len(choices) > 0 {
			a.inventory.Set(choices[0])
		}
	}
	a.sidebarNav = a.inventoryFilters[a.inventory.Get()]
}
func (a *App) saveSidebarPreferences(sourceChanged bool) {
	if a.settings == nil {
		return
	}
	key := sidebarPreferenceKey(a.inventory.Get())
	previous := a.settings.Get().Sidebar[key]
	if len(previous.Sources) == 0 && previous.Source != "" {
		previous.Sources = []core.SourceID{previous.Source}
		previous.Source = ""
	}
	prefs := sidebarPreferencesOf(a.sidebarNav)
	if !sourceChanged {
		prefs.Sources = slices.Clone(previous.Sources)
	}
	if sidebarPreferencesEqual(prefs, previous) {
		return
	}
	if err := a.settings.Update(func(s *store.Settings) {
		if sidebarPreferencesEqual(prefs, store.SidebarPreferences{}) {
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
	if a.sidebarList != nil {
		for i, item := range a.sidebarItems() {
			if !item.header && item.row.Session.Key() == next {
				a.sidebarScrollAnchor = sidebarItemKey(item)
				a.sidebarList.ScrollTo(i, style.Start)
				break
			}
		}
	}
	a.refresh()
}
func (a *App) sidebarToolbar(kind inventoryKind) {
	a.ensureSidebarSignals()
	a.resolveWorkspaceSource()
	padH, gap := Space12, Space8
	if a.phone() {
		// The phone row is tighter at both ends so the search field keeps more
		// of the width beside its controls.
		padH, gap = Space8, Space4
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(Space4, padH, Space4, padH), style.Gap(gap), style.Align(style.Center)).Children(func() {
		a.sidebarSearchField(kind)
		if a.phone() {
			// A phone's top row keeps only the controls a person presses while
			// reading or narrowing the list: the search field, alerts when there
			// are any, and the filter. Creating a session and recent searches are
			// occasional, so they live in one overflow menu instead of taking the
			// width the search field needs.
			if n := len(a.client.Asks()); n > 0 {
				a.glassIconSquare("alert", S("requests.title"), a.actionSize()).Tooltip(fmt.Sprintf(S("requests.count"), n)).OnClick(func() {
					a.openRequests()
				})
			} else if n := len(a.needsSessions()); n > 0 {
				a.glassIconSquare("alert", S("sidebar.nextNeedsLabel"), a.actionSize()).Tooltip(fmt.Sprintf(S("sidebar.nextNeeds"), n)).OnClick(func() {
					a.nextNeeds()
				})
			}
			a.sidebarFilterButton()
			a.sidebarPhoneOverflow(kind)
			return
		}
		if kind == inventoryHermes && len(a.client.Creatable()) > 0 {
			a.glassIconSquare("plus", S("header.new"), a.actionSize()).OnClick(func() {
				a.openNewChat()
			})
		}
		if kind == inventoryHerdr {
			from := a.newTerminalTarget()
			if a.workspaceCreator(from.Source) != nil {
				a.glassIconSquare("plus", S("workspace.new"), a.actionSize()).Disabled(a.creatingTerminal).OnClick(func() {
					a.createWorkspace(from)
				})
			}
		}
		if n := len(a.client.Asks()); n > 0 {
			a.glassIconSquare("alert", S("requests.title"), a.actionSize()).Tooltip(fmt.Sprintf(S("requests.count"), n)).OnClick(func() {
				a.openRequests()
			})
		} else if n := len(a.needsSessions()); n > 0 {
			a.glassIconSquare("alert", S("sidebar.nextNeedsLabel"), a.actionSize()).Tooltip(fmt.Sprintf(S("sidebar.nextNeeds"), n)).OnClick(func() {
				a.nextNeeds()
			})
		}
		a.sidebarFilterButton()
	})
}

// sidebarFilterButton is the one filter trigger, shared by the desktop row and
// the phone row: the panel opens under the control it belongs to, which is why
// its last painted place is kept.
func (a *App) sidebarFilterButton() {
	trigger := a.glassIconSquare("filter", S("sidebar.filtersLabel"), a.actionSize()).Tooltip(S("sidebar.filtersLabel")).Expanded(a.sidebarNav.panel)
	trigger.Draw(func(_ *ui.Painter, r ui.Rect) {
		a.filterTrigger = r
	})
	if a.sidebarNav.refocusFilters {
		trigger.Focus()
		a.sidebarNav.refocusFilters = false
	}
	trigger.OnClick(func() {
		a.sidebarNav.panel.Set(!a.sidebarNav.panel.Peek())
	})
	a.sidebarFilterPanel(trigger)
}

// sidebarPhoneOverflow holds the list actions a phone's top row does not show
// inline: creating a session (or a workspace), and the recent searches that on
// desktop sit inside the search field.
func (a *App) sidebarPhoneOverflow(kind inventoryKind) {
	more := a.glassIconSquare("more", S("header.more"), a.actionSize()).Tooltip(S("header.more"))
	more.PopoverMenuButton(func(m *ui.Menu) {
		added := false
		if kind == inventoryHermes && len(a.client.Creatable()) > 0 {
			m.Item(S("header.new")).OnClick(func() {
				a.openNewChat()
			})
			added = true
		}
		if kind == inventoryHerdr {
			from := a.newTerminalTarget()
			if a.workspaceCreator(from.Source) != nil {
				m.Item(S("workspace.new")).Disabled(a.creatingTerminal).OnClick(func() {
					a.createWorkspace(from)
				})
				added = true
			}
		}
		if history := a.sidebarSearch.history; len(history) > 0 {
			if added {
				m.Separator()
			}
			added = true
			for i, entry := range history {
				if i >= 5 {
					break
				}
				entry := entry
				m.Item(entry).OnClick(func() {
					a.setSidebarQuery(entry)
					if a.sidebarSearchFieldEl != nil {
						a.sidebarSearchFieldEl.Focus()
					}
					a.refresh()
				})
			}
			m.Item(S("sidebar.clearSearchHistory")).OnClick(func() {
				a.clearSidebarSearchHistory()
				a.refresh()
			})
		}
		// The desktop reaches these from the keyboard and the hover menus; a
		// phone has neither, so the list's overflow menu carries them.
		if added {
			m.Separator()
		}
		if kind != inventoryHerdr {
			m.Item(S("drafts.title")).OnClick(func() {
				a.openDrafts()
			})
		}
		m.Item(S("queues.title")).OnClick(func() {
			a.openQueues()
		})
		m.Item(S("menu.refreshAll")).OnClick(func() {
			a.refreshing.Set(true)
			a.refreshAllSources()
		})
		m.Item(S("help.title")).OnClick(func() {
			a.openShortcutHelp()
		})
	}, a.glassMenu())
}

func (a *App) sidebarControls() {
	a.ensureSidebarSignals()
	if a.phone() && len(a.inventoryConnections()) <= 1 && !a.sidebarFiltersActive() {
		// On a phone the source name and an inactive count say nothing: the
		// list starts directly under the search row and gains the strip.
		return
	}
	// The scope row sits under the glass toolbar with the same inner inset as
	// the toolbar's content (Space16 gutter + Space4 control padding): the
	// source name lines up with the search icon, and the count with the right
	// edge of the action glyphs. It is a quiet 24-point strip, not a second
	// toolbar, so the list starts close beneath it.
	ui.Row().Style(style.Width(style.Fill), style.Padding(Space4, Space16), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		a.sourceScope()
		// The count is what the conditions leave of the list, so it follows
		// the revision: a filter chosen anywhere in the window is read here.
		ui.Dynamic(func() {
			a.rev.Get()
			status := a.sidebarFilterStatus()
			active := a.sidebarFiltersActive()
			matchedText, totalText, countLabel := "", "", ""
			if active {
				matchedText = fmt.Sprint(status.matched)
				totalText = "/ " + fmt.Sprint(status.total)
				countLabel = fmt.Sprintf(S("sidebar.countLabel"), fmt.Sprintf("%d / %d", status.matched, status.total))
			}
			matchedInk, totalInk := a.headingCountInks()
			ui.Row().Style(style.Gap(Space4), style.Padding(0, Space4), style.Align(style.Center), style.MinHeight(max(Space24, a.tapMin()))).Role(ui.RoleText).Label(countLabel).Children(func() {
				ui.Text(matchedText).Style(style.FontSize(FontLabel), style.TextColor(matchedInk), style.MaxLines(1)).AccessHidden(true)
				ui.Text(totalText).Style(style.FontSize(FontLabel), style.TextColor(totalInk), style.MaxLines(1)).AccessHidden(true)
			})
		})
	})
}
func (a *App) headingCountInks() (matched, total style.Color) {
	return a.pal.Text2, a.pal.Text3
}
func (a *App) sourceScope() {
	// Rebuild the chips only when the connection set really changes: a
	// periodic list refresh must not replace them under a press.
	ui.DynamicOn(func() string {
		a.rev.Get()
		conns := a.inventoryConnections()
		settings := a.settings.Get()
		var b strings.Builder
		for _, conn := range conns {
			fmt.Fprintf(&b, "%s|%s|%d|%v|", conn.Source.ID, view.SourceLabel(conn.Source), sourceSection(settings, conn.Source), conn.State)
		}
		return b.String()
	}, func(_ string) {
		a.sourceScopeBody(a.inventoryConnections())
	})
}

// sourceScopeBody is the host/tool scope under the search row: a static name
// when there is only one source, a row of toggle chips on desktop, and one
// compact multi-select button on a phone where a wrapped chip row would take
// too much of the window. Chips are multi-select: a source can be added or
// removed without opening a menu, and an empty choice means every source.
func (a *App) sourceScopeBody(conns []*client.Conn) {
	if len(conns) == 0 {
		return
	}
	if len(conns) == 1 {
		ui.Row().Style(style.Grow(1), style.MinHeight(max(Space24, a.tapMin())), style.Padding(0, Space4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			ui.Text(view.SourceLabel(conns[0].Source)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
		})
		return
	}
	if a.phone() {
		a.sourceScopePicker(conns)
		return
	}
	a.sourceScopeChips(conns)
}

// sourceScopeTexts names the scope control for the inventory it belongs to:
// hosts in herdr, tools in History, sources in Hermes.
func sourceScopeTexts(kind inventoryKind) (label, all string) {
	switch kind {
	case inventoryHerdr:
		return S("sidebar.hostFilter"), S("sidebar.allHosts")
	case inventoryHistory:
		return S("sidebar.toolFilter"), S("sidebar.allTools")
	}
	return S("sidebar.sourceFilter"), S("sidebar.allSources")
}

func (a *App) sourceScopeChips(conns []*client.Conn) {
	n := &a.sidebarNav
	selected := func() []core.SourceID {
		return slices.Clone(getSignal(n.sources))
	}
	chosen := func(id core.SourceID) func() bool {
		return func() bool {
			return slices.Contains(selected(), id)
		}
	}
	chip := func(key, label string, on func() bool, tip string, click func()) ui.Element {
		b := ui.ButtonBase().Key(key).Label(label).Role(ui.RoleCheckBox).Checked(on)
		b.Style(
			style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center),
			style.Padding(0, Space8), style.Radius(RadiusPill), style.NoShrink(true),
			style.MinHeight(max(Space24, a.tapMin())), style.MaxWidth(168), style.MinWidth(0),
			ui.Animate(colourTransition()),
			style.Dynamic(func() style.Attr {
				if on() {
					return style.Of(style.Background(a.pal.AccentTint), style.Hover(style.Background(a.pal.AccentTint)))
				}
				return style.Of(style.Background(style.Transparent), style.Hover(style.Background(a.pal.hoverWash())))
			}),
		).FocusRing(true).Tooltip(tip).OnClick(click)
		b.Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.FixedLineHeight(16), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0),
				style.TextColor(func() style.Color {
					if on() {
						return a.pal.AccentText
					}
					return a.pal.Text2
				}))
		})
		return b
	}
	label, allText := sourceScopeTexts(a.inventory.Peek())
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Wrap(true), style.Align(style.Center)).Role(ui.RoleGroup).Label(label).Children(func() {
		chip("source-chip-all", S("sidebar.all"), func() bool { return len(getSignal(n.sources)) == 0 }, allText, func() {
			a.setSidebarSources(nil)
		})
		settings := a.settings.Get()
		for _, conn := range conns {
			id := conn.Source.ID
			name := view.SourceLabel(conn.Source)
			tip := name + " · " + sourceSection(settings, conn.Source).title()
			chip("source-chip-"+string(id), name, chosen(id), tip, func() {
				a.toggleSidebarSource(id)
			})
		}
	})
}

// sourceScopePicker is the phone's compact multi-select: one trigger naming
// the current choice, opening a list whose rows stay open while several are
// toggled, as a checklist rather than a one-shot menu.
func (a *App) sourceScopePicker(conns []*client.Conn) {
	c := ui.Current()
	n := &a.sidebarNav
	open := ui.NewSignal(false)
	label, allText := sourceScopeTexts(a.inventory.Peek())
	trigger := ui.ButtonBase().Key("source-filter-trigger").Label(label).Style(
		style.Grow(1), style.MinWidth(0), style.Padding(0, Space4), style.Radius(RadiusPill),
		style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		style.MinHeight(max(Space24, a.tapMin())),
	).FocusRing(true)
	trigger.Children(func() {
		ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text(func() string {
				ids := getSignal(n.sources)
				if len(ids) == 0 {
					return allText
				}
				names := make([]string, 0, len(ids))
				for _, id := range ids {
					names = append(names, a.sourceName(id))
				}
				return strings.Join(names, ", ")
			}).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			ui.Icon(icon("chevron-down")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3), style.NoShrink(true))
		})
	})
	trigger.OnClick(func() {
		open.Set(!open.Peek())
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(style.Padding(Space4), style.Radius(RadiusControl), style.Overflow(style.Clip))
		a.popoverSurface(panel)
		_, height := windowSize(c)
		ui.ScrollView().Key("source-filter-options").Style(style.MaxHeight(min(float32(360), height/2))).Children(func() {
			row := func(key, label string, on func() bool, click func()) {
				item := ui.ButtonBase().Key(key).Label(label).Role(ui.RoleCheckBox).Checked(on)
				item.Style(
					style.Width(style.Fill), style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(Space8),
					style.Padding(Space8, Space12), style.Radius(RadiusControl), style.MinHeight(a.tapMin()),
					ui.Animate(colourTransition()),
					style.Dynamic(func() style.Attr {
						if on() {
							return style.Of(style.Background(a.pal.AccentTint), style.Hover(style.Background(a.pal.AccentTint)))
						}
						return style.Of(style.Hover(style.Background(a.pal.hoverWash())))
					}),
				).FocusRing(true).OnClick(click)
				item.Children(func() {
					ui.Text(func() string {
						if on() {
							return "✓"
						}
						return ""
					}).Style(style.Width(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
					ui.Text(label).Style(style.FontSize(12), style.TextColor(func() style.Color {
						if on() {
							return a.pal.AccentText
						}
						return a.pal.Text
					}), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
				})
			}
			row("source-option-all", allText, func() bool { return len(getSignal(n.sources)) == 0 }, func() {
				a.setSidebarSources(nil)
			})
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
					id := conn.Source.ID
					row("source-option-"+string(id), view.SourceLabel(conn.Source), func() bool {
						return slices.Contains(getSignal(n.sources), id)
					}, func() {
						a.toggleSidebarSource(id)
					})
				}
			}
		})
	})
}

// setSidebarSources replaces the host/tool scope for this inventory, resets
// the reading position, and persists the choice to this inventory only.
func (a *App) setSidebarSources(ids []core.SourceID) {
	a.ensureSidebarSignals()
	next := slices.Clone(ids)
	if len(next) == 0 {
		next = nil
	}
	if slices.Equal(a.sidebarNav.sources.Peek(), next) {
		return
	}
	a.sidebarNav.sources.Set(next)
	a.sidebarScrollAnchor = ""
	if a.sidebarList != nil {
		a.sidebarList.ScrollTo(0, style.Start)
	}
	a.saveSidebarPreferences(true)
}

// toggleSidebarSource adds id to or removes it from the scope. The stored
// order follows the connection list; choosing every chip is still a choice of
// those sources, while All clears the choice.
func (a *App) toggleSidebarSource(id core.SourceID) {
	a.ensureSidebarSignals()
	cur := slices.Clone(a.sidebarNav.sources.Peek())
	if slices.Contains(cur, id) {
		cur = slices.DeleteFunc(cur, func(x core.SourceID) bool { return x == id })
	} else {
		cur = append(cur, id)
	}
	conns := a.inventoryConnections()
	next := make([]core.SourceID, 0, len(cur))
	for _, conn := range conns {
		if slices.Contains(cur, conn.Source.ID) {
			next = append(next, conn.Source.ID)
		}
	}
	a.setSidebarSources(next)
}

func (a *App) sidebarFilterPanel(trigger ui.Element) {
	a.ensureSidebarSignals()
	c := ui.Current()
	winW, h := windowSize(c)
	w := min(float32(400), winW-2*Space8)
	if w < 240 {
		w = max(200, winW-2*Space8)
	}
	n := &a.sidebarNav
	kind := a.inventory.Peek()
	surface := sidebarSurfaceFor(kind, n)
	before := sidebarPreferencesOf(*n)
	// The panel is as tall as the room under its trigger, and where that
	// trigger is is known as it paints: the body below asks when it opens.
	room := func() float32 {
		bottom := a.filterTrigger.Y + a.filterTrigger.H
		if bottom <= 0 {
			bottom = h * .18
		}
		return h - bottom - 3*Space8
	}
	ui.PopoverBase(trigger, n.panel, func(panel ui.Element) {
		panel.Style(style.Width(w), style.Margin(Space4, 0, 0, 0), style.Radius(RadiusPanel), style.Overflow(style.Clip))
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
			ui.ScrollView().Key("sidebar-filter-controls").Style(style.MaxHeight(func() float64 {
				return float64(min(h*.74, max(120, room()-140)))
			})).Children(func() {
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
									a.sidebarScrollAnchor = ""
									if a.sidebarList != nil {
										a.sidebarList.ScrollTo(0, style.Start)
									}
									a.saveSidebarPreferences(false)
									a.refresh()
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
	if !sidebarPreferencesEqual(sidebarPreferencesOf(*n), before) {
		a.saveSidebarPreferences(false)
	}
}
func (a *App) sidebarFacet(facet sidebarFacet, value *int) {
	perRow := max(1, facet.perRow)
	ui.Column().Style(style.Gap(Space8)).Role(ui.RoleRadioGroup).Label(S(facet.label)).Children(func() {
		a.label(S(facet.label), a.pal.Text3)
		selectedIndex := -1
		for i, option := range facet.options {
			if *value == option.value {
				selectedIndex = i
				break
			}
		}
		// One signal for the whole facet, shared by every wrapped row: moving
		// the choice across rows clears the old row's highlight and animates
		// the new row's lens, and a reset clears whichever row was selected.
		shared := ui.NewSignal(selectedIndex)
		ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
			idx := -1
			for i, option := range facet.options {
				if *value == option.value {
					idx = i
					break
				}
			}
			if shared.Peek() != idx {
				shared.Set(idx)
			}
		})
		var rows []lensRow
		for start := 0; start < len(facet.options); start += perRow {
			end := min(len(facet.options), start+perRow)
			options := facet.options[start:end]
			row := lensRow{key: "facet-" + facet.label + "-" + itoa(start), selected: -1, shared: shared, offset: start}
			for i, option := range options {
				row.options = append(row.options, lensOption{key: option.key, label: S(option.key)})
				if *value == option.value {
					row.selected = i
				}
			}
			rows = append(rows, row)
		}
		a.lensControl(rows, func(row, option int) {
			if option < 0 {
				return
			}
			at := row*perRow + option
			if at < 0 || at >= len(facet.options) {
				return
			}
			if *value == facet.options[at].value {
				return
			}
			*value = facet.options[at].value
			shared.Set(at)
			a.sidebarScrollAnchor = ""
			if a.sidebarList != nil {
				a.sidebarList.ScrollTo(0, style.Start)
			}
			// The choice is a preference and narrows the list: both the
			// file and the heading hear about it now, not on some later
			// rebuild that may never come.
			a.saveSidebarPreferences(false)
			a.refresh()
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
