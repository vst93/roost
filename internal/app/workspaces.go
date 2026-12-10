package app

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The herdr list is a list of workspaces, and the tabs of a workspace are the
// terminal panel's, not the list's.
//
// That is herdr's own shape, and it is two levels because the runtime has two
// levels: a workspace holds tabs, a tab holds panes. Flattening them into one list
// of panes made every tab of every workspace a sibling of every other, which is a
// list nobody's terminal looks like. Worse, it had to invent a grouping to make the
// flat list legible — "Agents" above "Terminals" — and that grouping was this
// window's idea, not herdr's: a person's workspace held a shell beside an agent, and
// the list split them into two sections that the terminal did not have.
//
// So the list holds workspaces, and a workspace is one row whatever is inside it.
// What is inside it is the tab strip above the terminal, which is also herdr's own
// arrangement.
//
// The one thing this window adds is what it already had: the status a workspace's
// panes add up to, and which one is waiting on a person. Those are facts about the
// workspace, not a regrouping of it.

// workspaceRow is one workspace of a herdr connection, as the list draws it.
type workspaceRow struct {
	// key identifies the workspace: its source and its runtime id.
	key workspaceKey
	// label is the workspace's own name.
	label string
	// order is the runtime's own position for it.
	order int
	// rows are the panes inside it, in the runtime's order.
	rows []view.Row
	// focused is true when herdr has this workspace in front.
	focused bool
	// activeTab is the tab herdr shows when this workspace is in front.
	activeTab string
}

// workspaceRows collapses a herdr connection's panes into one row per workspace.
//
// A workspace with no panes cannot happen — herdr makes every workspace with a tab,
// and every tab with a pane — so there is no empty case to invent a row for. The
// order is the runtime's, and the panes inside keep theirs.
func (a *App) workspaceRows(rows []view.Row) []workspaceRow {
	var out []workspaceRow
	index := map[workspaceKey]int{}
	for _, row := range rows {
		s := row.Session
		key := workspaceKey{source: s.Source, id: s.Workspace}
		at, ok := index[key]
		if !ok {
			at = len(out)
			index[key] = at
			out = append(out, workspaceRow{
				key:   key,
				label: s.WorkspaceLabel,
				order: s.WorkspaceOrder,
			})
		}
		out[at].rows = append(out[at].rows, row)
		// The focused workspace is the one herdr has in front: its active tab is
		// the one a person is looking at.
		if row.Session.Tab != "" && row.Session.TabOrder >= 0 {
			out[at].activeTab = row.Session.Tab
		}
	}
	slices.SortStableFunc(out, func(x, y workspaceRow) int {
		return cmp.Compare(x.order, y.order)
	})
	return out
}

// workspaceStatus is what a workspace's panes add up to: the loudest state any of
// them is in, which is the only one worth a mark on a collapsed row.
//
// A workspace with one pane waiting on a person is a workspace that needs a person,
// however quiet the other five are.
func workspaceStatus(rows []view.Row) core.Status {
	best := core.StatusUnknown
	rank := func(s core.Status) int {
		switch core.BucketOf(s) {
		case core.BucketNeedsYou:
			return 3
		case core.BucketWorking:
			return 2
		case core.BucketDone:
			return 1
		}
		return 0
	}
	for _, row := range rows {
		if rank(row.Status) > rank(best) {
			best = row.Status
		}
	}
	return best
}

// workspaceUnread is how many events arrived in a workspace's panes while it was
// not shown.
func workspaceUnread(rows []view.Row) int {
	total := 0
	for _, row := range rows {
		total += row.Unread
	}
	return total
}

// workspaceRowLabel is the accessible name of a workspace row: the name, what is
// inside it, and what it needs.
func (a *App) workspaceRowLabel(w workspaceRow) string {
	label := w.label
	if label == "" {
		label = a.sourceName(w.key.source)
	}
	label += " · " + fmt.Sprintf(S("sidebar.tabsCount"), len(w.rows))
	if status := workspaceStatus(w.rows); status != core.StatusUnknown {
		if bucket := core.BucketOf(status); bucket == core.BucketNeedsYou || bucket == core.BucketWorking {
			label += " · " + S(bucket.Title())
		}
	}
	return label
}

