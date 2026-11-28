package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// Sidebar navigation is local to this window. Filtering never changes the
// selected conversation or sends anything to a source.
type sidebarState struct {
	source    core.SourceID
	query     string
	filter    int
	drafts    bool
	pinned    bool
	group     string
	expandedFilters bool
	collapsed map[core.Bucket]bool
}

const (
	filterAll = iota
	filterNeeds
	filterWorking
	filterUnread
)

func (a *App) filteredGroups() []view.Group {
	groups := a.groups()
	localGroups := a.localGroups().All()
	query := strings.ToLower(strings.TrimSpace(a.sidebarNav.query))
	for i := range groups {
		kept := groups[i].Rows[:0]
		for _, row := range groups[i].Rows {
			s := row.Session
			if !groupMatches(localGroups, a.sidebarNav.group, s.Key()) { continue }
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
	ui.Column(c).Padding(0, 12, 8, 12).Gap(7).Children(func() {
		if len(conns) > 1 {
			sel := ui.SelectBase(c, &a.sidebarNav.source)
			label := S("sidebar.allSources")
			if a.sidebarNav.source != "" {
				label = string(a.sidebarNav.source)+" · "+a.sourceName(a.sidebarNav.source)
			}
			sel.Trigger.Label(S("sidebar.sourceFilter")).Padding(6, 8).Radius(6).
				Background(a.pal.Elevated).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(11).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
					ui.Text(c, "▾").FontSize(10).TextColor(a.pal.Text3)
				})
			})
			sel.Popup(func(panel ui.Element) {
				panel.Padding(4).Radius(8).Background(a.pal.Elevated).Border(1, a.pal.Hairline)
				_, height := c.Size()
				ui.Scroll(c.Key("source-filter-options")).MaxHeight(min(float32(360),height/2)).Children(func() {
					option := func(id core.SourceID, name string) {
						item := sel.Item(id).Label(name).Padding(7, 9).Radius(5)
						if item.Highlighted() {
							item.Background(a.pal.Selected)
						}
						display := name
						if id != "" { display = string(id)+" · "+a.sourceName(id) }
						item.Children(func() { ui.Text(c, display).FontSize(12).TextColor(a.pal.Text).MaxLines(1) })
					}
					option("", S("sidebar.allSources"))
					settings := a.settings.Get()
					for _, section := range []settingsSection{settingsLocal, settingsRemote, settingsAdvanced} {
						heading := false
						for _, conn := range conns {
							if sourceSection(settings, conn.Source) != section { continue }
							if !heading { ui.Text(c, section.title()).FontSize(10.5).Bold().TextColor(a.pal.Text3).Padding(6,9); heading=true }
							option(conn.Source.ID, view.SourceLabel(conn.Source)+" · "+string(conn.Source.ID))
						}
					}
				})
			})
			if sel.Trigger.Changed() {
				a.sidebarList.ScrollTo(0, ui.Start)
			}
		}
		a.groupFilter(c)
		_, height := c.Size()
		if height < 600 {
			active := 0
			if strings.TrimSpace(a.sidebarNav.query) != "" { active++ }
			if a.sidebarNav.filter != filterAll { active++ }
			if a.sidebarNav.drafts { active++ }
			if a.sidebarNav.pinned { active++ }
			label := S("groups.moreFilters")
			if a.sidebarNav.expandedFilters { label = S("groups.lessFilters") }
			if active > 0 { label += fmt.Sprintf(" · %d", active) }
			if ui.Button(c, label).Label(S("groups.toggleFilters")).FontSize(11).Clicked() {
				a.sidebarNav.expandedFilters = !a.sidebarNav.expandedFilters
			}
		}
		if height >= 600 || a.sidebarNav.expandedFilters {
			in := ui.TextInput(c, &a.sidebarNav.query).Label(S("sidebar.filter")).
				Placeholder(S("sidebar.filterHint")).Grow(1).FontSize(12)
			if in.Changed() {
				a.sidebarList.ScrollTo(0, ui.Start)
			}
			if ui.Segmented(c, &a.sidebarNav.filter, S("sidebar.all"), S("bucket.needsYou"),
				S("bucket.working"), S("sidebar.unread")).FontSize(10.5).Changed() {
				a.sidebarList.ScrollTo(0, ui.Start)
			}
			ui.Row(c).Gap(12).Children(func() {
				if ui.Checkbox(c.Key("filter-drafts"), &a.sidebarNav.drafts, S("sidebar.hasDraft")).FontSize(11).Changed() {
					a.sidebarList.ScrollTo(0, ui.Start)
				}
				if ui.Checkbox(c.Key("filter-pinned"), &a.sidebarNav.pinned, S("sidebar.pinnedOnly")).FontSize(11).Changed() {
					a.sidebarList.ScrollTo(0, ui.Start)
				}
			})
		}
		if n := len(a.client.Asks()); n > 0 {
			ui.Row(c).Gap(6).Children(func() {
				if ui.Button(c, fmt.Sprintf(S("requests.count"), n)).Label(S("requests.title")).FontSize(11).Grow(1).Clicked() {
					a.openRequests()
				}
				if ui.Button(c, "↓").Width(30).Label(S("sidebar.nextNeedsLabel")).Disabled(len(a.needsSessions()) == 0).Clicked() {
					a.nextNeeds()
				}
			})
		} else if n := len(a.needsSessions()); n > 0 {
			if ui.Button(c, fmt.Sprintf(S("sidebar.nextNeeds"), n)).FontSize(11).
				Label(S("sidebar.nextNeedsLabel")).Clicked() {
				a.nextNeeds()
			}
		}
	})
}

func (a *App) sidebarNoMatches(c *ui.Context) {
	ui.Column(c).Padding(18, 14).Gap(8).Children(func() {
		ui.Text(c, S("sidebar.noMatches")).FontSize(12).TextColor(a.pal.Text2)
		if ui.Button(c, S("sidebar.clearFilters")).Clicked() {
			a.resetSidebarFilters()
		}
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
