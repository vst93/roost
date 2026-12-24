package app

import (
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/view"
)

func (a *App) Menu() *mygo.Menu {
	click := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if a.requestPanel == nil && a.shortcutPanel == nil && a.herdrGuide == nil && a.titlePanel == nil && a.paneLabelPanel == nil && (a.queueDetail == nil || a.queueDetail.edit == nil) {
				fn()
			}
		}
	}
	acc := func(id string) string { return a.shortcutChord(id).Accelerator() }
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
	mygo.MenuItem{{Label: "roost", Submenu: []*mygo.MenuItem{{Role: mygo.RoleAbout}, {Label: S("update.checkForUpdates"), Click: click(a.OpenUpdates)}, {Type: mygo.MenuItemSeparator}, {Label: i18n.S("header.settings"), Accelerator: acc("settings"), Click: click(func() {
		a.performShortcut("settings")
	})}, {Label: S("herdr.guideOpen"), Click: click(a.openHerdrGuide)}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleHide}, {Role: mygo.RoleQuit}}}, {Label: "Edit", Submenu: []*mygo.MenuItem{{Role: mygo.RoleUndo}, {Role: mygo.RoleRedo}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleCut}, {Role: mygo.RoleCopy}, {Role: mygo.RolePaste}, {Role: mygo.RoleSelectAll}}}, {Label: "View", Submenu: []*mygo.MenuItem{{Label: S("help.title"), Accelerator: acc("guide"), Click: click(func() {
		a.performShortcut("guide")
	})}, {Label: S("requests.title"), Click: click(a.openRequests)}, {Label: S("nav.back"), Accelerator: acc("back"), Click: click(func() {
		a.performShortcut("back")
	})}, {Label: S("nav.forward"), Accelerator: acc("forward"), Click: click(func() {
		a.performShortcut("forward")
	})}, {Label: S("shortcuts.search"), Accelerator: acc("search"), Click: click(func() {
		a.performShortcut("search")
	})}, {Label: S("shortcuts.find"), Accelerator: acc("find"), Click: click(func() {
		a.performShortcut("find")
	})}, {Label: i18n.S("header.refresh"), Accelerator: acc("refresh"), Click: click(func() {
		a.performShortcut("refresh")
	})}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleToggleFullScreen}}}, {Label: "Window", Submenu: []*mygo.MenuItem{{Role: mygo.RoleMinimize}, {Role: mygo.RoleZoom}}}})
}
func (a *App) shortcuts() {
	// Escape always backs out of the top layer: it is fixed interaction, not
	// a command a person rebinds.
	ui.Shortcut(0, ui.KeyEscape, a.shortcutEscape)
	// Every configurable command is registered from the current settings.
	// The dynamic key changes only when a binding or the primary modifier
	// changes, so a refresh elsewhere leaves the window's shortcuts in place.
	ui.DynamicOn(func() string {
		a.rev.Get()
		return a.shortcutRegistrationKey()
	}, func(_ string) {
		for _, binding := range a.registeredShortcuts() {
			id := binding.id
			chord := binding.chord
			ui.Shortcut(chord.Mods, chord.Key, func() {
				a.performShortcut(id)
			})
		}
	})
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
	case a.paneLabelPanel != nil:
		a.closePaneLabel()
	case a.herdrGuide != nil:
		a.closeHerdrGuide()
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
	if a.requestPanel != nil || a.titlePanel != nil || a.paneLabelPanel != nil || a.shortcutPanel != nil || a.herdrGuide != nil || a.drafts != nil || a.localRecovery || a.queueDetail != nil || a.queues != nil {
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
	asks, unread := a.anyAsk(), a.unreadTotal()
	n := tasks + unread
	title := "roost"
	if n > 0 {
		title = fmt.Sprintf("roost · %d", n)
	}
	if a.win != nil {
		a.win.SetTitle(title)
	}
	a.updateTray(tasks, unread)
}
