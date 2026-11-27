package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// View is the window's whole interface, rebuilt from the state on every frame.
func (a *App) View(c *ui.Context) {
	defer a.syncAskDrafts()
	c.SetTheme(a.theme)
	a.shortcuts(c)
	c.Root().Background(a.pal.Bg)

	if a.screen == ScreenSettings {
		a.settingsView(c)
		a.paletteView(c)
		return
	}
	// The layout is a function of the room the window has, read from the frame
	// being built rather than from the window object: that is what lets the
	// same view be tested at several sizes without a window at all.
	if wide(c) {
		a.splitView(c)
	} else {
		a.narrowView(c)
	}
	a.paletteView(c)
	a.newChatView(c)
}

// narrowWidth is where the sidebar stops fitting beside the transcript.
const narrowWidth = 880

// wide reports whether the window has room for the sidebar next to the chat.
func wide(c *ui.Context) bool {
	w, _ := c.Size()
	return w >= narrowWidth
}

// splitView is the desktop layout: sidebar, transcript, composer.
func (a *App) splitView(c *ui.Context) {
	bar := c.TitleBar()
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.sidebar(c, bar)
		ui.Box(c).Width(1).Background(a.pal.Hairline).FillHeight()
		ui.Column(c).Grow(1).FillHeight().Children(func() {
			a.header(c, bar)
			a.chatArea(c)
		})
	})
}

// narrowView is the phone-and-small-window layout: one pane at a time, with a
// bar of tabs at the bottom on a phone.
//
// The safe area is what the system covers with a notch, a home indicator or the
// keyboard: drawing into it is how a button ends up under a thumb's shadow
// rather than under the thumb.
func (a *App) narrowView(c *ui.Context) {
	bar := c.TitleBar()
	top, right, bottom, left := c.SafeArea()
	ui.Column(c).Fill().Padding(top, right, bottom, left).Children(func() {
		ui.Column(c).Grow(1).Children(func() {
			if !a.hasSel {
				a.sidebar(c, bar)
				return
			}
			a.header(c, bar)
			a.chatArea(c)
		})
		if a.phone() {
			a.tabBar(c)
		}
	})
}

// phone reports whether the window is a phone's, which is where a bar of tabs
// at the bottom belongs: the desktop's narrow layout has no system chrome to
// match, and a tab bar there would be a second way to do what the sidebar
// already does.
func (a *App) phone() bool {
	switch runtime.GOOS {
	case "ios", "android":
		return true
	}
	return false
}

// tabBar is the phone's navigation: the two places a person moves between.
func (a *App) tabBar(c *ui.Context) {
	ui.Row(c).Height(52).Gap(0).AlignItems(ui.Stretch).
		BorderWidth(1, 0, 0, 0).BorderColor(a.pal.Hairline).
		Background(a.pal.Panel).Children(func() {
			tab := func(label string, on bool, fn func()) {
				col := a.pal.Text3
				if on {
					col = a.pal.Text
				}
				e := ui.Column(c).Grow(1).Center().Gap(2).Children(func() {
					ui.Text(c, label).FontSize(11).TextColor(col)
				})
				if e.Clicked() {
					fn()
				}
			}
			tab(S("tab.sessions"), !a.hasSel, func() {
				a.hasSel = false
				a.refresh()
			})
			tab(S("tab.chat"), a.hasSel, func() {
				if !a.hasSel {
					a.selectFirst()
				}
			})
			tab(S("tab.settings"), false, func() { a.openSettings() })
		})
}

// chatArea is the transcript and its composer, with the terminal beside them
// when it is open: the terminal takes a third of the width, because the point
// of it is to watch both.
func (a *App) chatArea(c *ui.Context) {
	if a.termOpen && a.term != nil && wide(c) {
		ui.Row(c).Grow(1).FillHeight().AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(2).FillHeight().Children(func() {
				a.transcriptView(c)
				a.composerView(c)
			})
			ui.Box(c).Width(1).Background(a.pal.Hairline).FillHeight()
			ui.Column(c).Grow(1).FillHeight().Children(func() {
				a.terminalView(c)
			})
		})
		return
	}
	if a.termOpen && a.term != nil {
		// A narrow window shows one of them, and the terminal is the one the
		// person just asked for.
		a.terminalView(c)
		return
	}
	a.transcriptView(c)
	if a.hasSel {
		a.composerView(c)
	}
}

// sidebar draws the three sections and the footer.
func (a *App) sidebar(c *ui.Context, bar ui.TitleBar) {
	pane := ui.Column(c).FillHeight()
	if wide(c) {
		pane.Width(a.sidebarWidth)
	} else {
		pane.FillWidth()
	}
	pane.Background(a.pal.Panel).
		Padding(0, 0, 0, 0).
		Children(func() {
			// The traffic lights sit over the sidebar's top on macOS, so its
			// first content starts below them.
			top := bar.Bottom
			if top < 10 {
				top = 10
			}
			ui.Row(c).Height(top+44).Padding(top, 12, 0, 12).DragWindow().
				AlignItems(ui.Center).Children(func() {
				ui.Text(c, "roost").FontSize(14).Bold().TextColor(a.pal.Text)
				ui.Spacer(c)
				if a.anyAsk() > 0 {
					ui.Badge(c, fmt.Sprint(a.anyAsk())).Background(a.pal.Blocked).TextColor(a.pal.Bg)
				}
			})
			ui.Row(c).Padding(6, 12, 8, 12).Gap(6).Children(func() {
				if ui.Button(c, S("header.search")).Grow(1).Clicked() {
					a.openPalette()
				}
				if len(a.client.Creatable()) > 0 {
					if ui.Button(c, "+").Label(S("header.new")).Width(32).Clicked() {
						a.openNewChat()
					}
				}
			})
			a.sidebarControls(c)
			items := a.sidebarItems()
			a.sidebarList.Key = func(i int) any {
				if i >= len(items) {
					return i
				}
				if items[i].header {
					return items[i].group.Bucket
				}
				return items[i].row.Session.Key()
			}
			a.sidebarList.KeepOffset = true
			// The state is the app's, not the element's: mygo dev writes an
			// element's local state down as JSON and reads it back on a restart,
			// and a ListState does not survive them (its measured heights are a
			// slice of the framework's own pointers, which are left out), so the
			// list came back half-written and panicked in the first frame.
			ui.List(c, &a.sidebarList, len(items)).Grow(1).Rows(func(r ui.ListRow) {
				// One row per section header, then its sessions, so a single
				// virtual list holds the whole sidebar.
				a.sidebarRow(c, r, items)
			}).Children(func() {
				// A list with no rows shows this instead, which is the first
				// thing a new install sees: it has to say what roost is for and
				// what to do next, not sit blank.
				if len(a.client.Sessions()) > 0 {
					a.sidebarNoMatches(c)
				} else {
					a.sidebarEmpty(c)
				}
			})
			a.sidebarFooter(c)
		})
}