// workspaceItems draws the list as workspaces, one row each.
func (a *App) workspaceItems(rows []view.Row) []sidebarItem {
	var out []sidebarItem
	for _, w := range a.workspaceRows(rows) {
		out = append(out, sidebarItem{wsRow: &w})
	}
	return out
}

// selectWorkspaceRow opens a workspace: its first pane, which is what "go to this
// workspace" means when the tab strip has not chosen one yet.
func (a *App) selectWorkspaceRow(w workspaceRow) {
	if len(w.rows) == 0 {
		return
	}
	a.open(w.rows[0].Session.Key())
}

// workspaceTabs is the tab strip: every tab of the open workspace, in the
// runtime's order, each a control that switches to it.
//
// The strip is where a tab is chosen, because a tab is a thing inside a workspace
// and not a sibling of it. It also carries the workspace's own name, so the strip
// says which workspace it belongs to without the list having to.
func (a *App) workspaceTabs(c *ui.Context, s core.Session) {
	tabs := a.tabsOf(s)
	if len(tabs) < 2 {
		// One tab is not a choice. A strip with a single segment is a label with a
		// click target, and the terminal's own header already names the workspace.
		return
	}
	ui.Row(c).Shrink(0).Gap(Space4).AlignItems(ui.Center).Children(func() {
		for _, tab := range tabs {
			a.workspaceTab(c, s, tab)
		}
	})
}

// workspaceTab is one tab of the strip.
func (a *App) workspaceTab(c *ui.Context, s core.Session, tab workspaceTab) {
	selected := tab.id == s.Tab
	label := tab.label
	if label == "" {
		label = tab.id
	}
	// The role is a tab rather than a button: this is a tab strip, and assistive
	// technology says which one is chosen from the role, not from a colour.
	e := ui.ButtonBase(c).Padding(Space4, Space8).Radius(RadiusControl).Shrink(0).
		MinHeight(a.tapMin()).Label(S("sidebar.tab") + ": " + label).Tooltip(label).
		Role(ui.RoleTab).AccessSelected(selected)
	if selected {
		e.Material(a.pal.controlGlassPressed())
	} else if e.Hovered() {
		e.Material(a.pal.controlGlassHover())
	}
	if e.FocusVisible() {
		e.FocusRing(true)
	}
	e.Children(func() {
		// The tab's own kind is a mark, not a word: a tab running an agent and a
		// tab running a shell are the same kind of thing, and the difference is
		// one glyph.
		if tab.agent != "" {
			if _, known := agentIcon(tab.agent); known {
				agentMark(c, tab.agent, 11)
			} else {
				ui.Icon(c, icon("terminal")).Size(11, 11).TextColor(a.pal.Text3)
			}
		} else {
			ui.Icon(c, icon("terminal")).Size(11, 11).TextColor(a.pal.Text3)
		}
		ink := a.pal.Text2
		if selected {
			ink = a.pal.Text
		}
		ui.Text(c, label).FontSize(FontLabel).TextColor(ink).MaxLines(1)
	})
	if e.Clicked() {
		a.openTab(s, tab)
	}
}

// workspaceTab is one tab of a workspace, as the runtime describes it.
type workspaceTab struct {
	id    string
	label string
	// agent is the agent running in the tab's focused pane, when one is.
	agent string
	// pane is the pane to open: the tab's first, since a tab can hold a split.
	pane string
}

