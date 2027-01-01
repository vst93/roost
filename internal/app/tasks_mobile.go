package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

const (
	phoneTasksPadX   float32 = Space12
	phoneTasksPadTop float32 = Space8
	// phoneTasksControlH is the compact height of the phone filter row. The
	// view switch keeps its 44-point segments, but its track carries no outer
	// padding so it takes a single thumb-high row.
	phoneTasksControlH float32 = 38
)

// tasksPhonePillButton is a compact worded button for the phone task pages:
// the same quiet glass pill as the old icon keys, with a short word beside the
// drawing so a filter, sort or display action reads as a button instead of a
// guess-the-icon puzzle.
func (a *App) tasksPhonePillButton(iconName, label, text string, height, fontSize float32, active bool) ui.Element {
	ink := a.pal.Text2
	if active {
		ink = a.pal.AccentText
	}
	b := withTip(ui.ButtonBase().Style(
		s.Height(height), s.MinHeight(height), s.Padding(0, Space8), s.Gap(Space4),
		s.Radius(RadiusPill), s.NoShrink(true),
	).Label(label), label)
	b.Material(iconGlassMaterial{a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed()})
	b.Style(s.Pressed(s.Scale(.94)), ui.Animate(colourTransition()))
	b.FocusRing(true)
	b.Children(func() {
		if iconName != "" {
			ui.Icon(icon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(ink), s.NoShrink(true))
		}
		ui.Text(text).Style(s.FontSize(fontSize), s.FontWeight(s.Medium), s.TextColor(ink), s.SingleLine(true), s.NoShrink(true))
	})
	return b
}

// tasksPhone is the phone layout for the tasks module: its own top bar, a
// compact picture of the scheduler, a full-width view switch, grouped cards,
// and a detail page that keeps its actions in reach. It is drawn instead of
// the desktop columns whenever a.phone() is true.
func (a *App) tasksPhone(t *tasksOverview) {
	if t.view == "" {
		t.view = "board"
	}
	switch {
	case t.view == "hygiene":
		a.tasksPhoneHygiene(t)
	case t.spaceEdit != "":
		a.tasksPhoneSpaceFormPage(t)
	case t.agentEdit != "":
		title := S("tasks.edit")
		if t.agentEdit == "new" {
			title = S("tasks.agents.new")
		}
		a.tasksPhoneFormShell(title, func() { a.closeAgentForm() }, func() { a.tasksAgentForm(t) })
	case t.creating:
		a.tasksPhoneFormShell(S("tasks.new"), func() { a.closeTaskCreate() }, func() { a.taskCreateForm(t) })
	case t.task != "" && t.taskEdit:
		a.tasksPhoneFormShell(S("tasks.edit"), func() { a.closeTaskEdit() }, func() { a.taskEditForm(t) })
	case t.task != "":
		a.tasksPhoneDetail(t)
	case t.managing:
		a.tasksPhoneSpaceManager(t)
	default:
		a.tasksPhoneHome(t)
	}
}

// tasksPhoneSpaceFormPage is the phone shell around the space form: a back
// chevron and the form's name on top, with the form filling the rest.
func (a *App) tasksPhoneSpaceFormPage(t *tasksOverview) {
	title := S("tasks.space.edit")
	if t.spaceEdit == "new" {
		title = S("tasks.space.new")
	}
	a.tasksPhoneFormShell(title, func() { a.closeSpaceForm() }, func() { a.tasksSpaceForm(t) })
}

// tasksPhoneSpaceManager is the phone space manager: a back key, the page
// title, a new-space pill and the space cards with edit/delete actions, plus
// the saved bots below.
func (a *App) tasksPhoneSpaceManager(t *tasksOverview) {
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space8),
		s.Padding(phoneTasksPadTop, phoneTasksPadX, 0, phoneTasksPadX),
		s.Background(a.pal.conversationCanvas()),
	).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			back := a.glassIconSquare("chevron-left", S("tasks.back"), a.actionSize())
			back.OnClick(func() { a.backTasks() })
			ui.Text(S("tasks.spaces.manage")).Style(
				s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
			)
			add := a.tasksPhonePillButton("plus", S("tasks.spaces.new"), S("tasks.spaces.new"), a.actionSize(), 12, false)
			add.OnClick(func() { a.openSpaceForm("new") })
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			return a.tasksPhoneManageKey(tt)
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			if tt.spaceErr != "" {
				a.noticeBar(tt.spaceErr, a.pal.Danger, nil)
			}
			ui.ScrollView().Key("tasks-spaces").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, Space16, 0)).Children(func() {
					if len(tt.spaces) == 0 {
						if tt.loading && !tt.loaded {
							ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
						} else {
							ui.Column().Style(s.Width(s.Fill), s.Padding(Space24, 0), s.Gap(Space12), s.Align(s.Center)).Children(func() {
								ui.Text(S("tasks.spaces.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
								newBtn := a.primaryButton(S("tasks.spaces.new"))
								newBtn.OnClick(func() { a.openSpaceForm("new") })
							})
						}
						a.tasksAgentsSection(tt)
						return
					}
					for _, sp := range tt.spaces {
						sp := sp
						a.tasksPhoneSpaceManageCard(tt, sp)
					}
					a.tasksAgentsSection(tt)
				})
			})
		})
	})
}

