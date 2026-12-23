package app

import (
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/view"
	"runtime"
)

func (a *App) Menu() *mygo.Menu {
	click := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if a.requestPanel == nil && a.shortcutPanel == nil && a.titlePanel == nil && (a.queueDetail == nil || a.queueDetail.edit == nil) {
				fn()
			}
		}
	}
	return mygo.NewMenu([]* // Menu is the application menu: the standard edit and window roles a person
	// expects on a desktop, plus roost's own.
	// shortcuts are the window-level keys: choosing a session, and the settings.
	// They are registered once, as the view is made, and each handler reads the
	// state it acts on when the key is pressed.
	// Cmd/Ctrl+1..9 opens the nth session of the sidebar, which is how a person
	// moves between what needs them without reaching for the pointer.
	// shortcutEscape backs out of whatever is on top, one layer at a time: a
	// panel, the palette, settings, then the find bar. A keyboard path that can
	// only go forwards is not a keyboard path.
	// notify tells the person that an agent needs them, once per request.
	//
	// Only a blocked session earns a notification: a session that finished is not
	// an interruption, and a window that cries wolf gets muted.
	// setBadge keeps the window title honest about what is waiting.
	mygo.MenuItem{{Label: "roost", Submenu: []*mygo.MenuItem{{Role: mygo.RoleAbout}, {Type: mygo.MenuItemSeparator}, {Label: i18n.S("header.settings"), Accelerator: "CmdOrCtrl+,", Click: click(a.openSettings)}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleHide}, {Role: mygo.RoleQuit}}}, {Label: "Edit", Submenu: []*mygo.MenuItem{{Role: mygo.RoleUndo}, {Role: mygo.RoleRedo}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleCut}, {Role: mygo.RoleCopy}, {Role: mygo.RolePaste}, {Role: mygo.RoleSelectAll}}}, {Label: "View", Submenu: []*mygo.MenuItem{{Label: S("help.title"), Click: click(a.openShortcutHelp)}, {Label: S("requests.title"), Click: click(a.openRequests)}, {Label: S("nav.back"), Click: click(func() {
		a.navigateConversation(-1)
	})}, {Label: S("nav.forward"), Click: click(func() {
		a.navigateConversation(1)
	})}, {Label: i18n.S("sidebar.searchLabel"), Accelerator: "CmdOrCtrl+K", Click: click(a.focusSidebarSearch)}, {Label: i18n.S("header.search"), Accelerator: "CmdOrCtrl+F", Click: click(func() {
		a.openFind()
	})}, {Label: i18n.S("header.refresh"), Accelerator: "CmdOrCtrl+R", Click: click(func() {
		if a.hasSel.Get() {
			a.refreshSource(a.selected.Get().Source)
		}
	})}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleToggleFullScreen}}}, {Label: "Window", Submenu: []*mygo.MenuItem{{Role: mygo.RoleMinimize}, {Role: mygo.RoleZoom}}}})
}
func (a *App) shortcuts() {
	ui.Shortcut(0, ui.KeyEscape, a.shortcutEscape)
	ui.Shortcut(0, ui.KeyF1, func() {
		if !a.shortcutHelpBlocked() {
			a.openShortcutHelp()
		}
	})
	cycle := func() {
		if a.navigationBlocked() {
			return
		}
		if wide() || !a.hasSel.Get() {
			a.cycleInventory()
			return
		}
		a.showSessionList()
		if !a.hasSel.Get() {
			a.cycleInventory()
		}
	}
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyH, cycle)
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyH, cycle)
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyT, a.toggleTerminalShortcut)
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyT, a.toggleTerminalShortcut)
	back, forward := func() {
		if !a.navigationBlocked() {
			a.navigateConversation(-1)
		}
	}, func() {
		if !a.navigationBlocked() {
			a.navigateConversation(1)
		}
	}
	if runtime.GOOS != "darwin" {
		ui.Shortcut(ui.Alt, ui.KeyLeft, back)
		ui.Shortcut(ui.Alt, ui.KeyRight, forward)
	}
	ui.Shortcut(ui.Cmd, ui.KeyBracketLeft, back)
	ui.Shortcut(ui.Cmd, ui.KeyBracketRight, forward)
	idle := func(fn func()) {
		if a.newChat.open || a.confirm.open || a.screen.Get() != ScreenChat {
			return
		}
		fn()
	}
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() {
		idle(a.openQueues)
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyO, func() {
		idle(a.openQueues)
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyD, func() {
		idle(a.openDrafts)
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyD, func() {
		idle(a.openDrafts)
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyJ, func() {
		if a.newChat.open || a.confirm.open {
			return
		}
		a.nextNeeds()
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyJ, func() {
		if a.newChat.open || a.confirm.open {
			return
		}
		a.nextNeeds()
	})
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, key := range keys {
		index := i
		open := func() {
			n := 0
			for _, it := range a.sidebarItems() {
				if it.header {
					continue
				}
				if n == index {
					a.open(it.row.Session.Key())
					return
				}
				n++
			}
		}
		ui.Shortcut(ui.Cmd, key, open)
		ui.Shortcut(ui.Ctrl, key, open)
	}
	ui.Shortcut(ui.Cmd, ui.KeyComma, a.openSettings)
	ui.Shortcut(ui.Ctrl, ui.KeyComma, a.openSettings)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if runtime.GOOS == "darwin" || !a.terminalHasKeyboardFocus() {
			a.focusSidebarSearch()
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyK, func() {
		if !a.terminalHasKeyboardFocus() {
			a.focusSidebarSearch()
		}
	})
	find := func() {
		if !a.termOpen.Get() {
			a.openFind()
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyF, find)
	ui.Shortcut(ui.Ctrl, ui.KeyF, find)
}

// toggleTerminalShortcut shows the terminal over a conversation, or returns
// to the conversation. It is also called from the terminal grid on platforms
// where the grid would otherwise consume the Ctrl+Shift+T key before the
// window shortcut sees it.
func (a *App) toggleTerminalShortcut() {
	if a.navigationBlocked() || !a.hasOriginalTerminal() || a.terminalOnly() {
		return
	}
	a.openTerminal()
}

func (a *App) shortcutEscape() {
	if a.phone() {
		// On a phone the back key dismisses the keyboard before it leaves
		// the page: the focused field keeps the keyboard until focus goes,
		// and settings used to navigate back while the keyboard stayed up.
		if c := ui.Current(); c.FocusTakesText() {
			c.ClearFocus()
			return
		}
	}
	switch {
	case a.attachmentPreview != nil:
		a.closeAttachmentPreview()
		return
	case a.requestPanel != nil:
		a.dismissRequestLayer()
	case a.titlePanel != nil:
		a.closeLocalTitle()
	case a.shortcutPanel != nil:
		a.closeShortcutHelp()
	case a.drafts != nil:
		if a.drafts.detail != nil {
			a.drafts.detail = nil
		} else {
			a.closeDrafts()
		}
	case a.localRecovery:
		a.localRecovery = false
	case a.queueDetail != nil:
		a.closeQueueDetail()
	case a.queues != nil:
		a.closeQueues()
	}
	if a.requestPanel != nil || a.titlePanel != nil || a.shortcutPanel != nil || a.drafts != nil || a.localRecovery || a.queueDetail != nil || a.queues != nil {
		return
	}
	if a.terminalHasKeyboardFocus() && !a.navigationBlocked() {
		return
	}
	switch {
	case a.confirm.open:
		a.confirm.open = false
	case a.newChat.open:
		a.closeNewChat()
	case a.screen.Get() == ScreenSettings:
		a.backSettings(compactSettings())
		a.refresh()
	case a.phone() && a.mobileDrawer != nil && a.mobileDrawer.Get():
		a.mobileDrawer.Set(false)
		a.refresh()
	case a.originalTerminalVisible() && a.terminalOnly() && !wide():
		a.showSessionList()
	case a.termOpen.Get() && !a.terminalOnly():
		a.returnToChat()
	case a.searching.Get():
		a.closeFind()
	case a.phone() && a.hasSel.Get() && !wide():
		// On a phone the conversation is a page pushed over the list: the
		// system back returns to the list, as the swipe does.
		a.showSessionList()
	}
}
func (a *App) notify(ask core.Ask) {
	s := a.settings.Get()
	if !s.Notify {
		return
	}
	if a.notified == nil {
		a.notified = map[core.AskKey]bool{}
	}
	if a.notified[ask.Key()] {
		return
	}
	a.notified[ask.Key()] = true
	session, _ := a.client.Session(core.SessionKey{Source: ask.Source, ID: ask.Session})
	n := mygo.NewNotification(mygo.NotificationOptions{Title: view.AskTitle(ask), Body: a.sessionTitle(session)})
	n.OnClick(func() {
		a.open(core.SessionKey{Source: ask.Source, ID: ask.Session})
	})
	_ = n.Show()
}
func (a *App) setBadge() {
	if a.win == nil {
		return
	}
	n := a.anyAsk()
	title := "roost"
	if n > 0 {
		title = fmt.Sprintf("roost · %d", n)
	}
	a.win.SetTitle(title)
}
