package app

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/view"
)

// Menu is the application menu: the standard edit and window roles a person
// expects on a desktop, plus roost's own.
func (a *App) Menu() *mygo.Menu {
	click := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if a.requestPanel == nil && a.shortcutPanel == nil && a.titlePanel == nil && (a.queueDetail == nil || a.queueDetail.edit == nil) {
				fn()
			}
		}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "roost", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			{Type: mygo.MenuItemSeparator},
			{Label: i18n.S("header.settings"), Accelerator: "CmdOrCtrl+,", Click: click(a.openSettings)},
			{Type: mygo.MenuItemSeparator},
			{Role: mygo.RoleHide},
			{Role: mygo.RoleQuit},
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo},
			{Role: mygo.RoleRedo},
			{Type: mygo.MenuItemSeparator},
			{Role: mygo.RoleCut},
			{Role: mygo.RoleCopy},
			{Role: mygo.RolePaste},
			{Role: mygo.RoleSelectAll},
		}},
		{Label: "View", Submenu: []*mygo.MenuItem{
			{Label: S("help.title"), Click: click(a.openShortcutHelp)},
			{Label: S("requests.title"), Click: click(a.openRequests)},
			{Label: S("nav.back"), Click: click(func() { a.navigateConversation(-1) })},
			{Label: S("nav.forward"), Click: click(func() { a.navigateConversation(1) })},
			{Label: i18n.S("palette.title"), Accelerator: "CmdOrCtrl+K", Click: click(a.openPalette)},
			{Label: i18n.S("header.search"), Accelerator: "CmdOrCtrl+F", Click: click(func() {
				a.openFind()
			})},
			{Label: i18n.S("header.refresh"), Accelerator: "CmdOrCtrl+R", Click: click(func() {
				if a.hasSel {
					a.refreshSource(a.selected.Source)
				}
			})},
			{Type: mygo.MenuItemSeparator},
			{Role: mygo.RoleToggleFullScreen},
		}},
		{Label: "Window", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleMinimize},
			{Role: mygo.RoleZoom},
		}},
	})
}

// shortcuts are the window-level keys: choosing a session, and the settings.
func (a *App) shortcuts(c *ui.Context) {
	if a.requestPanel != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.dismissRequestLayer()
		}
		return
	}
	if a.titlePanel != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.closeLocalTitle()
		}
		return
	}
	if a.shortcutPanel != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.closeShortcutHelp()
		}
		return
	}
	if !a.shortcutHelpBlocked() && c.Shortcut(0, ui.KeyF1) {
		a.openShortcutHelp()
		return
	}
	if a.drafts != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			if a.drafts.detail != nil {
				a.drafts.detail = nil
			} else {
				a.closeDrafts()
			}
		}
		return
	}
	if a.localRecovery {
		if c.Shortcut(0, ui.KeyEscape) {
			a.localRecovery = false
		}
		return
	}
	if a.groupManager != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.closeGroupManager()
		}
		return
	}
	// A queue item belongs to one session. Do not run background navigation
	// or send shortcuts while inspecting/confirming removal of that item.
	if a.queueDetail != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.closeQueueDetail()
		}
		return
	}
	if a.queues != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.closeQueues()
		}
		return
	}
	if !a.navigationBlocked() {
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyH) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyH) {
			if wide(c) || !a.hasSel {
				a.cycleInventory()
				return
			}
			a.showSessionList()
			if !a.hasSel {
				a.cycleInventory()
			}
			return
		}
		if (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyT) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyT)) && a.hasOriginalTerminal() && !a.terminalOnly() {
			a.openTerminal()
			return
		}
		if (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyLeft)) || c.Shortcut(ui.Cmd, ui.KeyBracketLeft) {
			a.navigateConversation(-1)
			return
		}
		if (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyRight)) || c.Shortcut(ui.Cmd, ui.KeyBracketRight) {
			a.navigateConversation(1)
			return
		}
	}
	if !a.palette.open && !a.newChat.open && !a.confirm.open && a.screen == ScreenChat &&
		(c.Shortcut(ui.Cmd|ui.Shift, ui.KeyO) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyO)) {
		a.openQueues()
		return
	}
	if !a.palette.open && !a.newChat.open && !a.confirm.open && a.screen == ScreenChat &&
		(c.Shortcut(ui.Cmd|ui.Shift, ui.KeyD) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyD)) {
		a.openDrafts()
		return
	}
	if !a.palette.open && !a.newChat.open && !a.confirm.open && a.screen == ScreenChat &&
		(c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyG)) {
		k := core.SessionKey{}
		if a.hasSel {
			k = a.selected
		}
		a.openGroupManager(k)
		return
	}
	if !a.palette.open && !a.newChat.open && !a.confirm.open &&
		(c.Shortcut(ui.Cmd|ui.Shift, ui.KeyJ) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyJ)) {
		a.nextNeeds()
		return
	}
	// Cmd/Ctrl+1..9 opens the nth session of the sidebar, which is how a person
	// moves between what needs them without reaching for the pointer.
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, key := range keys {
		if c.Shortcut(ui.Cmd, key) || c.Shortcut(ui.Ctrl, key) {
			n := 0
			for _, it := range a.sidebarItems() {
				if it.header {
					continue
				}
				if n == i {
					a.open(it.row.Session.Key())
					return
				}
				n++
			}
		}
	}
	if c.Shortcut(ui.Cmd, ui.KeyComma) || c.Shortcut(ui.Ctrl, ui.KeyComma) {
		a.openSettings()
	}
	if runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyK) || !a.terminalHasKeyboardFocus() && (c.Shortcut(ui.Cmd, ui.KeyK) || c.Shortcut(ui.Ctrl, ui.KeyK)) {
		a.openPalette()
	}
	if !a.termOpen && (c.Shortcut(ui.Cmd, ui.KeyF) || c.Shortcut(ui.Ctrl, ui.KeyF)) {
		a.openFind()
	}
	// Escape backs out of whatever is on top, one layer at a time: palette,
	// then settings, then the find bar. A keyboard path that can only go
	// forwards is not a keyboard path.
	if (!a.terminalHasKeyboardFocus() || a.navigationBlocked()) && c.Shortcut(0, ui.KeyEscape) {
		switch {
		case a.palette.open:
			a.closePalette()
		case a.confirm.open:
			a.confirm.open = false
		case a.newChat.open:
			a.closeNewChat()
		case a.screen == ScreenSettings:
			a.backSettings(compactSettings(c))
			a.refresh()
		case a.originalTerminalVisible() && a.terminalOnly() && !wide(c):
			a.showSessionList()
		case a.termOpen && !a.terminalOnly():
			a.closeTerminal()
		case a.searching:
			a.closeFind()
		}
	}
}

// notify tells the person that an agent needs them, once per request.
//
// Only a blocked session earns a notification: a session that finished is not
// an interruption, and a window that cries wolf gets muted.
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
	n := mygo.NewNotification(mygo.NotificationOptions{
		Title: view.AskTitle(ask),
		Body:  a.sessionTitle(session),
	})
	n.OnClick(func() {
		a.open(core.SessionKey{Source: ask.Source, ID: ask.Session})
	})
	_ = n.Show()
}

// setBadge keeps the window title honest about what is waiting.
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
