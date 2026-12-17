package app

import (
	"strings"

	"github.com/vst93/roost/internal/view"
)

type sidebarFilterStatus struct {
	matched         int
	listed          int
	total           int
	currentExcluded bool
}

func (a *App) sidebarFilterStatus() sidebarFilterStatus {
	a.ensureSidebarSignals()
	var status sidebarFilterStatus
	groups := a.inventoryGroups(a.groups())
	currentListed, currentMatches := false, false
	for _, group := range // matched is how many rows this window's conditions leave.
	// listed is how many rows the window holds for this inventory.
	// total is how many the sources say their listings hold, which can be more
	// than listed when a listing is read in pages. It is the number the heading
	// shows when nothing is narrowed: "there are this many", not "this page
	// holds this many".
	// Count one local session projection before/after filtering, not visible virtual
	// rows or the server's inventory. Collapsed buckets still contribute matches.
	// inventoryTotal is how many sessions the sources say this inventory holds.
	//
	// A listing is read in pages, and a source's own total counts the sessions it
	// filtered to — the conversations a person started, not the scheduled runs it
	// left out. So the heading says that number, and falls back to the rows this
	// window actually holds when a source cannot say: an invented total is worse
	// than a page's length, which is at least true about what is on screen.
	// Never report fewer than the rows on screen: a stale total would make the
	// list look like it is hiding rows it is drawing.
	groups {
		status.listed += len(group.Rows)
		for _, row := range group.Rows {
			if a.hasSel.Peek() && row.Session.Key() == a.selected.Peek() {
				currentListed = true
			}
		}
	}
	if strings.TrimSpace(a.sidebarNav.query) != "" {
		results := a.sidebarSearchResultItems()
		status.matched = len(results)
		for _, it := range results {
			if a.hasSel.Peek() && it.row.Session.Key() == a.selected.Peek() {
				currentMatches = true
			}
		}
	} else {
		for _, group := range a.filterSidebarGroups(groups) {
			status.matched += len(group.Rows)
			for _, row := range group.Rows {
				if a.hasSel.Peek() && row.Session.Key() == a.selected.Peek() {
					currentMatches = true
				}
			}
		}
	}
	status.total = a.inventoryTotal(groups)
	status.currentExcluded = currentListed && !currentMatches
	return status
}
func (a *App) inventoryTotal(groups []view.Group) int {
	listed := 0
	for _, group := range groups {
		listed += len(group.Rows)
	}
	total := 0
	for _, conn := range a.client.Conns() {
		if inventoryOf(conn.Source.Kind) != a.inventory.Peek() {
			continue
		}
		if n, ok := a.client.ListTotalOf(conn.Source.ID); ok {
			total += n
		}
	}
	return max(total, listed)
}
