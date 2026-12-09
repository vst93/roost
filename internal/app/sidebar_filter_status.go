package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/view"
)

type sidebarFilterStatus struct {
	// matched is how many rows this window's conditions leave.
	matched int
	// listed is how many rows the window holds for this inventory.
	listed int
	// total is how many the sources say their listings hold, which can be more
	// than listed when a listing is read in pages. It is the number the heading
	// shows when nothing is narrowed: "there are this many", not "this page
	// holds this many".
	total           int
	currentExcluded bool
}

// Count one local session projection before/after filtering, not visible virtual
// rows or the server's inventory. Collapsed buckets still contribute matches.
func (a *App) sidebarFilterStatus() sidebarFilterStatus {
	var status sidebarFilterStatus
	groups := a.inventoryGroups(a.groups())
	currentListed, currentMatches := false, false
	for _, group := range groups {
		status.listed += len(group.Rows)
		for _, row := range group.Rows {
			if a.hasSel && row.Session.Key() == a.selected {
				currentListed = true
			}
		}
	}
	for _, group := range a.filterSidebarGroups(groups) {
		status.matched += len(group.Rows)
		for _, row := range group.Rows {
			if a.hasSel && row.Session.Key() == a.selected {
				currentMatches = true
			}
		}
	}
	status.total = a.inventoryTotal(groups)
	status.currentExcluded = currentListed && !currentMatches
	return status
}

// inventoryTotal is how many sessions the sources say this inventory holds.
//
// A listing is read in pages, and a source's own total counts the sessions it
// filtered to — the conversations a person started, not the scheduled runs it
// left out. So the heading says that number, and falls back to the rows this
// window actually holds when a source cannot say: an invented total is worse
// than a page's length, which is at least true about what is on screen.
func (a *App) inventoryTotal(groups []view.Group) int {
	listed := 0
	for _, group := range groups {
		listed += len(group.Rows)
	}
	total := 0
	for _, conn := range a.client.Conns() {
		if inventoryOf(conn.Source.Kind) != a.inventory {
			continue
		}
		if n, ok := a.client.ListTotalOf(conn.Source.ID); ok {
			total += n
		}
	}
	// Never report fewer than the rows on screen: a stale total would make the
	// list look like it is hiding rows it is drawing.
	return max(total, listed)
}

func (a *App) sidebarFilterSummary(c *ui.Context, short bool) {
	active := a.sidebarFiltersActive()
	status := a.sidebarFilterStatus()
	count := fmt.Sprintf(S("sidebar.filterCount"), status.matched, status.total)
	// Keep this one sibling even when inactive. Inserting a status line beside
	// the filter controls would change their native ancestry/keyboard focus.
	// Same 16-point gutter as the header row and the footer: without it the
	// strip was drawn at the pane's edge and its first glyph was clipped.
	ui.Column(c.Key("sidebar-filter-summary")).Padding(0, Space16).Hidden(!short && !active).Gap(Space4).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			if short {
				if a.button(c, a.moreFiltersLabel()).Label(S("groups.toggleFilters")).FontSize(11).
					Grow(1).Clicked() {
					a.sidebarNav.expandedFilters = !a.sidebarNav.expandedFilters
				}
			}
			if active {
				text := count
				if short {
					text = fmt.Sprintf("%d / %d", status.matched, status.total)
				}
				ui.Text(c, text).Label(count).FontSize(11).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
				if a.button(c, S("sidebar.clearShort")).Label(S("sidebar.clearFilters")).FontSize(11).Clicked() {
					a.resetSidebarFilters()
				}
			}
		})
		if active && status.currentExcluded {
			ui.Text(c, S("sidebar.currentFiltered")).FontSize(11).TextColor(a.pal.Text2).Wrap()
		}
	})
}

// moreFiltersLabel says how many conditions are set, counted from this
// inventory's own surface rather than from three hard-coded fields. A count that
// included a condition the panel cannot show was the reason the number and the
// panel disagreed after switching inventories.
func (a *App) moreFiltersLabel() string {
	label := S("groups.moreFilters")
	if a.sidebarNav.expandedFilters {
		label = S("groups.lessFilters")
	}
	if extra := a.activeFilterCount(); extra > 0 {
		label += fmt.Sprintf(" · %d", extra)
	}
	return label
}

// activeFilterCount is how many conditions are narrowing the list, one per
// condition rather than one per field: "has draft" and "pinned" are two, and a
// status choice is one.
func (a *App) activeFilterCount() int {
	kind := a.inventory
	n := a.sidebarNav
	count := 0
	if strings.TrimSpace(n.query) != "" {
		count++
	}
	defaults := surfaceDefaults(kind)
	for _, facet := range sidebarSurfaceFor(kind, &n).facets() {
		if facet.label == "sidebar.groupBy" {
			if n.grouping != groupNone {
				count++
			}
			continue
		}
		if a.facetCurrent(kind, facet) != defaults[facet.label] {
			count++
		}
	}
	for _, toggle := range sidebarSurfaceFor(kind, &n).toggles() {
		if *toggle.flag {
			count++
		}
	}
	if kind != inventoryHerdr {
		if n.group != "" {
			count++
		}
		if n.source != "" {
			count++
		}
	}
	return count
}