// tasksPhoneManageKey covers the manager list: the spaces with their summary
// fields, the pending delete and any server error, and the bots below.
func (a *App) tasksPhoneManageKey(t *tasksOverview) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%t/%t|%s|%s|%s|", t.env, t.loading && !t.loaded, t.loaded, t.err, t.delID, t.spaceErr)
	for _, sp := range t.spaces {
		fmt.Fprintf(&b, "s:%s:%s:%s:%s:%s:%s:%t:%d;", sp.ID, sp.Name, sp.BaseDir, sp.TargetBranch, sp.Agent, sp.Model, sp.Archived, sp.Running)
	}
	for _, ag := range t.agents {
		fmt.Fprintf(&b, "a:%s:%s:%s;", ag.ID, ag.Name, ag.Kind)
	}
	return b.String()
}

// tasksPhoneSpaceManageCard is one space in the phone manager: its name and
// summary with thumb-high edit and delete actions.
func (a *App) tasksPhoneSpaceManageCard(t *tasksOverview, sp tasks.Space) {
	name := sp.Name
	if name == "" {
		name = sp.ID
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Gap(Space8),
		s.Radius(RadiusCard), s.Background(a.pal.tasksCardFill()),
	).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
				ui.Text(name).Style(
					s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(a.pal.Text),
					s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"),
				)
				if dir := strings.TrimSpace(sp.BaseDir); dir != "" {
					ui.Text(dir).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
				if meta := taskSpaceMeta(sp); meta != "" {
					ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
			if sp.Running > 0 {
				a.tasksSpaceRunningBadge(sp.Running)
			}
		})
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			edit := a.glassWordedButton("pencil", S("tasks.spaces.edit"), 12).Style(s.Grow(1), s.MinWidth(0))
			edit.OnClick(func() { a.openSpaceForm(sp.ID) })
			glyph := "trash"
			label := S("tasks.spaces.delete")
			confirm := t.delID == sp.ID
			if confirm {
				glyph = "check"
				label = S("tasks.spaces.confirm")
			}
			del := a.glassWordedButton(glyph, label, 12).Style(s.Grow(1), s.MinWidth(0))
			if confirm {
				del = del.Style(s.TextColor(a.pal.Danger), s.FontWeight(s.Bold))
			}
			del.OnClick(func() {
				if t.delID != sp.ID {
					t.delID = sp.ID
					t.spaceErr = ""
					a.refresh()
					return
				}
				a.deleteSpace(sp.ID)
			})
		})
	})
}

// tasksPhoneFormShell is the phone page around a create or edit form: a back
// chevron and the form's name on top. The desktop card names the form in its
// own header, so the forms themselves carry no title.
func (a *App) tasksPhoneFormShell(title string, back func(), body func()) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space8),
		s.Padding(phoneTasksPadTop, phoneTasksPadX, Space12, phoneTasksPadX), s.Background(a.pal.conversationCanvas()),
	)
	outer.Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			b := a.glassIconSquare("chevron-left", S("tasks.back"), a.actionSize())
			b.OnClick(back)
			ui.Text(title).Style(
				s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(body)
	})
}

// tasksPhoneHome draws the task space home: a bottom-heavy page with a
// single thumb-high top bar (space, scheduler counts and keys), the view
// switch, a compact search/filter row and the tickets. The tickets own the
// rest of the screen. The top bar, view switch and body update in their own
// dynamic regions so polling never remounts the search field.
func (a *App) tasksPhoneHome(t *tasksOverview) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space4),
		s.Padding(phoneTasksPadTop, phoneTasksPadX, 0, phoneTasksPadX), s.Background(a.pal.conversationCanvas()),
	)
	outer.Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			active, queued, paused, hasStats := tasksPhoneStats(tt)
			return fmt.Sprintf("%s|%s|%t|%d|%d|%t|%t|%t|%s|%s|%d",
				tt.space, tt.spacesName(tt.space), tt.err != "", active, queued, paused, hasStats,
				tt.host != nil && tt.host.Paused, tt.hostErr, tt.view, tt.inboxCounts.Open)
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			a.tasksPhoneTopBar(tt)
			if tt.err != "" {
				a.noticeBar(S("tasks.error")+": "+tt.err, a.pal.Danger, func() {
					a.noticeAction(S("tasks.refresh"), func() { a.refreshTasksNow() })
				})
			}
			if tt.phoneHasViewSwitch() {
				a.tasksPhoneViewSwitch(tt)
			}
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			switch tt.view {
			case "queue", "inbox":
				return a.tasksListKey(tt)
			case "hygiene":
				return a.tasksHygieneKey(tt)
			}
			return a.tasksPhoneSpaceListKey(tt)
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			switch tt.view {
			case "queue":
				a.tasksQueue(tt)
			case "inbox":
				a.tasksInbox(tt)
			default:
				a.tasksPhoneSpaceList(tt)
			}
		})
	})
}

