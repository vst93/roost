package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

type sidebarFilterStatus struct {
	matched, listed int
	currentExcluded bool
}

func (a *App) sidebarFiltersActive() bool {
	n := a.sidebarNav
	return (a.inventory != inventoryHerdr && n.source != "") || n.group != "" || strings.TrimSpace(n.query) != "" ||
		n.filter != filterAll || n.drafts || n.pinned || n.location != locationAll || n.paneType != paneAll ||
		// A view other than the default one is a choice the person made, so the
		// way back to the default has to be offered.
		(a.inventory != inventoryHerdr && n.origin != originPeople)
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
	status.currentExcluded = currentListed && !currentMatches
	return status
}

func (a *App) sidebarFilterSummary(c *ui.Context, short bool) {
	active := a.sidebarFiltersActive()
	status := a.sidebarFilterStatus()
	count := fmt.Sprintf(S("sidebar.filterCount"), status.matched, status.listed)
	// Keep this one sibling even when inactive. Inserting a status line beside
	// the filter controls would change their native ancestry/keyboard focus.
	ui.Column(c.Key("sidebar-filter-summary")).Hidden(!short && !active).Gap(Space4).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			if short {
				extra := 0
				if strings.TrimSpace(a.sidebarNav.query) != "" {
					extra++
				}
				if a.sidebarNav.filter != filterAll {
					extra++
				}
				if a.sidebarNav.drafts {
					extra++
				}
				if a.sidebarNav.pinned {
					extra++
				}
				label := S("groups.moreFilters")
				if a.sidebarNav.expandedFilters {
					label = S("groups.lessFilters")
				}
				if extra > 0 {
					label += fmt.Sprintf(" · %d", extra)
				}
				if a.button(c, label).Label(S("groups.toggleFilters")).FontSize(11).Grow(1).Clicked() {
					a.sidebarNav.expandedFilters = !a.sidebarNav.expandedFilters
				}
			}
			if active {
				text := count
				if short {
					text = fmt.Sprintf("%d / %d", status.matched, status.listed)
				}
				e := ui.Text(c, text).Label(count).FontSize(11).TextColor(a.pal.Text2)
				if !short {
					e.Grow(1)
				}
				if a.button(c, S("sidebar.clearShort")).Label(S("sidebar.clearFilters")).FontSize(11).Clicked() {
					a.resetSidebarFilters()
				}
			}
		})
		if active && status.currentExcluded && a.sidebarFiltersActive() {
			ui.Text(c, S("sidebar.currentFiltered")).FontSize(11).TextColor(a.pal.Text2).Wrap()
		}
	})
}
