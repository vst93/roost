package app

import (
	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/brand"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"image/color"
	"os"
	"runtime"
)

func (a *App) markUnread(k core.SessionKey) {
	if a.hasSel.Get() && a.selected.Get() == k {
		return
	}
	if err := a.local.Stage(k, func(s *store.SessionLocal) {
		s.Unread++
	}); err == nil {
		a.scheduleLocalSave()
		a.setBadge()
	}
}
func (a *App) clearUnread(k core.SessionKey) {
	delete(a.unreadLive, k)
	if a.local.Get(k).Unread == 0 {
		return
	}
	if err := a.local.Stage(k, func(s *store.SessionLocal) {
		s.Unread = 0
	}); err == nil {
		a.scheduleLocalSave()
		a.setBadge()
	}
}
func (a *App) unreadOf(k core.SessionKey) int {
	return a.local.Get(k).Unread
}

// inventoryOfSource maps a source to the module that shows it. It is what lets
// a notification count belong to the module the person is not currently on.
func (a *App) inventoryOfSource(id core.SourceID) inventoryKind {
	if conn, ok := a.client.Conn(id); ok {
		return inventoryOf(conn.Source.Kind)
	}
	if a.settings != nil {
		for _, src := range a.settings.Get().Sources {
			if src.ID == id {
				return inventoryOf(src.Kind)
			}
		}
	}
	return inventoryHermes
}

// inventoryAttention is the number the top-bar module switch shows beside a
// module: events that arrived while it was not open, plus requests waiting on
// the person. urgent marks a pending request, which is the stronger state.
func (a *App) inventoryAttention(kind inventoryKind) (count int, urgent bool) {
	for _, ask := range a.client.Asks() {
		if a.inventoryOfSource(ask.Source) == kind {
			count++
			urgent = true
		}
	}
	for k, st := range a.local.All() {
		if st.Unread > 0 && a.inventoryOfSource(k.Source) == kind {
			count += st.Unread
		}
	}
	return count, urgent
}

func attentionBadgeText(n int) string {
	if n > 99 {
		return "99+"
	}
	return itoa(n)
}

func (a *App) unreadTotal() int {
	total := 0
	for _, st := range // Unread is what arrived in a session the person is not looking at.
	//
	// It is per source and per session, like everything else a person's own state
	// touches, and it is cleared by looking: opening a session is the act of
	// reading it. A count is kept rather than a flag, because "3 new" tells a person
	// whether to go now.
	// markUnread records that something arrived in a session nobody is reading.
	// the person is looking at it: nothing is unread
	// clearUnread forgets what had arrived, which is what opening a session does.
	// unreadOf is how many arrived in one session.
	// unreadTotal is what the window title and the tray icon count: every session's
	// unread, across every source.
	// updateTray keeps the menu bar icon honest: a dot when anything is waiting,
	// and the count in the title on macOS, where a title is drawn beside the icon.
	//
	// A tray that cannot be made (no notification area, a phone) is not an error:
	// the window title carries the same numbers, and the feature is an addition to
	// it rather than a replacement.
	// NewTray makes the menu bar icon, with the entries a person reaches for
	// without finding the window first.
	// trayAvailable reports whether a menu bar or notification area can exist here.
	// trayIcon is the transparent, single-colour version of the exact geometry in
	// the launcher icon. The desktop shell tints template icons as appropriate.
	a.local.All() {
		total += st.Unread
	}
	return total
}
func (a *App) updateTray(ask, unread int) {
	title := ""
	if n := ask + unread; n > 0 {
		title = itoa(n)
	}
	tip := "roost"
	switch {
	case ask > 0:
		tip = S("tray.waiting")
	case unread > 0:
		tip = S("tray.unread")
	}
	// Keep the last tray state even when this platform has no tray, so a
	// test can assert that reading a session really pushes a cleared count.
	a.trayTitle, a.trayTip = title, tip
	if a.tray == nil {
		return
	}
	a.tray.SetTitle(title)
	a.tray.SetToolTip(tip)
}
func itoa(n int) string {
	if n <= 0 {
		return ""
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
func (a *App) NewTray() {
	if !trayAvailable() {
		a.setBadge()
		return
	}
	icon := trayIcon()
	t, err := mygo.NewTray(mygo.TrayOptions{ID: "roost", Icon: icon, IconIsTemplate: true, ToolTip: "roost", Menu: mygo.NewMenu([]*mygo.MenuItem{{Label: i18n.S("tray.open"), Click: func(*mygo.MenuItem, *mygo.Window) {
		a.restoreWindow()
	}}, {Type: mygo.MenuItemSeparator}, {Label: i18n.S("header.settings"), Click: func(*mygo.MenuItem, *mygo.Window) {
		a.restoreWindow()
		a.openSettings()
	}}, {Type: mygo.MenuItemSeparator}, {Role: mygo.RoleQuit}})})
	if err != nil {
		return
	}
	t.OnClick(func() {
		a.restoreWindow()
	})
	a.tray = t
	a.setBadge()
}
func trayAvailable() bool {
	switch runtime.GOOS {
	case "ios", "android", "js":
		return false
	case "linux":
		return os.Getenv("XDG_CURRENT_DESKTOP") != ""
	}
	return true
}
func trayIcon() []byte {
	return brand.MarkPNG(32, color.NRGBA{A: 0xff})
}