func (t *tasksOverview) spacesName(id string) string {
	if t == nil {
		return ""
	}
	for _, sp := range t.spaces {
		if sp.ID == id {
			if sp.Name != "" {
				return sp.Name
			}
			return sp.ID
		}
	}
	return ""
}

// tasksPhoneSpaceListKey tells which static branch the phone space area shows;
// list contents flow through the nested results region.
func (a *App) tasksPhoneSpaceListKey(t *tasksOverview) string {
	if len(a.taskEnvs()) == 0 {
		return "noenv"
	}
	if len(a.usableTaskEnvs()) == 0 && !a.tasksHasSnapshot(t) {
		checking := false
		for _, e := range a.taskEnvs() {
			if !a.taskCaps[e.Source].Checked {
				checking = true
				break
			}
		}
		if checking {
			return "checking"
		}
		return "noservice"
	}
	if t.space == "" {
		return "spaces|" + string(t.env)
	}
	if t.loading && !t.loaded {
		return "loading|" + string(t.env) + "|" + t.space
	}
	if len(t.list) == 0 && t.err != "" && !t.loaded {
		return "listerror|" + string(t.env) + "|" + t.space
	}
	if len(t.list) == 0 {
		return "listempty|" + string(t.env) + "|" + t.space
	}
	return "content|" + string(t.env) + "|" + t.space + "|" + effectiveTasksView(t.view)
}

func (t *tasksOverview) phoneHasViewSwitch() bool {
	return t.space != "" || t.view == "queue" || t.view == "inbox" || t.view == "hygiene"
}

// tasksPhoneTopBar is the home title row: the space switcher, the scheduler
// pause key and the new task key. The middle and right controls stay icon
// sized so the bar is one thumb-high line.
func (a *App) tasksPhoneTopBar(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		// The task home is a full page pushed over the chat list; the leading
		// chevron gives the same way back as the system back gesture.
		back := a.glassIconSquare("chevron-left", S("tasks.back"), a.actionSize())
		back.OnClick(func() { a.backTasks() })
		if t.space == "" && t.env == "" && len(a.usableTaskEnvs()) == 0 {
			ui.Text(S("tasks.title")).Style(
				s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
			)
			return
		}
		// The selector stays in the top bar even before a space is chosen:
		// it is also the only way to reach another server from the phone.
		a.tasksPhoneSpaceButton(t)
		if t.space != "" {
			a.tasksPhonePauseButton(t)
			add := a.tasksPhonePillButton("plus", S("tasks.new"), S("tasks.newShort"), a.actionSize(), 12, false)
			add.OnClick(func() { a.openTaskCreate() })
		}
	})
}

// tasksPhoneEnvName is the configured name of the selected task server.
func (a *App) tasksPhoneEnvName(t *tasksOverview) string {
	if t == nil || t.env == "" {
		return ""
	}
	for _, e := range a.taskEnvs() {
		if e.Source == t.env {
			return e.Name
		}
	}
	return ""
}

func (a *App) tasksPhoneSpaceButton(t *tasksOverview) {
	name := t.spacesName(t.space)
	if name == "" {
		name = a.tasksPhoneEnvName(t)
	}
	if name == "" {
		name = S("tasks.spaces.title")
	}
	active, queued, paused, hasStats := tasksPhoneStats(t)
	btn := ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(a.actionSize()), s.Height(a.actionSize()),
		s.Gap(Space4), s.Align(s.Center), s.Padding(Space4, Space8),
		s.Radius(RadiusPill),
	).Material(a.pal.glassSurface(.52, .48)).Label(S("tasks.phone.spaceSwitch"))
	btn.Children(func() {
		ui.Icon(icon("tasks")).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(a.pal.AccentText))
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(a.pal.AccentText), s.MinWidth(0), s.SingleLine(true), s.MaxLines(1), s.Ellipsis("…"))
			if hasStats {
				stat := func(n int, label string) {
					ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						ui.Text(strconv.Itoa(n)).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
						ui.Text(label).Style(s.FontSize(10), s.TextColor(a.pal.Text2))
					})
				}
				ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					stat(active, S("tasks.stats.running"))
					stat(queued, S("tasks.stats.queued"))
					if paused {
						ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.MinWidth(0)).Children(func() {
							ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3), s.Background(a.pal.Working), s.NoShrink(true))
							ui.Text(S("tasks.host.paused")).Style(s.FontSize(9), s.TextColor(a.pal.Working), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						})
					}
				})
			}
		})
		ui.Icon(icon("chevron-down")).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(a.pal.AccentText))
	})
	a.menuButton(btn, a.tasksPhoneSpaceMenu(t))
}