// tabsOf lists the tabs of a session's workspace, in the runtime's order.
//
// It reads them from the panes the window already has rather than asking again: a
// tab with no pane is not a thing herdr makes, and the panes carry the tab's name,
// order and which agent is in it.
func (a *App) tabsOf(s core.Session) []workspaceTab {
	var out []workspaceTab
	seen := map[string]int{}
	for _, other := range a.client.Sessions() {
		if other.Source != s.Source || other.Workspace != s.Workspace || other.Tab == "" {
			continue
		}
		at, ok := seen[other.Tab]
		if !ok {
			seen[other.Tab] = len(out)
			out = append(out, workspaceTab{
				id: other.Tab, label: other.TabLabel, agent: other.Agent, pane: other.ID,
			})
			continue
		}
		// A tab with a split: the agent in any of its panes names the tab.
		if out[at].agent == "" {
			out[at].agent = other.Agent
		}
	}
	slices.SortStableFunc(out, func(x, y workspaceTab) int {
		return cmp.Compare(a.tabOrder(s, x.id), a.tabOrder(s, y.id))
	})
	return out
}

// tabOrder is a tab's runtime position.
func (a *App) tabOrder(s core.Session, tab string) int {
	for _, other := range a.client.Sessions() {
		if other.Source == s.Source && other.Workspace == s.Workspace && other.Tab == tab {
			return other.TabOrder
		}
	}
	return 0
}

// openTab switches to a tab by opening its pane, which is what herdr's own tab
// switch does: a tab is a pane's place, not a separate object to focus.
func (a *App) openTab(from core.Session, tab workspaceTab) {
	if tab.pane == "" || from.Tab == tab.id {
		return
	}
	a.open(core.SessionKey{Source: from.Source, ID: tab.pane})
}

// workspaceListRow is one workspace of the herdr list.
//
// It is the row a person clicks to go somewhere, so it carries what tells two
// workspaces apart: the name herdr gave it, what is inside it, and whether any of
// it needs them. It does not carry the panes themselves — those are the tab strip
// above the terminal, which is where herdr puts them too.
func (a *App) workspaceListRow(c *ui.Context, r ui.ListRow, w workspaceRow, selectedBounds *ui.Rect) {
	selected := a.selectedInWorkspace(w)
	bg := ui.Transparent
	if r.Hovered() {
		bg = a.pal.hoverWash()
	}
	ui.Column(c).Padding(0, Space12).Children(func() {
		e := ui.Column(c).Padding(Space8, Space16).Gap(Space4).Height(RowHeight).Justify(ui.Center).
			Radius(RadiusControl).Transition(colourTransition(c)).
			Focusable().Role(ui.RoleButton).AccessSelected(selected).
			Label(a.workspaceRowLabel(w))
		if selected {
			*selectedBounds = e.Bounds()
			e.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				if *selectedBounds != r {
					c.Invalidate()
				}
			})
		} else if bg.A > 0 {
			e.Background(bg)
		}
		e.Children(func() {
			label := w.label
			if label == "" {
				label = a.sourceName(w.key.source)
			}
			title := ui.Text(c, label).FontSize(FontBodySm).FixedLineHeight(18).TextColor(a.pal.Text).MaxLines(1)
			if selected || workspaceUnread(w.rows) > 0 {
				title.Bold()
			}
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				// What is inside, as a count: a workspace's own summary, not a
				// listing of its tabs. The tabs are the strip's.
				ui.Text(c, fmt.Sprintf(S("sidebar.tabsCount"), len(w.rows))).FontSize(FontLabel).
					TextColor(a.pal.Text3).Grow(1).MaxLines(1)
				if n := workspaceUnread(w.rows); n > 0 {
					ui.Text(c, fmt.Sprint(n)).FontSize(FontLabel).FixedLineHeight(14).Bold().
						TextColor(a.pal.Bg).Background(a.pal.Text).Padding(0, Space4).Radius(RadiusPill)
				}
				if status := workspaceStatus(w.rows); status != core.StatusUnknown {
					a.statusDot(c, view.Row{Status: status, Session: core.Session{Status: status}})
				}
			})
		})
		e.OnClick(func() { a.selectWorkspaceRow(w) })
	})
}

// selectedInWorkspace reports whether the open session lives in this workspace: a
// workspace is selected when a person is somewhere inside it.
func (a *App) selectedInWorkspace(w workspaceRow) bool {
	if !a.hasSel || a.selected.Source != w.key.source {
		return false
	}
	for _, row := range w.rows {
		if row.Session.Key() == a.selected {
			return true
		}
	}
	return false
}