// sidebarRows flattens the groups into the rows the list shows.
type sidebarItem struct {
	header bool
	group  view.Group
	row    view.Row
}

func (a *App) sidebarItems() []sidebarItem {
	var out []sidebarItem
	for _, g := range a.filteredGroups() {
		if len(g.Rows) == 0 {
			continue
		}
		out = append(out, sidebarItem{header: true, group: g})
		if a.sidebarNav.collapsed[g.Bucket] {
			continue
		}
		for _, r := range g.Rows {
			out = append(out, sidebarItem{row: r, group: g})
		}
	}
	return out
}

func (a *App) sidebarRow(c *ui.Context, r ui.ListRow, items []sidebarItem) {
	if r.Index >= len(items) {
		return
	}
	it := items[r.Index]
	if it.header {
		closed := a.sidebarNav.collapsed[it.group.Bucket]
		row := ui.Row(c).Padding(10, 14, 6, 14).Gap(6).AlignItems(ui.Center).
			Focusable().Role(ui.RoleButton).Label(it.group.Title)
		if row.Hovered() {
			row.Background(a.pal.Hover)
		}
		row.Children(func() {
			arrow := "▾"
			if closed {
				arrow = "▸"
			}
			ui.Text(c, arrow).FontSize(10).TextColor(a.pal.Text3)
			ui.Text(c, it.group.Title).FontSize(10.5).Bold().TextColor(a.pal.Text3)
			ui.Text(c, fmt.Sprint(len(it.group.Rows))).FontSize(10).TextColor(a.pal.Text3)
		})
		if row.Clicked() {
			if a.sidebarNav.collapsed == nil {
				a.sidebarNav.collapsed = map[core.Bucket]bool{}
			}
			a.sidebarNav.collapsed[it.group.Bucket] = !closed
			a.refresh()
		}
		return
	}
	a.sessionRow(c, r, it.row)
}

// sessionRow is one session: title, metadata, status dot, and the local hints.
func (a *App) sessionRow(c *ui.Context, r ui.ListRow, row view.Row) {
	s := row.Session
	sel := a.hasSel && a.selected == s.Key()
	bg := a.pal.Panel
	if r.Hovered() {
		bg = a.pal.Hover
	}
	if sel {
		bg = a.pal.Selected
	}
	ui.Column(c).Padding(3, 8).Children(func() {
		e := ui.Column(c).Padding(9, 10).Gap(5).Radius(8).Background(bg).
			Focusable().Role(ui.RoleButton).Label(row.Title)
		e.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				title := ui.Text(c, row.Title).FontSize(13).TextColor(a.pal.Text).Grow(1).MaxLines(1)
				if sel || row.Unread > 0 {
					title.Bold()
				}
				ui.Text(c, view.Ago(s.Updated, time.Now())).FontSize(10).TextColor(a.pal.Text3)
			})
			var meta []string
			if len(a.client.Conns()) > 1 {
				meta = append(meta, view.SourceLabel(a.sourceOf(s.Source)))
			}
			if s.Cwd != "" {
				meta = append(meta, path.Base(strings.ReplaceAll(s.Cwd, "\\", "/")))
			}
			if s.Agent != "" {
				meta = append(meta, s.Agent)
			}
			if !s.Writable {
				meta = append(meta, S("settings.readonly"))
			}
			caption := strings.Join(meta, " · ")
			if row.Draft {
				caption = S("sidebar.draft") + " · " + strings.Join(strings.Fields(a.local.Get(s.Key()).Draft), " ")
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, caption).FontSize(11).TextColor(a.pal.Text3).Grow(1).MaxLines(1)
				if conn, ok := a.client.Conn(s.Source); ok && conn.State != client.StateConnected {
					label := S("conn.offline")
					if conn.State == client.StateConnecting {
						label = S("conn.connecting")
					}
					ui.Text(c, label).FontSize(10).TextColor(a.pal.Text3)
				} else if row.Pending > 0 || row.Status == core.StatusWorking || row.Status == core.StatusBlocked {
					a.statusDot(c, row)
				}
				if row.Failed {
					ui.Text(c, S("sidebar.failed")).FontSize(10).TextColor(a.pal.Blocked)
				}
				if row.Queued > 0 {
					ui.Text(c, fmt.Sprintf("⇢%d", row.Queued)).FontSize(10).TextColor(a.pal.Working)
				}
				if row.Unread > 0 {
					ui.Text(c, fmt.Sprint(row.Unread)).FontSize(10).Bold().
						TextColor(a.pal.Bg).Background(a.pal.Text).Padding(1, 5).Radius(999)
				}
			})
		})
		e.OnClick(func() { a.open(s.Key()) }).ContextMenu(func(m *ui.Menu) { a.sessionMenu(m, s) })
	})
}

// sessionMenu is what a right-click on a row offers: the actions that belong to
// a session rather than to the window.
func (a *App) sessionMenu(m *ui.Menu, s core.Session) {
	if a.unreadOf(s.Key()) > 0 && m.Item(S("action.markRead")).Chosen() {
		a.clearUnread(s.Key())
		a.refresh()
	}
	if m.Item(S("menu.open")).Chosen() {
		a.open(s.Key())
	}
	if m.Item(S("menu.copyID")).Chosen() {
		a.copyText(s.ID)
	}
	if m.Item(S("menu.copyTitle")).Chosen() {
		a.copyText(view.Title(s))
	}
	m.Separator()
	if terminalAvailable() {
		if m.Item(S("menu.terminalHere")).Chosen() {
			a.open(s.Key())
			a.openTerminalIn(s.Cwd)
		}
	}
	if m.Item(S("menu.refreshSource")).Chosen() {
		go func() { _ = a.client.Refresh(a.ctx, s.Source) }()
	}
}