func (a *App) tasksPhonePauseButton(t *tasksOverview) {
	paused := t.host != nil && t.host.Paused
	glyph, label := "pause", S("tasks.host.pause")
	if paused {
		glyph, label = "play", S("tasks.host.resume")
	}
	btn := a.tasksPhonePillButton(glyph, label, label, a.actionSize(), 12, paused).Disabled(func() bool { a.rev.Get(); return t.hostBusy })
	btn.OnClick(func() {
		if t.hostBusy {
			return
		}
		a.toggleHostPause()
	})
}

func (a *App) tasksPhoneSpaceMenu(t *tasksOverview) func(*appMenu) {
	return func(m *appMenu) {
		if envs := a.usableTaskEnvs(); len(envs) > 0 {
			for _, e := range envs {
				e := e
				m.Item(e.Name).Checked(e.Source == t.env).OnClick(func() {
					a.selectTasksEnv(e.Source)
				})
			}
			m.Separator()
		}
		for _, sp := range t.spaces {
			sp := sp
			label := sp.Name
			if label == "" {
				label = sp.ID
			}
			selected := sp.ID == t.space && t.view != "inbox" && t.view != "queue"
			m.Item(label).Checked(selected).OnClick(func() {
				a.selectTasksSpace(sp.ID)
			})
		}
		if len(t.spaces) > 0 {
			m.Separator()
		}
		if !t.phoneHasViewSwitch() {
			inbox := S("tasks.view.inbox")
			if t.inboxCounts.Open > 0 {
				inbox += " " + strconv.Itoa(t.inboxCounts.Open)
			}
			m.Item(inbox).OnClick(func() {
				a.selectTasksView("inbox")
			})
			m.Item(S("tasks.view.queue")).OnClick(func() {
				a.selectTasksView("queue")
			})
		}
		hygiene := S("tasks.view.hygiene")
		if n := hygieneBranchCount(t); n > 0 {
			hygiene += " " + strconv.Itoa(n)
		}
		m.Item(hygiene).OnClick(func() {
			a.selectTasksView("hygiene")
		})
		m.Item(S("tasks.refresh")).OnClick(func() {
			a.refreshTasksNow()
		})
		m.Item(S("tasks.spaces.manage")).OnClick(func() {
			t.managing = !t.managing
			t.spaceEdit = ""
			t.spaceErr = ""
			t.delID = ""
			t.sf = nil
			a.refresh()
		})
	}
}

// tasksPhoneViewSwitch is the full-width four-cell view switch on the phone.
func (a *App) tasksPhoneViewSwitch(t *tasksOverview) {
	views := []string{"board", "list", "queue", "inbox"}
	selected := slices.Index(views, t.view)
	if selected < 0 {
		selected = 0 // An unset view opens the board.
	}
	a.glassSegmented(ui.NewSignal(selected), func(i int) {
		a.selectTasksView(views[i])
	}, func(i int) (int, bool) {
		if views[i] == "inbox" {
			return t.inboxCounts.Open, false
		}
		return 0, false
	}, S("tasks.view.board"), S("tasks.view.list"), S("tasks.view.queue"), S("tasks.view.inbox")).Style(s.Width(s.Fill), s.Padding(0))
}

// tasksPhoneFilterRow collapses the desktop filter chips into a search
// capsule and one filter menu key, with the board display key when the board
// is showing. The search field stays mounted across polling/typing; the
// controls around it follow data refreshes in their own dynamic region.
func (a *App) tasksPhoneFilterRow(t *tasksOverview) {
	if t.querySig == nil {
		t.querySig = ui.NewSignal(t.query)
	}
	sig := t.querySig
	ui.Watch(func() string { return sig.Get() }, func(v, prev string) {
		if v == prev || t.query == v {
			return
		}
		t.query = v
		a.taskBulkReset(t)
		a.refresh()
	})
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		searchRow := ui.Row().Style(s.Grow(1), s.MinWidth(120))
		search := a.panelSearch(searchRow, sig, S("tasks.search"), S("tasks.search"))
		if search != nil {
			search.Element = search.Element.Style(s.Height(phoneTasksControlH), s.MinHeight(phoneTasksControlH))
		}
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			sortKey, sortDir := a.taskSort()
			return a.tasksFilterChipsKey(tt) + "|v:" + effectiveTasksView(tt.view) + "|s:" + sortKey + ":" + sortDir
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			counts := map[tasks.State]int{}
			for _, tk := range tt.list {
				counts[tk.State]++
			}
			filterBtn := a.tasksPhonePillButton("filter", S("tasks.filter"), S("tasks.filter"), phoneTasksControlH, 11, tt.filter != "")
			a.menuButton(filterBtn, a.tasksPhoneFilterMenu(tt, counts))
			a.tasksPhoneSortButton(tt)
			if effectiveTasksView(tt.view) == "board" {
				a.tasksBoardColumnsButton(tt)
			}
		})
	})
}

