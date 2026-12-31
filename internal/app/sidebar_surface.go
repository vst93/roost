package app

import (
	"github.com/egoist/mygo/ui"
	"strings"

	"github.com/egoist/mygo/style"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The three inventories are not the same list with different labels, and their
// controls should not pretend they are.
//
//   - Hermes is a source of conversations: a person's chats, plus the runs a
//     schedule, a webhook or a tool started. It has drafts, pins, and a state
//     that only it reports (blocked on an approval).
//   - herdr is a live terminal workspace: panes ordered by workspace, tab and
//     split, some of them agents and some of them shells. There are no drafts to
//     filter on, but a task workspace is marked by herdr's own workspace
//     metadata, so a person's own panes and a task's agent can be told apart;
//     the useful axes are pane kind, workspace origin, grouping and the
//     runtime's own order.
//   - History is a read-only archive: saved files from pi, Codex and Claude
//     Code, grouped by the tool that wrote them. Nothing is running, nothing can
//     be answered, and the useful axes are tool, project and age.
//
// So the panel is described by a table rather than by a chain of
// `if inventory != inventoryHerdr` at every control. One row of the table is one
// inventory's whole filter surface: what it can filter on, how it groups, how it
// sorts, and what a reset means. Adding a control means adding it to the
// inventories that can answer it, and the code that draws it stays one function.

// sidebarFacet is one group of choices in the filter panel.
type sidebarFacet struct {
	// label is the facet's heading message key.
	label string
	// options are the choices, in display order. Each is a message key and the
	// value it sets; the value is what the filter code switches on.
	options []sidebarOption
	// perRow is how many choices share a line. A facet with two long choices
	// reads better as two rows than as one cramped one.
	perRow int
}

// sidebarOption is one choice of a facet.
type sidebarOption struct {
	key   string
	value int
}

// sidebarSurface is everything the panel offers for one inventory.
type sidebarSurface struct {
	// sections are the panel's blocks, in display order. A facet is a group of
	// choices; the toggles are one row of checkboxes. Ordering them together is
	// what lets the most-used condition sit near the top of a short panel
	// instead of below everything else.
	sections []sidebarSection
	// group is the grouping facet, when the inventory can group its rows.
	group *sidebarFacet
	// note explains what this inventory's list is, in one line. It is what
	// keeps the same three controls from meaning three different things
	// without saying so.
	note string
}

// sidebarSection is one block of the panel: either a facet or the toggles.
type sidebarSection struct {
	facet   *sidebarFacet
	toggles []sidebarToggle
}

// sidebarToggle is a boolean filter shown as a checkbox.
type sidebarToggle struct {
	key  string
	flag *ui.Signal[bool]
}

// Status facet values, shared by the inventories that have a status.
const (
	statusAny = iota
	statusNeeds
	statusWorking
	statusQuiet
	statusUnread
)

// Order facet values. A single set, interpreted per inventory: "oldest" is the
// inverse of the default, and "name" is alphabetical.
const (
	orderDefault = iota
	orderOldest
	orderName
)

// Grouping facet values.
const (
	groupNone = iota
	groupWorkspace
	groupPaneType
	groupStatus
	groupTool
	groupProject
	groupSource
)

// Scope facet values (local vs remote).
const (
	scopeAny = iota
	scopeLocal
	scopeRemote
)

// Origin facet values, Hermes only.
const (
	originPeople = iota
	originAll
	originAutomated
)

// Pane facet values, herdr only.
const (
	paneAny = iota
	paneChat
	paneShell
)

// sidebarSurfaceFor is the one place that decides what an inventory's panel
// offers. It is a pure function of the inventory and the current state, so a
// test can ask what the panel will contain without drawing it.
func sidebarSurfaceFor(kind inventoryKind, n *sidebarState) sidebarSurface {
	// The surface hands out the state's toggle signals, so a state built as a
	// literal with just the fields a caller cares about still gets live ones.
	if n.pinned == nil {
		n.pinned = ui.NewSignal(false)
	}
	facet := func(f sidebarFacet) sidebarSection { return sidebarSection{facet: &f} }
	switch kind {
	case inventoryHerdr:
		return sidebarSurface{
			note: "sidebar.noteHerdr",
			sections: []sidebarSection{
				facet(sidebarFacet{label: "sidebar.paneType", perRow: 3, options: []sidebarOption{
					{"sidebar.all", paneAny}, {"sidebar.agents", paneChat}, {"sidebar.shells", paneShell},
				}}),
				// Task workspaces are filterable because the scheduler marks them
				// in herdr itself (workspace metadata, with the label prefix as a
				// fallback). People is the default, matching Hermes: a person's own
				// panes are what the list is for, and tasks are one choice away.
				facet(sidebarFacet{label: "sidebar.origin", perRow: 3, options: []sidebarOption{
					{"sidebar.originPeople", originPeople}, {"sidebar.originTasks", originAutomated}, {"sidebar.all", originAll},
				}}),
				// There is no order facet here, and that is the point: a live list
				// has nothing to sort by. A pane has no conversation timestamp, and
				// its name is whatever program is running in it this second. What a
				// person changes is the arrangement itself, by dragging a row; the
				// order is Roost's own, laid over the runtime's (herdr_order.go), and
				// the grouping is a view over it.
			},
			// Three shapes of one list: flat, by workspace, by kind. Each keeps the
			// runtime's order inside it, so a drag lands where a person pointed.
			group: &sidebarFacet{label: "sidebar.groupBy", perRow: 4, options: []sidebarOption{
				{"sidebar.groupNone", groupNone}, {"sidebar.groupWorkspace", groupWorkspace},
				{"sidebar.groupPaneType", groupPaneType}, {"sidebar.groupSource", groupSource},
			}},
		}
	case inventoryHistory:
		return sidebarSurface{
			note: "sidebar.noteHistory",
			sections: []sidebarSection{
				facet(sidebarFacet{label: "sidebar.sort", perRow: 3, options: []sidebarOption{
					{"sidebar.sortRecent", orderDefault}, {"sidebar.sortOldest", orderOldest}, {"sidebar.sortName", orderName},
				}}),
			},
			group: &sidebarFacet{label: "sidebar.groupBy", perRow: 3, options: []sidebarOption{
				{"sidebar.groupNone", groupNone}, {"sidebar.groupTool", groupTool}, {"sidebar.groupProject", groupProject},
			}},
		}
	default:
		return sidebarSurface{
			note: "sidebar.noteHermes",
			sections: []sidebarSection{
				facet(sidebarFacet{label: "sidebar.filterStatus", perRow: 5, options: []sidebarOption{
					{"sidebar.all", statusAny}, {"bucket.needsYou", statusNeeds},
					{"bucket.working", statusWorking}, {"sidebar.quiet", statusQuiet},
					{"sidebar.unread", statusUnread},
				}}),
				// The two conditions a person reaches for most often sit above
				// the rest: a draft waiting and a pin. Below them are the range
				// and order choices, which change less often.
				{toggles: []sidebarToggle{
					{"sidebar.pinnedOnly", n.pinned},
				}},
				facet(sidebarFacet{label: "sidebar.origin", perRow: 3, options: []sidebarOption{
					{"sidebar.originPeople", originPeople}, {"sidebar.originAutomated", originAutomated}, {"sidebar.all", originAll},
				}}),
				facet(sidebarFacet{label: "sidebar.sort", perRow: 3, options: []sidebarOption{
					{"sidebar.sortRecent", orderDefault}, {"sidebar.sortOldest", orderOldest}, {"sidebar.sortName", orderName},
				}}),
			},
			group: &sidebarFacet{label: "sidebar.groupBy", perRow: 2, options: []sidebarOption{
				{"sidebar.groupNone", groupNone}, {"sidebar.groupStatus", groupStatus},
			}},
		}
	}
}

// facets lists the surface's facets, in order, without the toggles. It is what
// the reset and the active check iterate over.
func (s sidebarSurface) facets() []sidebarFacet {
	out := make([]sidebarFacet, 0, len(s.sections)+1)
	for _, section := range s.sections {
		if section.facet != nil {
			out = append(out, *section.facet)
		}
	}
	if s.group != nil {
		out = append(out, *s.group)
	}
	return out
}

// toggles lists every checkbox the surface offers, in order.
func (s sidebarSurface) toggles() []sidebarToggle {
	var out []sidebarToggle
	for _, section := range s.sections {
		out = append(out, section.toggles...)
	}
	return out
}

// facetValue reads the current value of one facet out of the navigation state.
// The facets share the state's three integer slots by meaning rather than by
// index: status, order and scope each have one field, and which facet writes it
// depends on the inventory. That is why the panel is generated from the surface
// instead of listing controls: a facet cannot be drawn against the wrong field.
func (a *App) facetValue(kind inventoryKind, label string) *int {
	n := &a.sidebarNav
	switch label {
	case "sidebar.filterStatus":
		return &n.filter
	case "sidebar.sort":
		return &n.sort
	case "sidebar.location":
		return &n.location
	case "sidebar.origin":
		return &n.origin
	case "sidebar.paneType":
		return &n.paneType
	}
	return nil
}

// facetCurrent reports the value one facet holds, for the reset button and for
// tests that ask what the panel shows without drawing it.
func (a *App) facetCurrent(kind inventoryKind, facet sidebarFacet) int {
	if v := a.facetValue(kind, facet.label); v != nil {
		return *v
	}
	return 0
}

// surfaceDefaults is what a reset puts each facet back to. The default is not
// "zero" for every facet: Hermes's list shows the conversations a person
// started, so its origin default is originPeople, and its status default is
// "all" rather than a filtered subset.
func surfaceDefaults(kind inventoryKind) map[string]int {
	return map[string]int{
		"sidebar.filterStatus": statusAny,
		"sidebar.sort":         orderDefault,
		"sidebar.origin":       originPeople,
		"sidebar.paneType":     paneAny,
	}
}

// sidebarFiltersActive reports whether this inventory's list is narrowed. Only
// the conditions this inventory can actually answer count: a stored origin from
// a previous Hermes session must not make the History list claim it is filtered.
func (a *App) sidebarFiltersActive() bool {
	a.ensureSidebarSignals()
	n := a.sidebarNav
	kind := a.inventory.Get()
	if strings.TrimSpace(n.query) != "" {
		return true
	}
	if len(peekSignal(n.sources)) > 0 {
		return true
	}
	surface := sidebarSurfaceFor(kind, &n)
	defaults := surfaceDefaults(kind)
	for _, facet := range surface.facets() {
		if facet.label == "sidebar.groupBy" {
			if n.grouping != groupNone {
				return true
			}
			continue
		}
		if a.facetCurrent(kind, facet) != defaults[facet.label] {
			return true
		}
	}
	for _, toggle := range surface.toggles() {
		if toggle.flag.Peek() {
			return true
		}
	}
	return false
}

// resetSidebarFilters clears this inventory's conditions and nothing else: the
// selection, the draft, the reading position and the other inventories' saved
// choices all stay as they were.
func (a *App) resetSidebarFilters() {
	kind := a.inventory.Get()
	n := &a.sidebarNav
	n.sources.Set(nil)
	n.location = scopeAny
	a.cancelSidebarSearch()
	a.sidebarSearch.hits = nil
	a.sidebarSearch.err = nil
	a.sidebarSearch.capped = false
	a.sidebarSearch.choice = 0
	n.query = ""
	if n.querySig != nil && n.querySig.Peek() != "" {
		n.querySig.Set("")
	}
	surface := sidebarSurfaceFor(kind, n)
	defaults := surfaceDefaults(kind)
	for _, facet := range surface.facets() {
		if v := a.facetValue(kind, facet.label); v != nil {
			*v = defaults[facet.label]
		}
	}
	if surface.group != nil {
		n.grouping = groupNone
	}
	// Toggles this inventory does not offer are cleared too: leaving a stored
	// "pinned only" behind would silently narrow the list the next time the
	// person opened an inventory that does offer it.
	n.pinned.Set(false)
	a.sidebarScrollAnchor = ""
	if a.sidebarList != nil {
		a.sidebarList.ScrollTo(0, style.Start)
	}
	a.saveSidebarPreferences(true)
}

func sidebarRowMatchesQuery(a *App, row view.Row, lower string) bool {
	if lower == "" {
		return true
	}
	s := row.Session
	text := s.WorkspaceLabel + " " + s.TabLabel + " " + row.Title + " " + s.Title + " " +
		s.Cwd + " " + s.Agent + " " + a.sourceName(s.Source) + " " + string(s.Source)
	return strings.Contains(strings.ToLower(text), lower)
}

// filterSidebarGroups applies this inventory's conditions to its rows.
func (a *App) filterSidebarGroups(groups []view.Group) []view.Group {
	return a.filterSidebarGroupsQuery(groups, a.sidebarNav.query)
}

func (a *App) filterSidebarGroupsQuery(groups []view.Group, queryText string) []view.Group {
	kind := a.inventory.Peek()
	n := a.sidebarNav
	query := strings.ToLower(strings.TrimSpace(queryText))
	surface := sidebarSurfaceFor(kind, &n)
	defaults := surfaceDefaults(kind)
	statusFacet := a.facetCurrent(kind, sidebarFacet{label: "sidebar.filterStatus"})
	originFacet := a.facetCurrent(kind, sidebarFacet{label: "sidebar.origin"})
	paneFacet := a.facetCurrent(kind, sidebarFacet{label: "sidebar.paneType"})
	selectedSources := peekSignal(n.sources)
	activeHistoryHost := ""
	if kind == inventoryHistory {
		activeHistoryHost = a.activeHistoryHostID()
	}
	_ = defaults
	_ = surface
	for i := range groups {
		kept := groups[i].Rows[:0]
		for _, row := range groups[i].Rows {
			s := row.Session
			if kind == inventoryHistory && activeHistoryHost != "" && a.historyHostOfSession(s) != activeHistoryHost {
				continue
			}
			if !sourceInScope(selectedSources, s.Source) {
				continue
			}
			if kind == inventoryHerdr {
				if paneFacet == paneChat && s.TerminalOnly || paneFacet == paneShell && !s.TerminalOnly {
					continue
				}
				switch originFacet {
				case originPeople:
					if s.IsTaskWorkspace() {
						continue
					}
				case originAutomated:
					if !s.IsTaskWorkspace() {
						continue
					}
				}
			} else {
				if peekSignal(n.pinned) && !row.Pinned {
					continue
				}
				switch originFacet {
				case originPeople:
					if !s.StartedByPerson() {
						continue
					}
				case originAutomated:
					if s.StartedByPerson() {
						continue
					}
				}
			}
			switch statusFacet {
			case statusNeeds:
				if groups[i].Bucket != core.BucketNeedsYou {
					continue
				}
			case statusWorking:
				if groups[i].Bucket != core.BucketWorking {
					continue
				}
			case statusQuiet:
				if groups[i].Bucket != core.BucketDone {
					continue
				}
			case statusUnread:
				if row.Unread == 0 {
					continue
				}
			}
			if !sidebarRowMatchesQuery(a, row, query) {
				continue
			}
			kept = append(kept, row)
		}
		groups[i].Rows = kept
	}
	return groups
}