// statusDot is the six-point circle that says what a session is doing.
func (a *App) statusDot(c *ui.Context, row view.Row) {
	if row.Pending > 0 {
		// One red count is enough: the number is the whole message, and a
		// sentence beside a dot made the row jump as it changed.
		ui.Text(c, fmt.Sprint(row.Pending)).FontSize(10).Bold().
			TextColor(a.pal.Bg).Background(a.pal.Blocked).
			Padding(1, 5).Radius(999)
		return
	}
	col := a.pal.DotColor(int(row.Dot))
	ui.Box(c).Size(6, 6).Radius(3).Background(col)
}

// connTrouble prioritizes failed sources over sources still connecting.
func (a *App) connTrouble() (conn *client.Conn, connecting bool) {
	var bad *client.Conn
	for _, conn := range a.client.Conns() {
		switch conn.State {
		case client.StateConnected:
			continue
		case client.StateConnecting:
			if bad == nil {
				bad, connecting = conn, true
			}
		default:
			// error or offline: this one wins over a mere "connecting".
			return conn, false
		}
	}
	return bad, connecting
}

// emptySpec explains why there are no sessions to choose.
func (a *App) emptySpec(c *ui.Context) (stateSpec, bool) {
	if len(a.client.Conns()) == 0 {
		// Nothing is connected at all. "Pick one from the sidebar" would be a
		// dead end: the sidebar has nothing to pick.
		return stateSpec{
			glyph: "◇",
			title: S("state.noSourceTitle"),
			body:  S("state.noSourceBody"),
			actions: func() {
				if ui.Button(c, "+ "+S("state.addSource")).Clicked() {
					a.openSettings()
				}
			},
		}, true
	}
	conn, connecting := a.connTrouble()
	if conn == nil {
		// Connected and healthy, but the source reports nothing: "pick one from
		// the sidebar" would point at an empty list.
		if len(a.client.Sessions()) == 0 {
			return stateSpec{
				glyph: "◇",
				title: S("state.noSessionsTitle"),
				body:  S("state.noSessionsBody"),
			}, true
		}
		return stateSpec{}, false
	}
	name := conn.Source.Name
	if name == "" {
		name = view.SourceLabel(conn.Source)
	}
	if connecting {
		return stateSpec{
			spinner: true,
			title:   fmt.Sprintf(S("state.connectingTitle"), name),
			body:    S("state.connectingBody"),
			actions: func() {
				if ui.Button(c, S("state.openSettings")).Clicked() {
					a.openSettings()
				}
			},
		}, true
	}
	body := S("state.offlineBody")
	if conn.Err != nil {
		body = conn.Err.Error() + "\n\n" + body
	}
	return stateSpec{
		glyph: "!",
		title: fmt.Sprintf(S("state.offlineTitle"), name),
		body:  body,
		actions: func() {
			if conn.Adapter != nil && ui.PrimaryButton(c, S("conn.retry")).Clicked() {
				id := conn.Source.ID
				go func() { _ = a.client.Refresh(a.ctx, id) }()
				a.refresh()
			}
			if ui.Button(c, S("state.openSettings")).Clicked() {
				a.openSettings()
			}
		},
	}, true
}

// sidebarEmpty is what the sidebar says when it has no sessions to show.
func (a *App) sidebarEmpty(c *ui.Context) {
	spec, ok := a.emptySpec(c)
	if !ok {
		// Connected and usable, just nothing in it yet.
		spec = stateSpec{
			title: S("state.noSessionsTitle"),
			body:  S("state.noSessionsBody"),
		}
	}

	// At 640 the sidebar is the only pane, so it must include the explanation.
	// Wide windows keep the full explanation in the main pane.
	ui.Column(c).Padding(16, 14).Gap(8).Children(func() {
		if spec.spinner {
			ui.Spinner(c)
		} else if spec.glyph != "" {
			ui.Text(c, spec.glyph).FontSize(18).TextColor(a.pal.Text3)
		}
		ui.Text(c, spec.title).FontSize(12.5).Bold().TextColor(a.pal.Text2)
		if !wide(c) {
			ui.Text(c, spec.body).FontSize(11.5).TextColor(a.pal.Text3).LineHeight(1.55)
		}
		if spec.actions != nil {
			ui.Row(c).Gap(6).Children(spec.actions)
		}
	})
}

// sidebarFooter holds the settings entry and the connection state.
func (a *App) sidebarFooter(c *ui.Context) {
	ui.Column(c).Padding(8, 10, 10, 10).Gap(2).Children(func() {
		ui.Box(c).Height(1).Background(a.pal.Hairline).Margin(0, 0, 6, 0)
		row := func(label string, fn func()) {
			e := ui.Row(c).Padding(6, 8).Radius(6).Gap(8).AlignItems(ui.Center).Focusable().Role(ui.RoleButton).Label(label)
			if e.Hovered() {
				e.Background(a.pal.Hover)
			}
			e.Children(func() {
				ui.Text(c, label).FontSize(12.5).TextColor(a.pal.Text2)
			})
			if e.Clicked() {
				fn()
			}
		}
		row("⚙  "+S("header.settings"), func() {
			a.openSettings()
		})
		a.connectionLine(c)
		a.demoNotice(c)
	})
}

// demoNotice says, once, that what is on screen is sample data.
func (a *App) demoNotice(c *ui.Context) {
	if !a.isDemo() || len(a.client.Sessions()) == 0 {
		// "A preview with sample sessions" when there are none would be a
		// promise the window does not keep.
		return
	}
	ui.Column(c).Padding(8, 10).Gap(3).Radius(7).
		Background(a.pal.Elevated).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, S("conn.demo")).FontSize(10.5).Bold().TextColor(a.pal.Working)
			})
			ui.Text(c, S("conn.demoHint")).FontSize(10.5).TextColor(a.pal.Text3).
				LineHeight(1.45)
			if ui.Button(c, "+ "+S("state.addSource")).FontSize(11).Clicked() {
				a.openSettings()
			}
		})
}

// isDemo reports whether the only thing connected is the sample source.
func (a *App) isDemo() bool {
	conns := a.client.Conns()
	return len(conns) == 1 && conns[0].Source.ID == "demo"
}

// connectionLine says, in one short line, whether the sources are reachable.
func (a *App) connectionLine(c *ui.Context) {
	conns := a.client.Conns()
	if len(conns) == 0 {
		return
	}
	var errs []string
	for _, conn := range conns {
		if conn.Err != nil {
			errs = append(errs, conn.Source.Name)
		}
	}
	if len(errs) > 0 {
		ui.Row(c).Padding(6, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(a.pal.Blocked)
			ui.Text(c, S("conn.offline")+" · "+strings.Join(errs, ", ")).FontSize(11).TextColor(a.pal.Blocked)
		})
	}
}