func (a *App) tasksPhoneFilterMenu(t *tasksOverview, counts map[tasks.State]int) func(*appMenu) {
	return func(m *appMenu) {
		m.Item(S("tasks.all") + " " + strconv.Itoa(len(t.list))).Checked(t.filter == "").OnClick(func() {
			t.filter = ""
			a.taskBulkReset(t)
			a.refresh()
		})
		if n := counts[tasks.StateBlocked] + counts[tasks.StateReview]; n > 0 {
			m.Item(S("tasks.filter.needs") + " " + strconv.Itoa(n)).Checked(t.filter == "needs").OnClick(func() {
				if t.filter == "needs" {
					t.filter = ""
				} else {
					t.filter = "needs"
				}
				a.taskBulkReset(t)
				a.refresh()
			})
		}
		for _, st := range taskStateOrder {
			if counts[st] == 0 {
				continue
			}
			st := st
			m.Item(a.taskStateLabel(st) + " " + strconv.Itoa(counts[st])).Checked(t.filter == string(st)).OnClick(func() {
				if t.filter == string(st) {
					t.filter = ""
				} else {
					t.filter = string(st)
				}
				a.taskBulkReset(t)
				a.refresh()
			})
		}
	}
}

// tasksPhoneSpaceList draws the space list when none is chosen, or the ticket
// cards for the chosen space. The search/filter row stays mounted while the
// list and board results update dynamically below it.
func (a *App) tasksPhoneSpaceList(t *tasksOverview) {
	ui.DynamicOn(func() string {
		a.rev.Get()
		tt := a.tasks
		if tt == nil {
			return ""
		}
		return a.tasksPhoneSpaceListKey(tt)
	}, func(branch string) {
		tt := a.tasks
		if tt == nil {
			return
		}
		// Branches carry their env/space after a "|" for keying; match the tag
		// so spaces, loading, errors and empty states are not mistaken for
		// list content.
		tag, _, _ := strings.Cut(branch, "|")
		switch tag {
		case "noenv":
			ui.Text(S("tasks.noEnv")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
			return
		case "checking":
			ui.Text(S("tasks.checking")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			return
		case "noservice":
			ui.Text(S("tasks.noService")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
			return
		case "", "spaces":
			ui.DynamicOn(func() string {
				a.rev.Get()
				t := a.tasks
				if t == nil {
					return ""
				}
				return a.tasksSignature()
			}, func(string) {
				t := a.tasks
				if t == nil {
					return
				}
				a.tasksPhoneSpaceListSpaces(t)
			})
			return
		case "loading":
			ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			return
		case "listerror":
			a.tasksLoadRetry()
			return
		case "listempty":
			a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
			return
		}
		a.tasksPhoneFilterRow(tt)
		ui.DynamicOn(func() string {
			a.rev.Get()
			t := a.tasks
			if t == nil {
				return ""
			}
			return a.tasksListKey(t) + "|v:" + effectiveTasksView(t.view)
		}, func(string) {
			t := a.tasks
			if t == nil {
				return
			}
			a.tasksPhoneResults(t)
		})
	})
}

// tasksPhoneSpaceListSpaces draws the space cards (or the empty/error note).
func (a *App) tasksPhoneSpaceListSpaces(t *tasksOverview) {
	ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, Space12, 0)).Children(func() {
			if t.loading && !t.loaded {
				ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				return
			}
			if len(t.spaces) == 0 && t.err != "" && !t.loaded {
				a.tasksLoadRetry()
				return
			}
			if len(t.spaces) == 0 {
				a.tasksEmptyState(S("tasks.spaces.empty"), S("tasks.spaces.new"), func() {
					t.managing = true
					a.openSpaceForm("new")
				})
				return
			}
			ui.Text(S("tasks.selectSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			for _, sp := range t.spaces {
				if sp.Archived && !t.managing {
					continue
				}
				sp := sp
				a.tasksSpaceCard(t, sp)
			}
		})
	})
}

// tasksPhoneResults draws the filtered card list or board for the chosen
// phone space.
func (a *App) tasksPhoneResults(t *tasksOverview) {
	if t.boardScroll == nil {
		t.boardScroll = ui.NewScrollState()
	}
	if t.columnScroll == nil {
		t.columnScroll = make(map[tasks.State]*ui.ScrollState)
	}
	visible := a.filteredTasks(t)
	switch {
	case len(visible) == 0:
		ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
			ui.Text(S("tasks.noMatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			a.button(S("tasks.filter.clear")).OnClick(func() {
				t.filter = ""
				t.query = ""
				if t.querySig != nil {
					t.querySig.Set("")
				}
				a.taskBulkReset(t)
				a.refresh()
			})
		})
	case effectiveTasksView(t.view) == "board":
		a.tasksBoard(t, visible)
	default:
		a.tasksPhoneCards(t, visible)
	}
}

