package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

const ungroupedFilter = "ungrouped"

type groupManagerState struct {
	target   core.SessionKey
	title    string
	newName  string
	editID   string
	editName string
	removeID string
	err      error
}

func (a *App) localGroups() *store.Groups {
	if a.organization == nil {
		a.organization = store.OpenGroups(filepath.Dir(a.settings.Path()))
	}
	return a.organization
}
func (a *App) openGroupManager(k core.SessionKey) {
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.bookmarkPanel = nil
	a.closePalette()
	a.queueDetail = nil
	d := &groupManagerState{target: k}
	if s, ok := a.client.Session(k); ok {
		d.title = a.sessionTitle(s)
	}
	a.groupManager = d
	a.refresh()
}
func (a *App) closeGroupManager() { a.groupManager = nil; a.refresh() }

func groupError(err error) string {
	switch {
	case errors.Is(err, store.ErrGroupName):
		return S("groups.invalidName")
	case errors.Is(err, store.ErrGroupDuplicate):
		return S("groups.duplicate")
	case errors.Is(err, store.ErrGroupMissing):
		return S("groups.missing")
	default:
		return S("groups.saveFailed")
	}
}
func groupNames(groups []store.SessionGroup, k core.SessionKey) string {
	var names []string
	for _, g := range groups {
		if g.Has(k) {
			names = append(names, g.Name)
		}
	}
	return strings.Join(names, ", ")
}
func groupMatches(groups []store.SessionGroup, filter string, k core.SessionKey) bool {
	if filter == "" {
		return true
	}
	grouped := false
	for _, g := range groups {
		if !g.Has(k) {
			continue
		}
		grouped = true
		if g.ID == filter {
			return true
		}
	}
	return filter == ungroupedFilter && !grouped
}

// The default header no longer offers group filtering: the sources are the
// only range entry. The groups themselves are untouched and stay reachable
// from the filter panel and the session menu.
func (a *App) groupFilter(c *ui.Context) {}

func (a *App) groupManagerView(c *ui.Context) {
	d := a.groupManager
	if d == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Modal().Background(ui.RGBA(0, 0, 0, 0.55))
		back.Children(func() {
			a.overlaySurface(c, ui.Column(c).Width(min(float32(560), w-32)).Height(min(float32(650), h-32)).Padding(16).Gap(Space12).
				Radius(12)).Border(1, a.pal.Hairline).Role(ui.RoleDialog).Label(S("groups.title")).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("groups.title")).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, S("settings.done")).Clicked() {
						a.closeGroupManager()
					}
				})
				ui.Text(c, S("groups.hint")).FontSize(11).TextColor(a.pal.Text2)
				if d.target.ID != "" {
					ui.Text(c, fmt.Sprintf(S("groups.forSession"), d.title)).FontSize(12).TextColor(a.pal.Text)
					ui.Text(c, a.sourceName(d.target.Source)+" · "+string(d.target.Source)+" / "+d.target.ID).FontSize(11).TextColor(a.pal.Text3)
				} else {
					ui.Text(c, S("groups.noTarget")).FontSize(11).TextColor(a.pal.Text3)
				}
				ui.Row(c).Gap(Space8).Children(func() {
					ui.TextInput(c, &d.newName).Label(S("groups.newName")).Placeholder(S("groups.newName")).Grow(1)
					if ui.Button(c, S("groups.create")).Disabled(strings.TrimSpace(d.newName) == "").Clicked() {
						_, d.err = a.localGroups().Create(d.newName)
						if d.err == nil {
							d.newName = ""
						}
					}
				})
				if err := a.localGroups().Err(); err != nil {
					ui.Text(c, S("groups.loadFailed")).FontSize(12).TextColor(a.pal.Blocked)
				}
				if d.err != nil {
					ui.Text(c, groupError(d.err)).FontSize(12).TextColor(a.pal.Blocked)
				}
				groups := a.localGroups().All()
				listed := map[core.SessionKey]bool{}
				for _, s := range a.client.Sessions() {
					listed[s.Key()] = true
				}
				ui.Scroll(c.Key("group-manager-list")).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Gap(Space8).FillWidth().Children(func() {
						if len(groups) == 0 {
							ui.Text(c, S("groups.empty")).FontSize(12).TextColor(a.pal.Text3)
						}
						for _, g := range groups {
							a.groupManagerRow(c, d, g, listed)
						}
					})
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) {
			a.closeGroupManager()
		}
	})
}
func (a *App) groupManagerRow(c *ui.Context, d *groupManagerState, g store.SessionGroup, listed map[core.SessionKey]bool) {
	ui.Column(c.Key(g.ID)).Padding(10, 0).Gap(Space8).BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
		count := 0
		for _, k := range g.Members {
			if listed[k] {
				count++
			}
		}
		if d.target.ID != "" {
			checked := g.Has(d.target)
			if ui.Checkbox(c, &checked, g.Name).Label(S("groups.member") + " · " + g.Name).Changed() {
				d.err = a.localGroups().Assign(g.ID, d.target, checked)
			}
		} else {
			ui.Text(c, g.Name).FontSize(13).Bold().TextColor(a.pal.Text)
		}
		ui.Text(c, fmt.Sprintf(S("groups.counts"), count, len(g.Members))).FontSize(11).TextColor(a.pal.Text3)
		if d.editID == g.ID {
			ui.TextInput(c, &d.editName).Label(S("groups.renameInput")).FillWidth()
			ui.Row(c).Gap(Space8).Wrap().Children(func() {
				if ui.Button(c, S("groups.saveName")).Clicked() {
					d.err = a.localGroups().Rename(g.ID, d.editName)
					if d.err == nil {
						d.editID = ""
					}
				}
				if ui.Button(c, S("settings.cancel")).Clicked() {
					d.editID = ""
					d.err = nil
				}
			})
		} else {
			ui.Row(c).Gap(Space8).Wrap().Children(func() {
				if ui.Button(c, S("groups.rename")).Label(S("groups.rename") + " · " + g.Name).Clicked() {
					d.editID = g.ID
					d.editName = g.Name
					d.removeID = ""
					d.err = nil
				}
				if ui.Button(c, S("groups.remove")).Label(S("groups.remove") + " · " + g.Name).Clicked() {
					d.removeID = g.ID
					d.editID = ""
					d.err = nil
				}
			})
		}
		if d.removeID == g.ID {
			ui.Text(c, S("groups.removeHint")).FontSize(11).TextColor(a.pal.Text2)
			ui.Row(c).Gap(Space8).Wrap().Children(func() {
				if ui.Button(c, S("settings.cancel")).Clicked() {
					d.removeID = ""
				}
				if ui.Button(c, S("groups.confirmRemove")).Label(S("groups.confirmRemove") + " · " + g.Name).Clicked() {
					d.err = a.localGroups().Remove(g.ID)
					if d.err == nil {
						d.removeID = ""
						if a.sidebarNav.group == g.ID {
							a.sidebarNav.group = ""
						}
					}
				}
			})
		}
	})
}