// header is the session's title bar: title, source, status, actions.
func (a *App) header(c *ui.Context, bar ui.TitleBar) {
	s, ok := a.session()
	ui.Row(c).Height(52).Padding(0, 18).Gap(10).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).
		DragWindow().Children(func() {
			if !wide(c) {
				if ui.Button(c, "‹").Label(S("header.back")).Width(30).Clicked() {
					a.hasSel = false
					a.refresh()
				}
			}
			if ok {
				// The title column takes whatever room is left and the action
				// cluster keeps its own width, so a long title shortens with an
				// ellipsis instead of pushing the buttons off the edge. Before
				// this the title had a fixed 460-point cap and no claim on the
				// row, so at 640 it and the buttons fought for the same space.
				// Title on its own line, status and path under it. Beside the
				// title the status pill had to fight it for room and lost its
				// own label to an ellipsis ("need…"); on the second line it
				// always has the space it needs, and the title can shorten
				// freely.
				ui.Column(c).Gap(2).Grow(1).Children(func() {
					ui.Text(c, view.Title(s)).FontSize(15).Bold().TextColor(a.pal.Text).
						MaxLines(1)
					meta := s.Cwd
					if meta == "" {
						meta = view.SourceLabel(a.sourceOf(s.Source))
					}
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						a.headerStatus(c, s)
						ui.Text(c, meta).FontSize(11).TextColor(a.pal.Text3).MaxLines(1)
					})
				})
			} else {
				// Nothing in the header: the pane already explains the state,
				// and saying "Choose a session" twice in one window reads as a
				// stutter.
				ui.Spacer(c)
			}
			if ok {
				caps := a.capsOf(a.selected)
				if !caps.Has(core.CapSend) {
					ui.Row(c).Padding(2, 8).Radius(999).Background(a.pal.Elevated).
						Border(1, a.pal.Hairline).Children(func() {
							ui.Text(c, S("settings.readonly")).FontSize(10.5).TextColor(a.pal.Text3)
						})
				}
				// One cluster, so the eye reads them as a set of tools for this
				// session rather than as stray glyphs in the corner.
				ui.Row(c).Gap(1).Padding(1).Radius(8).
					Background(a.pal.Elevated).AlignItems(ui.Center).Children(func() {
						if caps.Has(core.CapSearch) {
							if ui.Button(c, "⌕").Label(S("header.search")).Width(34).Clicked() {
								a.searching = !a.searching
							}
						}
						if caps.Has(core.CapNew) {
							if ui.Button(c, "+").Label(S("header.new")).Width(34).Disabled(!a.connected(a.selected)).Clicked() {
								a.openNewChat()
							}
						}
						if terminalAvailable() {
							// A terminal glyph rather than ">_": two characters in
							// a square button were ellipsised to one.
							label := "❯"
							if a.termOpen {
								label = "▣"
							}
							if ui.Button(c, label).Label(S("action.terminal")).Width(34).Clicked() {
								a.openTerminal()
							}
						}
						if ui.Button(c, "⟳").Label(S("header.refresh")).Width(34).Clicked() {
							go func() { _ = a.client.Refresh(a.ctx, a.selected.Source) }()
						}
					})
			}
		})
}

// headerStatus is the one word that says what the agent is doing, next to the
// title. The sidebar's dot is a glance; this is the answer to "why is nothing
// happening" without leaving the transcript.
func (a *App) headerStatus(c *ui.Context, s core.Session) {
	label, col := "", a.pal.Text3
	if conn, ok := a.client.Conn(s.Source); !ok || conn.State != client.StateConnected {
		label, col = S("conn.offline"), a.pal.Blocked
		if ok && conn.State == client.StateConnecting {
			label, col = S("conn.connecting"), a.pal.Text3
		}
	} else {
		switch s.Status {
		case core.StatusWorking:
			label, col = S("status.working"), a.pal.Working
		case core.StatusBlocked:
			label, col = S("status.blocked"), a.pal.Blocked
		case core.StatusDone:
			label, col = S("status.done"), a.pal.Done
		default:
			return
		}
	}
	// One line, never wrapped: a status pill that broke "needs you" across two
	// lines grew the header taller than its own height and pushed the path
	// underneath out of sight.
	ui.Row(c).Gap(5).AlignItems(ui.Center).Padding(1, 7).Radius(999).
		Background(col.Alpha(0.10)).Children(func() {
		ui.Box(c).Size(5, 5).Radius(3).Background(col)
		ui.Text(c, label).FontSize(10.5).TextColor(col).MaxLines(1)
	})
}

// sourceOf finds a source's configuration.
func (a *App) sourceOf(id core.SourceID) core.Source {
	for _, s := range a.settings.Get().Sources {
		if s.ID == id {
			return s
		}
	}
	if id == "demo" {
		// The sample source behaves like a Hermes one, and saying so is what
		// lets the failure panel name the command that fixes it.
		return core.Source{ID: "demo", Kind: core.KindHermes, Name: S("conn.demo")}
	}
	return core.Source{ID: id, Name: string(id)}
}

