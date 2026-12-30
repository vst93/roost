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

// tasksPhone is the phone layout for the tasks module: its own top bar, a
// compact picture of the scheduler, a full-width view switch, grouped cards,
// and a detail page that keeps its actions in reach. It is drawn instead of
// the desktop columns whenever a.phone() is true.
func (a *App) tasksPhone(t *tasksOverview) {
	if t.view == "" {
		t.view = "board"
	}
	switch {
	case t.spaceEdit != "":
		a.tasksSpacesBody(t)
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
	default:
		a.tasksPhoneHome(t)
	}
}

// tasksPhoneFormShell is the phone page around a create or edit form: a back
// chevron and the form's name on top. The desktop card names the form in its
// own header, so the forms themselves carry no title.
func (a *App) tasksPhoneFormShell(title string, back func(), body func()) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space12),
		s.Padding(Space12, Space16, Space24, Space16), s.Background(a.pal.conversationCanvas()),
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

// tasksPhoneHome draws the task space home: title with a space switcher,
// scheduler numbers and pause switch, the view switch and the cards.
func (a *App) tasksPhoneHome(t *tasksOverview) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space12),
		s.Padding(Space12, Space16, 0, Space16), s.Background(a.pal.conversationCanvas()),
	)
	outer.Children(func() {
		a.tasksPhoneTopBar(t)
		if t.err != "" {
			ui.Text(S("tasks.error")+": "+t.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(2))
		}
		if t.space != "" && (t.host != nil || t.hostErr == "") {
			ui.Column().Style(s.Width(s.Fill), s.Gap(Space4)).Children(func() {
				a.tasksMobileStats(t)
			})
		}
		if t.phoneHasViewSwitch() {
			a.tasksPhoneViewSwitch(t)
		}
		switch {
		case t.view == "queue":
			a.tasksQueue(t)
		case t.view == "inbox":
			a.tasksInbox(t)
		default:
			a.tasksPhoneSpaceList(t)
		}
	})
}

func (t *tasksOverview) phoneHasViewSwitch() bool {
	return t.space != "" || t.view == "queue" || t.view == "inbox"
}

// tasksPhoneTopBar is the home title row: the page name, the space switcher
// and the New task button.
func (a *App) tasksPhoneTopBar(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(S("tasks.title")).Style(
			s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
			s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
		)
		a.tasksPhoneSpaceButton(t)
		if t.space != "" {
			add := a.glassIconSquare("plus", S("tasks.new"), a.actionSize())
			add.OnClick(func() { a.openTaskCreate() })
		}
	})
}

func (a *App) tasksPhoneSpaceButton(t *tasksOverview) {
	name := ""
	for _, sp := range t.spaces {
		if sp.ID == t.space {
			name = sp.Name
			if name == "" {
				name = sp.ID
			}
			break
		}
	}
	if name == "" {
		name = S("tasks.spaces.title")
	}
	btn := ui.Row().Style(
		s.MinHeight(a.actionSize()), s.MinWidth(a.actionSize()), s.MaxWidth(s.Percent(55)),
		s.Gap(Space4), s.Align(s.Center), s.Padding(Space4, Space8),
		s.Radius(RadiusPill),
	).Material(a.pal.glassSurface(.52, .48)).Label(S("tasks.phone.spaceSwitch"))
	btn.Children(func() {
		ui.Text(name).Style(s.FontSize(13), s.TextColor(a.pal.AccentText), s.MinWidth(0), s.SingleLine(true), s.MaxLines(1), s.Ellipsis("…"))
		ui.Icon(icon("chevron-down")).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(a.pal.AccentText))
	})
	a.menuButton(btn, a.tasksPhoneSpaceMenu(t))
}

func (a *App) tasksPhoneSpaceMenu(t *tasksOverview) func(*appMenu) {
	return func(m *appMenu) {
		if envs := a.usableTaskEnvs(); len(envs) > 1 {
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
	}, S("tasks.view.board"), S("tasks.view.list"), S("tasks.view.queue"), S("tasks.view.inbox")).Style(s.Width(s.Fill))
}

