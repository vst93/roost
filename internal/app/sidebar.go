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
	query := strings.ToLower(strings.TrimSpace(a.sidebarNav.query))
	for i := range groups {
		kept := groups[i].Rows[:0]
		for _, row := range groups[i].Rows {
			s := row.Session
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
			text := s.Title + " " + s.Cwd + " " + s.Agent + " " + a.sourceName(s.Source)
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
				label = a.sourceName(a.sidebarNav.source)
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
				option := func(id core.SourceID, name string) {
					item := sel.Item(id).Padding(7, 9).Radius(5)
					if item.Highlighted() {
						item.Background(a.pal.Selected)
					}
					item.Children(func() { ui.Text(c, name).FontSize(12).TextColor(a.pal.Text).MaxLines(1) })
				}
				option("", S("sidebar.allSources"))
				for _, conn := range conns {
					// IDs disambiguate sources with the same display name.
					option(conn.Source.ID, view.SourceLabel(conn.Source)+" · "+string(conn.Source.ID))
				}
			})
			if sel.Trigger.Changed() {
				a.sidebarList.ScrollTo(0, ui.Start)
			}
		}
		in := ui.TextInput(c, &a.sidebarNav.query).Label(S("sidebar.filter")).
			Placeholder(S("sidebar.filterHint")).Grow(1).FontSize(12)
		if in.Changed() {
			a.sidebarList.ScrollTo(0, ui.Start)
		}
		if ui.Segmented(c, &a.sidebarNav.filter, S("sidebar.all"), S("bucket.needsYou"),
			S("bucket.working"), S("sidebar.unread")).FontSize(10.5).Changed() {
			a.sidebarList.ScrollTo(0, ui.Start)
		}
		if ui.Checkbox(c, &a.sidebarNav.drafts, S("sidebar.hasDraft")).FontSize(11).Changed() {
			a.sidebarList.ScrollTo(0, ui.Start)
		}
		if n := len(a.needsSessions()); n > 0 {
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
