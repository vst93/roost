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

// The sidebar order is the safe one by default. "Recent activity" keeps the
// same three buckets and only re-orders rows inside them.
const (
	sortPriority = iota
	sortRecent
)

func (a *App) sortedGroups(groups []view.Group) []view.Group {
	if a.sidebarNav.sort != sortRecent {
		return groups
	}
	for i := range groups {
		rows := groups[i].Rows
		sort.SliceStable(rows, func(x, y int) bool {
			return rows[x].Session.Updated.After(rows[y].Session.Updated)
		})
	}
	return groups
}

func (a *App) filteredGroups() []view.Group {
	return a.filterSidebarGroups(a.sortedGroups(a.groups()))
}

func (a *App) filterSidebarGroups(groups []view.Group) []view.Group {
	localGroups := a.localGroups().All()
	query := strings.ToLower(strings.TrimSpace(a.sidebarNav.query))
	for i := range groups {
		kept := groups[i].Rows[:0]
		for _, row := range groups[i].Rows {
			s := row.Session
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
			text := row.Title + " " + s.Title + " " + s.Cwd + " " + s.Agent + " " + a.sourceName(s.Source) + " " + string(s.Source) + " " + groupNames(localGroups, s.Key())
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
	a.sidebarNav.source = ""
	a.sidebarNav.query = ""
	a.sidebarNav.filter = filterAll
	a.sidebarNav.drafts = false
	a.sidebarNav.pinned = false
	a.sidebarNav.group = ""
	a.sidebarList.ScrollTo(0, ui.Start)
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
	a.resetSidebarFilters()
	delete(a.sidebarNav.collapsed, core.BucketNeedsYou)
	a.screen = ScreenChat
	a.open(next)
	for i, item := range a.sidebarItems() {
		if !item.header && item.row.Session.Key() == next {
			a.sidebarList.ScrollTo(i, ui.Start)
			break
		}
	}
	a.refresh()
}

func (a *App) sidebarControls(c *ui.Context) {
	conns := a.client.Conns()
	if a.sidebarNav.source != "" {
		if _, ok := a.client.Conn(a.sidebarNav.source); !ok {
			a.sidebarNav.source = ""
		}
	}
	status := a.sidebarFilterStatus()
	ui.Column(c).Padding(Space8, Space16, Space12, Space16).Gap(Space8).Children(func() {
		// This is the navigation heading, not another toolbar label: the icon,
		// title and count establish that the list below is the primary workspace.
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon("sessions")).Size(16, 16).TextColor(a.pal.AccentText)
			ui.Text(c, S("sidebar.sessionsTitle")).FontSize(15).Bold().TextColor(a.pal.Text)
			ui.Spacer(c)
			count := status.listed
			if a.sidebarFiltersActive() {
				count = status.matched
			}
			ui.Text(c, fmt.Sprint(count)).FontSize(11).TextColor(a.pal.Text3)
		})
		// Range and filters form one navigation rail. The range stays quiet when
		// there is only one source; filters get the stronger control treatment
		// because they change the inventory's meaning rather than its decoration.
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			a.sourceScope(c, conns)
			trigger := ui.ButtonBase(c).Label(S("sidebar.filtersLabel")).Tooltip(S("sidebar.filtersLabel")).
				Padding(0, Space8).Gap(Space4).MinHeight(a.tapMin()).Radius(RadiusPill)
			if a.sidebarFiltersActive() || a.sidebarNav.panel {
				trigger.Background(a.pal.Selected)
			} else {
				trigger.Background(a.pal.Elevated.Alpha(0.48))
			}
			if trigger.Hovered() || trigger.Pressed() {
				trigger.Background(a.pal.Hover)
			}
			if a.sidebarNav.refocusFilters {
				trigger.Focus()
				a.sidebarNav.refocusFilters = false
			}
			trigger.Children(func() {
				ui.Icon(c, icon("more")).Size(13, 13).TextColor(a.pal.Text2)
				ui.Text(c, S("sidebar.filtersShort")).FontSize(11).TextColor(a.pal.Text2)
				if a.sidebarFiltersActive() {
					ui.Text(c, fmt.Sprint(status.matched)).FontSize(10).Bold().TextColor(a.pal.AccentText)
				}
			})
			if trigger.Clicked() {
				a.sidebarNav.panel = !a.sidebarNav.panel
			}
		})
		a.sidebarFilterPanel(c)
		a.sidebarFilterSummary(c, false)
	})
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
	sel.Trigger.Label(S("sidebar.sourceFilter")).Padding(Space8, Space8).Radius(RadiusControl).
		MinHeight(a.tapMin()).
		Background(a.pal.Elevated).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(11).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
			ui.Icon(c, icon("chevron-down")).Size(10, 10).TextColor(a.pal.Text3)
		})
	})
	sel.Popup(func(panel ui.Element) {
		a.pal.Elevation(panel.Padding(Space4).Radius(RadiusControl).Background(a.pal.Elevated))
		_, height := c.Size()
		ui.Scroll(c.Key("source-filter-options")).MaxHeight(min(float32(360), height/2)).Children(func() {
			option := func(id core.SourceID, name string) {
				item := sel.Item(id).Label(name).Padding(Space8, Space12).Radius(RadiusControl).MinHeight(a.tapMin())
				if item.Highlighted() {
					item.Background(a.pal.Selected)
				}
				display := name
				if id != "" {
					display = string(id) + " · " + a.sourceName(id)
				}
				item.Children(func() { ui.Text(c, display).FontSize(12).TextColor(a.pal.Text).MaxLines(1) })
			}
			option("", S("sidebar.allSources"))
			settings := a.settings.Get()
			for _, section := range []settingsSection{settingsLocal, settingsRemote, settingsAdvanced} {
				heading := false
				for _, conn := range conns {
					if sourceSection(settings, conn.Source) != section {
						continue
					}
					if !heading {
						a.label(c, section.title(), a.pal.Text3).Padding(Space8, Space12)
						heading = true
					}
					option(conn.Source.ID, view.SourceLabel(conn.Source)+" · "+string(conn.Source.ID))
				}
			}
		})
	})
	if sel.Trigger.Changed() {
		a.sidebarList.ScrollTo(0, ui.Start)
	}
}