// transcriptView is the scrolling list of events.
func (a *App) transcriptView(c *ui.Context) {
	evs := a.transcript
	hasPreview := a.preview != nil && a.hasSel
	count := len(evs)
	if hasPreview {
		count++
	}
	a.list.Key = func(i int) any {
		if i < len(evs) {
			return evs[i].ID
		}
		return struct{}{} // the temporary row cannot collide with a history ID
	}
	a.list.FollowEnd = a.following
	a.list.FollowAnimation = &ui.Smooth
	a.md.WrapCode = !wide(c)

	ui.Column(c).Grow(1).FillHeight().Children(func() {
		if a.searching {
			a.searchBar(c)
		}
		if a.loading && !hasPreview {
			a.statePane(c, stateSpec{
				spinner: true,
				title:   S("state.loadingTitle"),
				body:    S("state.loadingBody"),
			})
			return
		}
		if a.loadErr != nil && len(evs) == 0 && !hasPreview {
			a.errorPane(c, a.loadErr)
			return
		}
		if !a.hasSel {
			if spec, ok := a.emptySpec(c); ok {
				a.statePane(c, spec)
				return
			}
			a.statePane(c, stateSpec{
				glyph: "◇",
				title: S("session.noneSelected"),
				body:  S("session.noneHint"),
			})
			return
		}
		if count == 0 {
			body := S("state.emptyBody")
			if !a.connected(a.selected) {
				body = S("composer.offlineHint")
			} else if !a.capsOf(a.selected).Has(core.CapSend) {
				body = S("state.emptyReadonlyBody")
			}
			a.statePane(c, stateSpec{
				glyph: "◇",
				title: S("state.emptyTitle"),
				body:  body,
			})
			return
		}
		if a.loadErr != nil {
			ui.Text(c, a.loadErr.Error()).FontSize(11).TextColor(a.pal.Blocked).Padding(8, 18)
		}
		if a.loading {
			ui.Text(c, S("state.loadingTitle")).FontSize(11).TextColor(a.pal.Text3).Padding(8, 18)
		}
		ui.List(c, &a.list, count, func(i int) {
			// One centred column of reading width: a 1400-point window with the
			// prose pinned to the left edge is what made the transcript read as
			// a demo.
			ui.Row(c).Justify(ui.Center).Children(func() {
				if i < len(evs) {
					a.eventRow(c, evs[i], prevEvent(evs, i))
				} else {
					a.livePreviewView(c)
				}
			})
		}).Grow(1).Padding(20, transcriptPad).Gap(0).Justify(ui.Start)
		// Following the end is a mode, and the person can leave it by scrolling
		// up. Saying so, with a way back, is what keeps a new reply from being
		// missed without taking the reading position away.
		//
		// Its own row under the list, not a floating chip over it: anything
		// drawn on top of a scroll viewport covers whatever happens to be at
		// the bottom edge, which in this transcript is usually the middle of a
		// code block. A row costs 30 points of viewport and hides nothing.
		if !a.list.AtEnd() {
			ui.Row(c).Justify(ui.Center).Padding(0, 0, 8, 0).Children(func() {
				e := ui.Row(c).Padding(6, 13).Radius(999).
					Background(a.pal.Elevated).Border(1, a.pal.Hairline).
					Children(func() {
						ui.Text(c, S("chat.latest")).FontSize(11.5).TextColor(a.pal.Text2)
					})
				if e.Clicked() {
					a.following = true
					a.list.FollowEnd = true
					a.list.ScrollToEnd()
					a.refresh()
				}
			})
		}
		a.toastLayer(c)
	})
}

// livePreviewView is deliberately separate from the official conversation:
// it is only the latest live excerpt, never another historical message.
func (a *App) livePreviewView(c *ui.Context) {
	e := a.preview
	if e == nil {
		return
	}
	ui.Column(c).Width(a.proseWidth(c)).Padding(18, 0, 0, 0).Gap(6).Children(func() {
		ui.Box(c).Height(1).Background(a.pal.Hairline)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, S("preview.title")).FontSize(11).Bold().TextColor(a.pal.Text2).Grow(1)
			if ui.Button(c, "✕").Label(S("action.dismiss")).Width(28).Clicked() {
				a.clearPreview()
			}
		})
		ui.Text(c, S("preview.hint")).FontSize(10.5).TextColor(a.pal.Text3).LineHeight(1.4)
		text := ui.Text(c, e.Text).FontSize(12.5).TextColor(a.pal.Text2).LineHeight(1.5).MaxLines(8).Selectable()
		if e.Kind == core.EventTool {
			text.Font("monospace")
		}
		if e.Streaming {
			a.writingCue(c)
		} else {
			ui.Text(c, S("preview.syncing")).FontSize(10.5).TextColor(a.pal.Text3)
		}
	})
}

// searchBar is the find bar above the transcript.
func (a *App) searchBar(c *ui.Context) {
	ui.Row(c).Padding(8, 18).Gap(8).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
			in := ui.TextInput(c, &a.query).Placeholder(S("search.placeholder")).Grow(1).AutoFocus()
			in.Label(S("search.label"))
			if in.Submitted() {
				a.jumpToMatch()
			}
			if ui.Button(c, "✕").Label(S("action.dismiss")).Width(28).Clicked() {
				a.searching = false
				a.query = ""
			}
		})
}

func (a *App) jumpToMatch() {
	q := strings.ToLower(strings.TrimSpace(a.query))
	if q == "" {
		return
	}
	for i, e := range a.transcript {
		if strings.Contains(strings.ToLower(e.Text), q) || strings.Contains(strings.ToLower(e.Title), q) {
			a.following = true
			a.list.ScrollTo(i, ui.Start)
			a.refresh()
			return
		}
	}
}

// readingWidth is how wide the transcript's prose column is. Codex's is about
// this: wide enough for a code block, narrow enough to read without turning the
// head.
const readingWidth = 720

// transcriptPad is the gutter the prose keeps from the window edge when the
// window is narrower than the reading column.
const transcriptPad = 18

// proseWidth is the reading column's actual width in this frame: the column,
// unless the window is narrower than that, in which case the window minus its
// gutters. A fixed 720 overflowed a 640-point window and cut every line off at
// the right edge, which is what the narrow screenshot showed.
func (a *App) proseWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	if wide(c) {
		w -= a.sidebarWidth + 1
		if a.termOpen && a.term != nil {
			w = (w - 1) * 2 / 3
		}
	}
	return max(0, min(readingWidth, w-2*transcriptPad))
}

// prevEvent is the event before i, or an empty one at the start.
func prevEvent(evs []core.Event, i int) core.Event {
	if i <= 0 {
		return core.Event{}
	}
	return evs[i-1]
}

// sameRun reports whether two events are the same side of the conversation
// continuing, which is what lets a run of tool lines and paragraphs share one
// clock instead of printing a timestamp between every line.
//
// The side, not the exact kind: a tool call is the assistant working, so
// [message, tool, tool, message] is one run. Grouping on kind broke it at every
// transition and put four clocks in a row.
func sameRun(prev, e core.Event) bool {
	if prev.ID == "" || side(prev) != side(e) {
		return false
	}
	if e.At.IsZero() || prev.At.IsZero() {
		return true
	}
	return e.At.Sub(prev.At) < 10*time.Minute
}

// side is who an event belongs to: the person, or the agent and its tools.
func side(e core.Event) core.Role {
	if e.Role == core.RoleUser {
		return core.RoleUser
	}
	return core.RoleAssistant
}