// tasksPhoneSpaceList draws the space list when none is chosen, or the ticket
// cards for the chosen space.
func (a *App) tasksPhoneSpaceList(t *tasksOverview) {
	switch {
	case len(a.taskEnvs()) == 0:
		ui.Text(S("tasks.noEnv")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		return
	case len(a.usableTaskEnvs()) == 0:
		checking := false
		for _, e := range a.taskEnvs() {
			if !a.taskCaps[e.Source].Checked {
				checking = true
				break
			}
		}
		if checking {
			ui.Text(S("tasks.checking")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		} else {
			ui.Text(S("tasks.noService")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		}
		return
	}
	if t.space == "" {
		ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, PhoneDockRoom, 0)).Children(func() {
				if t.loading && !t.loaded {
					ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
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
		return
	}
	a.tasksFilterRow(t)
	visible := a.filteredTasks(t)
	switch {
	case t.loading && !t.loaded:
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
	case len(t.list) == 0:
		a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
	case len(visible) == 0:
		ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
			ui.Text(S("tasks.noMatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			a.button(S("tasks.filter.clear")).OnClick(func() {
				t.filter = ""
				t.query = ""
				if t.querySig != nil {
					t.querySig.Set("")
				}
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
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, 0, PhoneDockRoom, 0)).Children(func() {
			grouped := t.filter == "" || t.filter == "needs"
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
				a.tasksGroupHeader(st, len(group))
				for _, tk := range group {
					a.tasksPhoneCard(t, tk)
				}
			}
		})
	})
}

// tasksPhoneCard is one ticket card on the phone: state dot, title, a muted
// agent/elapsed line and a chevron.
func (a *App) tasksPhoneCard(t *tasksOverview, tk tasks.Task) {
	title := tk.Title
	if tk.Number > 0 {
		title = fmt.Sprintf("#%d %s", tk.Number, tk.Title)
	}
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space12, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()), s.Pressed(s.Background(a.pal.tasksCardPressFill())),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(Space12), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			a.taskProgressRing(t, tk, 20)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(title).Style(
						s.FontSize(15), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0),
						s.MaxLines(2), s.Ellipsis("…"),
					)
					if tk.HasChanges {
						a.taskFilesMark()
					}
				})
				if meta := a.tasksPhoneCardMeta(t, tk); meta != "" {
					ui.Text(meta).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
				ui.Text(taskCardRef(tk)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
			})
			a.taskCardMore(t, tk)
			ui.Icon(icon("chevron-right")).Style(s.Width(16), s.Height(16), s.TextColor(a.pal.Text3), s.NoShrink(true))
		})
	})
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
}

// Keep state and elapsed time visible even when a long agent name is clipped.
func (a *App) tasksPhoneCardMeta(t *tasksOverview, tk tasks.Task) string {
	state := a.taskStateLabel(tk.State)
	if el := a.taskListElapsed(t, tk); el != "" {
		state += " " + el
	}
	if ag := a.queueAgentName(t, tk); ag != "" {
		return state + " · " + ag
	}
	return state
}

// tasksPhoneDetail is the full-page ticket view: its own top bar with a menu,
// the title with a tappable state pill, inline review actions, tabs and the
// follow-up composer pinned at the bottom.
func (a *App) tasksPhoneDetail(t *tasksOverview) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space8),
		s.Padding(Space12, 0, 0, Space16), s.Background(a.pal.conversationCanvas()),
	).Selectable()
	outer.Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.tasksSignature()
		}, func(string) {
			d := t.detail
			ui.Column().Style(s.Width(s.Fill), s.Gap(Space8), s.Padding(0, Space16, 0, 0)).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					back := a.glassIconSquare("chevron-left", S("tasks.back"), a.actionSize())
					back.OnClick(func() { a.closeTaskDetail() })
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
						if d != nil {
							// A task number and its space read as a place in the work;
							// the raw tk_… id is an internal handle nobody recognises.
							meta := taskNumberLabel(*d)
							if d.Number == 0 {
								meta = ""
							}
							if sp, ok := a.taskSpaceByID(t, d.SpaceID); ok && sp.Name != "" {
								if meta != "" {
									meta += " · "
								}
								meta += sp.Name
							}
							if meta != "" {
								ui.Text(meta).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
							}
						}
					})
					a.tasksPhoneDetailMenu(t)
				})
				if t.detailErr != "" {
					ui.Text(t.detailErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
				}
				if d == nil {
					ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				}
			})
			if d == nil {
				return
			}
			ui.ScrollView().Key("tasks-detail").TrackScroll(a.tasks.detailScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(0, Space16, 0, 0)).Children(func() {
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						a.taskProgressRing(t, *d, 22)
						ui.Text(d.Title).Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
					})
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						a.taskStatePillMenu(t, *d)
						if d.State == tasks.StateRunning {
							ui.Box().Style(s.Grow(1))
							ui.Text(S("tasks.detail.agentWorking")).Style(s.FontSize(12), s.TextColor(a.pal.AccentText), s.MaxLines(1))
						}
					})
					a.tasksPhoneRunMeta(t)
					a.taskDetailActions(t)
					a.taskBlockingDeps(t)
					a.taskDetailConflict(t)
					a.taskDetailTabs(t)
					switch t.detailTab {
					case "changes":
						a.taskDetailChanges(t)
					case "runs":
						a.taskDetailRuns(t)
					default:
						a.taskDetailEvents(t)
					}
					ui.Box().Style(s.Height(12))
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
			ui.Column().Style(s.Padding(0, Space16, Space24, 0)).Children(func() {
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
	if len(parts) == 0 {
		return
	}
	ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
}