// sidebarFilterPanel holds every filter control. Closed by default; its
// conditions survive closing it, and the summary outside is the only visible
// trace until they are cleared.
func (a *App) sidebarFilterPanel(c *ui.Context) {
	if !a.sidebarNav.panel {
		return
	}
	panel := a.pal.Elevation(ui.Column(c.Key("sidebar-filter-panel")).Gap(Space8).Padding(Space8, Space12).Radius(RadiusControl).
		Background(a.pal.Elevated))
	if panel.Shortcut(0, ui.KeyEscape) {
		// Escape closes the panel and hands the focus back to its entry: the
		// panel is the innermost layer of the sidebar.
		a.sidebarNav.panel = false
		a.sidebarNav.refocusFilters = true
		a.refresh()
		return
	}
	panel.Children(func() {
		// The panel is a phone surface too: it opens from the sidebar, which a
		// phone shows full width, so its field, its four segments and its two
		// checkboxes all take the thumb floor. They were 32, 25 and 17 points
		// — the panel was the one place the "every phone control is 44" rule
		// had never been applied, because the gate never opened it.
		in := a.textInput(c, &a.sidebarNav.query).Label(S("sidebar.filter")).
			Placeholder(S("sidebar.filterHint")).Grow(1).FontSize(12).MinHeight(a.tapMin())
		if in.Changed() {
			a.sidebarList.ScrollTo(0, ui.Start)
		}
		// FillEqually: four labels of different lengths share the panel's
		// width, so the shortest ("All") is still a thumb wide rather than
		// 37 points beside its neighbours.
		if ui.Segmented(c, &a.sidebarNav.filter, S("sidebar.all"), S("bucket.needsYou"),
			S("bucket.working"), S("sidebar.unread")).FontSize(11).FillEqually().
			MinHeight(a.segmentedHeight()).Changed() {
			a.sidebarList.ScrollTo(0, ui.Start)
		}
		ui.Row(c).Gap(Space12).Children(func() {
			if ui.Checkbox(c.Key("filter-drafts"), &a.sidebarNav.drafts, S("sidebar.hasDraft")).FontSize(11).MinHeight(a.tapMin()).Changed() {
				a.sidebarList.ScrollTo(0, ui.Start)
			}
			if ui.Checkbox(c.Key("filter-pinned"), &a.sidebarNav.pinned, S("sidebar.pinnedOnly")).FontSize(11).MinHeight(a.tapMin()).Changed() {
				a.sidebarList.ScrollTo(0, ui.Start)
			}
		})
		sortLabel := S("sidebar.sortPriority")
		if a.sidebarNav.sort == sortRecent {
			sortLabel = S("sidebar.sortRecent")
		}
		if a.button(c, S("sidebar.sort")+": "+sortLabel).Label(S("sidebar.sortLabel")).FontSize(11).Clicked() {
			if a.sidebarNav.sort == sortRecent {
				a.sidebarNav.sort = sortPriority
			} else {
				a.sidebarNav.sort = sortRecent
			}
			a.sidebarList.ScrollTo(0, ui.Start)
		}
		// Drafts and the old groups are both local-state views, so they live
		// with the filters rather than in the default header.
		if a.button(c, S("drafts.short")).Label(S("drafts.title")).FontSize(11).Clicked() {
			a.openDrafts()
		}
		if a.button(c, S("groups.legacyShort")).Label(S("groups.legacyLabel")).FontSize(11).Clicked() {
			k := core.SessionKey{}
			if a.hasSel {
				k = a.selected
			}
			a.openGroupManager(k)
		}
	})
}

// sidebarPanelClear drops the filter conditions only: the range, the panel
// state and the selected conversation stay as they are.
func (a *App) sidebarPanelClear() {
	a.sidebarNav.query = ""
	a.sidebarNav.filter = filterAll
	a.sidebarNav.drafts = false
	a.sidebarNav.pinned = false
	a.sidebarNav.group = ""
	a.sidebarList.ScrollTo(0, ui.Start)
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