// eventRow draws one transcript event: a bubble for the person, Markdown for
// the agent, one folded line for a tool call.
func (a *App) eventRow(c *ui.Context, e core.Event, prev core.Event) {
	w := a.proseWidth(c)
	grouped := sameRun(prev, e)
	gap := float32(24)
	if prev.ID == "" {
		gap = 0
	} else if grouped {
		gap = 10
		if (prev.Kind == core.EventTool || prev.Kind == core.EventThinking) &&
			(e.Kind == core.EventTool || e.Kind == core.EventThinking) {
			gap = 2
		}
	}
	if view.IsBubble(e) {
		// A column, not a bare row: the clock belongs under the bubble, and a
		// row put it beside the bubble's right edge, on the same line.
		ui.Column(c).Width(w).Padding(gap, 0, 0, 0).Gap(4).Children(func() {
			ui.Row(c).Justify(ui.End).Children(func() {
				ui.Column(c).MaxWidth(min(560, w*0.88)).Padding(10, 15).Radius(16).
					Background(a.pal.Bubble).Children(func() {
					ui.Text(c, e.Text).FontSize(14).TextColor(a.pal.Text).
						LineHeight(1.5).Selectable()
				})
			})
			if !grouped {
				ui.Row(c).Justify(ui.End).Children(func() { a.eventTime(c, e) })
			}
		})
		return
	}
	ui.Column(c).Width(w).Padding(gap, 0, 0, 0).Gap(6).Children(func() {
		// The clock opens a run, so it is drawn before what it times.
		if !grouped {
			a.eventTime(c, e)
		}
		switch e.Kind {
		case core.EventTool, core.EventThinking:
			a.foldedRow(c, e)
		case core.EventError:
			ui.Column(c).Padding(10, 12).Radius(8).Gap(4).
				Background(a.pal.Elevated).Children(func() {
				ui.Text(c, S("event.error")).FontSize(11).Bold().TextColor(a.pal.Blocked)
				ui.Text(c, e.Text).FontSize(13).TextColor(a.pal.Text).Selectable()
			})
		case core.EventNotice:
			ui.Text(c, e.Text).FontSize(12).TextColor(a.pal.Text3)
		default:
			if e.Kind == core.EventMessage && e.Role == core.RoleAssistant {
				if e.Streaming {
					markdown.Stream(c, e.Text, &a.md)
					a.writingCue(c)
				} else {
					markdown.View(c, e.Text, &a.md)
				}
				a.eventTokens(c, e)
				return
			}
			ui.Text(c, e.Text).FontSize(13.5).TextColor(a.pal.Text2).Selectable()
		}
		a.eventTokens(c, e)
	})
}

// eventTime is the small grey clock that opens a run of events.
func (a *App) eventTime(c *ui.Context, e core.Event) {
	if t := view.Clock(e.At); t != "" {
		ui.Text(c, t).FontSize(10.5).TextColor(a.pal.Text3)
	}
}

// eventTokens is the turn's accounting, when the runtime reported it.
func (a *App) eventTokens(c *ui.Context, e core.Event) {
	if e.Tokens == nil {
		return
	}
	in, out := e.Tokens.In, e.Tokens.Out
	if in == 0 && out == 0 {
		return
	}
	ui.Text(c, fmt.Sprintf("%d in · %d out", in, out)).FontSize(10).TextColor(a.pal.Text3)
}

// foldedRow is a tool call or a reasoning block: one monospace line, opened by
// a click into its body.
func (a *App) foldedRow(c *ui.Context, e core.Event) {
	open := a.folded[e.ID]
	label := view.EventHeading(e)
	if e.Kind == core.EventThinking {
		label = S("event.thinking")
	}
	row := ui.Row(c).Padding(6, 9).Radius(7).Gap(7).AlignItems(ui.Center).
		Focusable().Role(ui.RoleButton).Label(label)
	if row.Hovered() {
		row.Background(a.pal.Hover)
	}
	row.Children(func() {
		// The arrow is the affordance, so it is the one thing that answers the
		// pointer; a row of grey glyphs with no change under the cursor reads as
		// inert text.
		arrow := "▸"
		if open {
			arrow = "▾"
		}
		ui.Text(c, arrow).FontSize(9).TextColor(a.pal.Text3)
		ui.Text(c, label).Font("monospace").FontSize(11.5).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
	})
	if row.Clicked() {
		a.folded[e.ID] = !open
		a.list.HoldPlace()
		a.refresh()
	}
	if open {
		// A tool call's body arrives with a short fade-and-slide rather than a
		// jump: the row is a disclosure, and a disclosure that snaps makes the
		// transcript look like it reflowed by accident. motion() turns this into
		// an instant change when the system asks for less motion.
		ui.Column(c).Padding(0, 10).
			Transition(ui.ElementTransition{
				Duration: motion(c, 140*time.Millisecond),
				Enter:    &ui.Motion{Y: -4},
			}).
			Children(func() {
				ui.Column(c).Radius(8).Background(a.pal.Code).Border(1, a.pal.Hairline).Children(func() {
					ui.Row(c).Padding(5, 10).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf(S("event.lines"), strings.Count(e.Text, "\n")+1)).FontSize(10).TextColor(a.pal.Text3)
						ui.Spacer(c)
						if e.Truncated && a.capsOf(a.selected).Has(core.CapExpand) {
							if ui.Button(c, S("event.expand")).FontSize(11).Disabled(!a.connected(a.selected)).Clicked() {
								a.expand(e)
							}
						}
						if ui.Button(c, S("action.copy")).FontSize(11).Clicked() {
							a.copyText(e.Text)
						}
					})
					ui.Scroll(c).MaxHeight(320).Padding(8, 12, 12, 12).Children(func() {
						text := ui.Text(c, e.Text).FontSize(12).TextColor(a.pal.Text2).LineHeight(1.5).Selectable()
						if e.Kind == core.EventTool {
							text.Font("monospace")
						}
					})
				})
			})
	}
}

func (a *App) expand(e core.Event) {
	k, cl := a.selected, a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		body, err := cl.Expand(ctx, k, e.ID)
		a.update(func() {
			if a.client != cl || !a.hasSel || a.selected != k {
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			for i := range a.transcript {
				if a.transcript[i].ID == e.ID {
					a.transcript[i].Text = body
					a.transcript[i].Truncated = false
				}
			}
		})
	}()
}