// tasksPhoneCards draws the grouped card list.
func (a *App) tasksPhoneCards(t *tasksOverview, visible []tasks.Task) {
	ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, Space12, 0)).Children(func() {
			grouped := (t.filter == "" || t.filter == "needs") && t.sortKey == ""
			if !grouped {
				for _, tk := range visible {
					a.tasksPhoneCard(t, tk)
				}
				return
			}
			for _, st := range taskStateOrder {
				var group []tasks.Task
				for _, tk := range visible {
					if tk.State == st {
						group = append(group, tk)
					}
				}
				if len(group) == 0 {
					continue
				}
				a.tasksGroupHeader(t, st, group)
				for _, tk := range group {
					a.tasksPhoneCard(t, tk)
				}
			}
		})
	})
}

// tasksPhoneCard is one ticket card on the phone: a compact two-line row with
// the progress ring, title, one metadata line and the menu key.
func (a *App) tasksPhoneCard(t *tasksOverview, tk tasks.Task) {
	title := tk.Title
	if tk.Number > 0 {
		title = fmt.Sprintf("#%d %s", tk.Number, tk.Title)
	}
	key := ""
	selecting := false
	for _, k := range []string{taskBulkStateKey(tk.State), taskBulkColumnKey(taskBoardColumnIDForState(tk.State))} {
		if a.taskBulkActive(t, k) {
			key, selecting = k, true
			break
		}
	}
	checked := selecting && t.bulkSel != nil && t.bulkSel[tk.ID]
	fill := a.pal.tasksCardFill()
	if checked {
		fill = a.pal.Selected
	}
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.MinHeight(60), s.Radius(RadiusCard),
		s.Background(fill), s.Pressed(s.Background(a.pal.tasksCardPressFill())),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			if selecting {
				a.taskBulkCardCheck(t, tk, key)
			} else {
				a.taskProgressRing(t, tk, 18)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
				ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(title).Style(
						s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0),
						s.MaxLines(2), s.Ellipsis("…"),
					)
					if tk.HasChanges {
						a.taskFilesMark()
					}
				})
				if meta := a.tasksPhoneCardMeta(t, tk); meta != "" {
					ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
			if !selecting {
				a.tasksPhoneCardMore(t, tk)
			}
		})
	})
	card.OnClick(func() {
		if selecting {
			a.taskBulkToggle(t, tk.ID)
			return
		}
		a.openTaskDetail(tk.ID)
	})
}

func (a *App) tasksPhoneCardMore(t *tasksOverview, tk tasks.Task) ui.Element {
	label := S("tasks.card.more")
	more := withTip(ui.ButtonBase().Style(
		s.Width(a.actionSize()), s.Height(a.actionSize()), s.Radius(RadiusPill), s.NoShrink(true),
		s.Hover(s.Background(a.pal.hoverWash())), s.Pressed(s.Background(a.pal.pressWash())),
		ui.Animate(colourTransition()),
	).Label(label), label)
	more = more.Children(func() {
		ui.Icon(icon("more")).Style(s.Width(16), s.Height(16), s.TextColor(a.pal.Text2))
	})
	return a.menuButton(more, a.taskCardMenu(t, tk))
}

// Keep state, elapsed time, agent and priority visible even when a long agent
// name is clipped.
func (a *App) tasksPhoneCardMeta(t *tasksOverview, tk tasks.Task) string {
	state := a.taskStateLabel(tk.State)
	if el := a.taskListElapsed(t, tk); el != "" {
		state += " " + el
	}
	if short, _ := taskCardTimeMark(tk, t.sortKey); short != "" {
		state += " · " + short
	}
	if tk.Priority > 0 {
		state += fmt.Sprintf(" · P%d", tk.Priority)
	}
	if ag := a.queueAgentName(t, tk); ag != "" {
		return state + " · " + ag
	}
	return state
}

// tasksPhoneBoard is the phone board: one full-width stage page at a time,
// chosen by a horizontal stage strip and swipeable like a pager. This keeps
// the cards full width and readable instead of shrinking desktop lanes.
func (a *App) tasksPhoneBoard(t *tasksOverview, visible []tasks.Task) {
	if t.boardScroll == nil {
		t.boardScroll = ui.NewScrollState()
	}
	if t.columnScroll == nil {
		t.columnScroll = make(map[tasks.State]*ui.ScrollState)
	}
	columns := a.taskBoardVisibleColumns()
	type lane struct {
		col   taskBoardColumn
		items []tasks.Task
	}
	var lanes []lane
	for _, col := range columns {
		var items []tasks.Task
		for _, tk := range visible {
			for _, st := range col.states {
				if tk.State == st {
					items = append(items, tk)
					break
				}
			}
		}
		if len(items) > 0 {
			lanes = append(lanes, lane{col: col, items: items})
		}
	}
	if len(lanes) == 0 {
		ui.Text(S("tasks.noMatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	winW, _ := windowSize()
	pageW := max(winW-2*phoneTasksPadX, 0)
	if pageW <= 0 {
		pageW = winW
	}
	pageIndex := func() int {
		if pageW <= 0 {
			return 0
		}
		i := int((t.boardScroll.X() / pageW) + .5)
		if i < 0 {
			i = 0
		}
		if i >= len(lanes) {
			i = len(lanes) - 1
		}
		return i
	}
	tabs := ui.Row().Key("tasks-phone-board-tabs").Style(
		s.Width(s.Fill), s.Overflow(s.ScrollX), s.Gap(Space4), s.Align(s.Center), s.NoShrink(true),
	)
	tabs.Children(func() {
		for i, ln := range lanes {
			i, ln := i, ln
			ui.DynamicOn(func() bool { return pageIndex() == i }, func(active bool) {
				attrs := []s.Attr{
					s.MinHeight(a.actionSize()), s.Padding(0, Space12), s.Radius(RadiusPill),
					s.Gap(Space4), s.Align(s.Center), s.NoShrink(true),
				}
				labelInk := a.pal.Text2
				if active {
					attrs = append(attrs, s.Background(a.pal.AccentText.Alpha(.12)))
					labelInk = a.pal.AccentText
				} else {
					attrs = append(attrs, s.Hover(s.Background(a.pal.hoverWash())))
				}
				tab := ui.ButtonBase().Style(attrs...).Label(S(ln.col.label)).FocusRing(true)
				tab.Children(func() {
					ui.Text(S(ln.col.label)).Style(
						s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(labelInk),
						s.SingleLine(true), s.MaxLines(1),
					)
					ui.Text(strconv.Itoa(len(ln.items))).Style(
						s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true),
					)
				})
				tab.OnClick(func() {
					if pageW > 0 {
						t.boardScroll.ScrollTo(float32(i)*pageW, 0)
					}
				})
			})
		}
	})
	pages := ui.Row().Ref(&a.taskViewport).TrackScroll(t.boardScroll).Key("tasks-board").
		ScrollSnap(s.SnapPaged).Scrollbars(false).Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.ScrollX),
		s.Gap(0), s.Align(s.Stretch),
	)
	pages.Children(func() {
		for _, ln := range lanes {
			ln := ln
			colEl := ui.Column().Key(ln.col.id).Style(
				s.Width(pageW), s.MinWidth(pageW), s.MaxWidth(pageW), s.NoShrink(true), s.SnapAlign(s.Start),
				s.Height(s.Fill), s.Gap(Space8),
			)
			colEl.Children(func() {
				a.tasksBulkGroup(t, taskBulkColumnKey(ln.col.id), S(ln.col.label), ln.items, false, nil)
				if t.columnScroll[ln.col.target] == nil {
					t.columnScroll[ln.col.target] = ui.NewScrollState()
				}
				ui.ScrollView().TrackScroll(t.columnScroll[ln.col.target]).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, Space12, 0)).Children(func() {
						for _, tk := range ln.items {
							a.tasksPhoneCard(t, tk)
						}
					})
				})
			})
		}
	})
}

// tasksPhoneDetailMeta is the quiet identity line beside the state pill.
func (a *App) tasksPhoneDetailMeta(t *tasksOverview) string {
	if t == nil || t.detail == nil {
		return ""
	}
	d := t.detail
	var parts []string
	if d.Number > 0 {
		parts = append(parts, taskNumberLabel(*d))
	}
	if sp, ok := a.taskSpaceByID(t, d.SpaceID); ok && sp.Name != "" {
		parts = append(parts, sp.Name)
	}
	return strings.Join(parts, " · ")
}