// writingCue is the mark under a reply that is still arriving. Words fading in
// one at a time are the progress; this is only the confirmation that more is
// coming, which matters when a model pauses mid-sentence and the transcript
// would otherwise look finished.
//
// With less motion asked for, it is a still line of text: the information
// survives, the movement does not.
func (a *App) writingCue(c *ui.Context) {
	ui.Row(c).Gap(7).AlignItems(ui.Center).Padding(2, 0).Children(func() {
		if !c.Preferences().ReduceMotion {
			ui.Spinner(c)
		}
		ui.Text(c, S("event.writing")).FontSize(11).TextColor(a.pal.Text3)
	})
}

// motion is how long a transition takes in this frame, and the only place that
// decides it: negative means "show the change at once", which is what a person
// who asked the system for less motion gets.
//
// The preference is read per frame rather than cached, because it can change
// while the window is open and the next frame should already obey it.
func motion(c *ui.Context, d time.Duration) time.Duration {
	return motionFor(c.Preferences(), d)
}

// motionFor is the same decision without a frame around it, so a test can ask
// both preferences directly.
func motionFor(p ui.Preferences, d time.Duration) time.Duration {
	if p.ReduceMotion {
		return -1
	}
	return d
}

// stateSpec is one "nothing to show" panel.
type stateSpec struct {
	// glyph is the mark above the title, when there is no spinner.
	glyph string
	// spinner shows a spinner in place of the glyph.
	spinner bool
	title   string
	body    string
	// actions build the buttons under the body.
	actions func()
}

// statePane draws an empty, loading or failed state as one quiet panel: a mark,
// a sentence about what is happening, a second sentence about what to do, and
// the buttons that do it.
//
// It exists because these states used to be a bare line of grey text, which is
// what "looks like a demo" means: a person staring at a window that says
// "Choose a session" with no hint about where sessions come from.
func (a *App) statePane(c *ui.Context, spec stateSpec) {
	ui.Column(c).Grow(1).Center().Gap(10).Padding(24).Children(func() {
		if spec.spinner {
			ui.Spinner(c)
		} else if spec.glyph != "" {
			ui.Text(c, spec.glyph).FontSize(28).TextColor(a.pal.Text3)
		}
		if spec.title != "" {
			ui.Text(c, spec.title).FontSize(14.5).Bold().TextColor(a.pal.Text2).
				MaxWidth(420).TextAlign(ui.Center)
		}
		if spec.body != "" {
			ui.Text(c, spec.body).FontSize(12.5).TextColor(a.pal.Text3).
				MaxWidth(420).TextAlign(ui.Center).LineHeight(1.6)
		}
		if spec.actions != nil {
			ui.Row(c).Gap(8).Justify(ui.Center).Children(spec.actions)
		}
	})
}

// errorPane is a failure the person can read and act on: the runtime's own
// words first, then what to do about it. roost never starts an agent, so the
// fix is always something the person does to their own service.
func (a *App) errorPane(c *ui.Context, err error) {
	hint, command := a.adviceFor(err)
	// The specific advice replaces the general one, never joins it: two
	// sentences saying "roost does not start this for you" in a row is what the
	// first screenshot of this panel showed.
	body := err.Error()
	if hint != "" {
		body += "\n\n" + hint
		if command != "" {
			body += "\n" + command
		}
	} else {
		body += "\n\n" + S("conn.hint")
	}
	a.statePane(c, stateSpec{
		glyph: "!",
		title: S("error.title"),
		body:  body,
		actions: func() {
			if ui.PrimaryButton(c, S("conn.retry")).Clicked() {
				k := a.selected
				a.loading = true
				a.loadErr = nil
				a.load(k)
			}
			if ui.Button(c, S("header.settings")).Clicked() {
				a.openSettings()
			}
		},
	})
}

// adviceFor turns a connection failure into the two things a person needs: a
// sentence about what happened, and the command that fixes it, when roost knows
// one.
func (a *App) adviceFor(err error) (hint, command string) {
	if err == nil {
		return "", ""
	}
	var u *adapter.Unavailable
	if errors.As(err, &u) {
		src := a.sourceOf(a.selected.Source)
		switch src.Kind {
		case core.KindHermes:
			addr := src.Addr
			if addr == "" {
				addr = "http://127.0.0.1:9119"
			}
			return S("error.hermesDown"), "hermes serve   # then: curl -s " + addr + "/api/health"
		case core.KindHerdrTUI:
			return S("error.herdrDown"), "herdr   # its socket is " + firstNonEmpty(src.Addr, "~/.config/herdr/herdr.sock")
		case core.KindHerdrCore:
			return S("error.herdrCoreDown"), "hc serve   # its socket is " + firstNonEmpty(src.Addr, "$XDG_RUNTIME_DIR/herdr-core/default.sock")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return S("error.timeout"), ""
	}
	return "", ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// composerView is the reply box: the only large control in the window.
func (a *App) composerView(c *ui.Context) {
	if !a.connected(a.selected) {
		ui.Column(c).Padding(12, 18).Gap(6).Children(func() {
			a.queueStrip(c)
			ui.Text(c, S("composer.offlineHint")).FontSize(11).TextColor(a.pal.Text3).LineHeight(1.5)
			ui.Row(c).Gap(8).Children(func() {
				if conn, ok := a.client.Conn(a.selected.Source); ok && conn.Adapter != nil {
					if ui.Button(c, S("conn.retry")).Clicked() {
						cl, id := a.client, a.selected.Source
						go func() { _ = cl.Refresh(a.ctx, id) }()
					}
				}
				if ui.Button(c, S("header.settings")).Clicked() {
					a.openSettings()
				}
			})
		})
		return
	}
	asks := a.asksOf(a.selected)
	caps := a.capsOf(a.selected)
	if !caps.Has(core.CapSend) {
		ui.Column(c).Padding(12, 18).Gap(4).Children(func() {
			ui.Text(c, S("composer.readonly")).FontSize(11).TextColor(a.pal.Text2)
			ui.Text(c, S("composer.readonlyHint")).FontSize(11).TextColor(a.pal.Text3).LineHeight(1.5)
		})
		return
	}
	ui.Column(c).Padding(14, 18, 16, 18).Gap(8).Children(func() {
		a.queueStrip(c)
		for _, ask := range asks {
			a.askCard(c, ask)
		}
		if a.sendErr != nil {
			ui.Row(c).Padding(8, 10).Radius(8).Gap(8).AlignItems(ui.Center).
				Background(a.pal.Elevated).Children(func() {
				ui.Text(c, a.sendErr.Error()).FontSize(12).TextColor(a.pal.Blocked).Grow(1)
				if ui.Button(c, S("action.retry")).Clicked() {
					a.sendErr = nil
					a.composer = a.local.Get(a.selected).Failed
					a.send()
				}
			})
		}
		box := ui.Column(c).Padding(10, 12, 8, 12).Radius(18).Gap(6).
			Background(a.pal.Elevated).Border(1, a.pal.Hairline)
		box.Children(func() {
			readonly := !caps.Has(core.CapSend)
			// A text area with Lines grows from one line to four as the person
			// types; Height is not set here, because that would stop it growing.
			in := ui.TextArea(c, &a.composer).Lines(1, 4).FontSize(14).MaxHeight(120)
			// A name for the field itself: a screen reader says "Message"
			// instead of reading the placeholder as the content, and the
			// keyboard test can ask where the focus went.
			in.Label(S("composer.label"))
			in.Placeholder(view.ComposerHint(caps, len(asks) > 0))
			in.Disabled(readonly)
			// Enter sends, Shift+Enter breaks the line: the composer's own
			// hint promises it, so the key has to do it.
			in.OnChange(a.saveDraft)
			in.OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEnter && k.Mods&ui.Shift != 0:
					return false
				case k.Key == ui.KeyEnter:
					a.composer = k.Text()
					a.send()
					k.SetText("")
					return true
				case k.Key == ui.KeyEscape && a.sending:
					a.stopTurn()
					return true
				}
				return false
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if readonly {
					ui.Text(c, S("composer.readonlyHint")).FontSize(11).TextColor(a.pal.Text3)
				} else if len(asks) > 0 {
					ui.Text(c, S("composer.answerFirst")).FontSize(11).TextColor(a.pal.Blocked)
				} else {
					ui.Text(c, S("composer.hint")).FontSize(11).TextColor(a.pal.Text3)
				}
				ui.Spacer(c)
				if caps.Has(core.CapInterrupt) && a.turnRunning() {
					if ui.Button(c, S("composer.stop")).Clicked() {
						a.stopTurn()
					}
				}
				send := ui.PrimaryButton(c, S("composer.send"))
				send.Disabled(readonly || strings.TrimSpace(a.composer) == "" || a.sending)
				if send.Clicked() {
					a.send()
				}
			})
		})
	})
}