// tasksPhoneDetail is the full-page ticket view: its own top bar with the
// state pill and menu, the title, inline review actions, tabs and the
// follow-up composer pinned at the bottom. It runs edge to edge inside the
// phone's small gutter so the timeline gets the room.
func (a *App) tasksPhoneDetail(t *tasksOverview) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space8),
		s.Padding(phoneTasksPadTop, phoneTasksPadX, 0, phoneTasksPadX), s.Background(a.pal.conversationCanvas()),
	).Selectable()
	outer.Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.tasksSignature()
		}, func(string) {
			d := t.detail
			ui.Column().Style(s.Width(s.Fill), s.Gap(Space8)).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					back := a.glassIconSquare("chevron-left", S("tasks.back"), a.actionSize())
					back.OnClick(func() { a.closeTaskDetail() })
					if d != nil {
						a.taskStatePillMenu(t, *d)
					}
					// Keep dismissal off the scroll view and away from the menu buttons.
					header := ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(a.actionSize()), s.Justify(s.Center))
					var start ui.Point
					header.OnPointer(func(ev ui.PointerEvent) {
						switch ev.Kind {
						case ui.PointerPress:
							start = ev.Window
						case ui.PointerRelease:
							dx, dy := ev.Window.X-start.X, ev.Window.Y-start.Y
							if dy >= 64 && dy > 2*max(dx, -dx) {
								a.closeTaskDetail()
							}
						}
					})
					header.Children(func() {
						if meta := a.tasksPhoneDetailMeta(t); meta != "" {
							ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
					a.tasksPhoneDetailMenu(t)
				})
				if t.detailErr != "" {
					if d == nil {
						a.noticeBar(t.detailErr, a.pal.Danger, func() {
							a.noticeAction(S("tasks.refresh"), func() { a.reloadTaskDetail(t.task) })
						})
					} else {
						a.noticeBar(t.detailErr, a.pal.Danger, nil)
					}
				}
				if d == nil && t.detailErr == "" {
					ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				}
			})
			if d == nil {
				return
			}
			ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.ScrollView().Key("tasks-detail").TrackScroll(a.tasks.detailScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, Space12, 0)).Children(func() {
						ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
							a.taskProgressRing(t, *d, 22)
							ui.Text(d.Title).Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
						})
						if times := taskDetailTimes(*d); times != "" {
							ui.Text(times).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
						}
						if d.State == tasks.StateRunning {
							ui.Text(S("tasks.detail.agentWorking")).Style(s.FontSize(11), s.TextColor(a.pal.AccentText), s.MaxLines(1))
						}
						a.tasksPhoneRunMeta(t)
						a.taskDetailDelivery(t)
						a.taskDetailUsage(t)
						a.taskDetailActions(t)
						a.taskBlockingDeps(t)
						a.taskDetailConflict(t)
						a.taskDetailAttachments(d.Attachments)
						a.taskDetailTabs(t)
						switch t.detailTab {
						case "changes":
							a.taskDetailChanges(t)
						case "runs":
							a.taskDetailRuns(t)
						default:
							a.taskDetailEvents(t)
						}
					})
				})
			})
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.taskFollowUpKey(t)
		}, func(key string) {
			if key == "" {
				return
			}
			ui.Column().Style(s.Padding(0, 0, Space12, 0)).Children(func() {
				a.taskDetailFollowUp(t)
			})
		})
	})
}

// tasksPhoneDetailMenu is the detail page's overflow menu: open the run's
// session, stop a running task, or edit a backlog one.
func (a *App) tasksPhoneDetailMenu(t *tasksOverview) {
	btn := a.glassIconSquare("more", S("tasks.phone.actions"), a.actionSize())
	last, hasRun := latestTaskRun(t)
	a.menuButton(btn, func(m *appMenu) {
		d := t.detail
		if d == nil {
			return
		}
		if hasRun && last.Workspace.WorkspaceID != "" {
			m.Item(S("tasks.action.openSession")).OnClick(func() {
				if t.busy {
					return
				}
				a.openTaskSession(t)
			})
		}
		if hasRun && (last.State == tasks.RunRunning || last.State == tasks.RunStarting || last.State == tasks.RunQueued) {
			m.Item(S("tasks.action.stop")).Danger().OnClick(func() {
				if t.busy {
					return
				}
				a.taskAction("stop")
			})
		}
		if hasRun && (last.State == tasks.RunDone || last.State == tasks.RunFailed || last.State == tasks.RunCanceled) && last.Workspace.WorkspaceID != "" {
			if _, ok := a.taskWorkspaceSession(last.Workspace.WorkspaceID); ok {
				m.Item(S("tasks.action.closeSession")).OnClick(func() {
					if t.busy {
						return
					}
					a.taskCloseConversation(t)
				})
			}
		}
		if d.State == tasks.StateBacklog || d.State == tasks.StateBlocked {
			m.Item(S("tasks.edit")).OnClick(func() { a.openTaskEdit() })
		}
		m.Separator()
		a.taskDuplicateMenuItems(m, t, *d)
		m.Separator()
		m.Item(S("tasks.card.delete")).Danger().OnClick(func() { a.confirmDeleteTask(*d) })
	})
}

// tasksPhoneRunMeta is the muted line naming the agent and the latest run.
func (a *App) tasksPhoneRunMeta(t *tasksOverview) {
	if a.tasks == nil || t.detail == nil {
		return
	}
	var parts []string
	if tk := t.detail; tk.AgentID != "" {
		if ag, ok := a.taskAgentByID(t, tk.AgentID); ok && ag.Name != "" {
			parts = append(parts, ag.Name)
		}
	}
	if last, ok := latestTaskRun(t); ok {
		parts = append(parts, fmt.Sprintf(S("tasks.runNumber"), len(t.runs)))
		if last.State != "" {
			parts = append(parts, a.taskRunStateLabel(string(last.State)))
		}
	}
	if el := a.taskListElapsed(t, *t.detail); el != "" {
		parts = append(parts, el)
	}
	if len(parts) == 0 {
		return
	}
	ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
}