// turnRunning reports whether the open session is working.
func (a *App) turnRunning() bool {
	s, ok := a.session()
	return ok && s.Status == core.StatusWorking
}

// askCard is one pending request: a choice for an approval, a field for a
// clarify or a secret.
func (a *App) askCard(c *ui.Context, ask core.Ask) {
	ui.Column(c).Padding(12, 14).Radius(10).Gap(9).
		Background(a.pal.Elevated).
		BorderWidth(0, 0, 0, 2).BorderColor(a.pal.Blocked).Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, view.AskTitle(ask)).FontSize(13).Bold().TextColor(a.pal.Text)
				ui.Spacer(c)
				ui.Text(c, S("ask.badge")).FontSize(10).TextColor(a.pal.Blocked).
					Padding(1, 6).Radius(999).Background(a.pal.Blocked.Alpha(0.12))
			})
			if ask.Body != "" && ask.Body != ask.Title {
				ui.Text(c, ask.Body).FontSize(12).TextColor(a.pal.Text2).Selectable()
			}
			switch ask.Kind {
			case core.AskApproval:
				ui.Row(c).Gap(8).Wrap().Children(func() {
					for _, opt := range ask.Options {
						// The element is built once, with its text set once:
						// building it twice under one parent, or overriding its
						// label, would show the choice twice.
						label := opt.Label
						if opt.Danger {
							label += " ⚠"
						}
						if ui.Button(c, label).Clicked() {
							a.answerAsk(ask, opt.Value, nil, "")
						}
					}
				})
			case core.AskClarify:
				answers := map[string]string{}
				for _, q := range ask.Questions {
					if len(q.Options) > 0 {
						ui.Row(c).Gap(6).Children(func() {
							for _, opt := range q.Options {
								if ui.Button(c, opt).Clicked() {
									answers[q.ID] = opt
									a.answerAsk(ask, "", answers, "")
								}
							}
						})
						continue
					}
					key := ask.ID + "/" + q.ID
					ui.Text(c, q.Question).FontSize(12).TextColor(a.pal.Text2)
					in := ui.TextInput(c, a.askField(key)).Placeholder(q.Question)
					if in.Submitted() && strings.TrimSpace(a.askDrafts[key]) != "" {
						answers[q.ID] = a.askDrafts[key]
						a.answerAsk(ask, "", answers, "")
					}
				}
				if len(ask.Questions) == 1 && len(ask.Questions[0].Options) == 0 {
					q := ask.Questions[0]
					key := ask.ID + "/" + q.ID
					if ui.PrimaryButton(c, S("ask.answer")).Disabled(strings.TrimSpace(a.askDrafts[key]) == "").Clicked() {
						a.answerAsk(ask, "", map[string]string{q.ID: a.askDrafts[key]}, "")
					}
				}
			case core.AskSecret:
				key := ask.ID + "/secret"
				ui.TextInput(c, a.askField(key)).Placeholder(view.AskTitle(ask))
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("ask.secretHint")).FontSize(11).TextColor(a.pal.Text3)
					ui.Spacer(c)
					if ui.PrimaryButton(c, S("ask.answer")).Disabled(strings.TrimSpace(a.askDrafts[key]) == "").Clicked() {
						a.answerAsk(ask, "", nil, a.askDrafts[key])
						delete(a.askDrafts, key)
					}
				})
			}
		})
}

// toastLayer draws the transient messages.
func (a *App) toastLayer(c *ui.Context) {
	ts := a.liveToasts()
	if len(ts) == 0 {
		return
	}
	// Absolutely positioned, not a row in the flow. As a Fill() column it took
	// part in the layout, so while a toast was on screen the whole window was
	// laid out shorter than its own height and the rest stayed black: the
	// interface visibly jumped whenever a message appeared.
	ui.Column(c).Absolute().Left(0).Right(0).Bottom(6).
		AlignItems(ui.Center).Gap(6).Children(func() {
		for _, t := range ts {
			col := a.pal.Text2
			if t.err {
				col = a.pal.Blocked
			}
			ui.Row(c).Padding(8, 14).Radius(10).Background(a.pal.Selected).
				Border(1, a.pal.Hairline).Children(func() {
					ui.Text(c, t.text).FontSize(12).TextColor(col).MaxWidth(520)
				})
		}
	})
}
