package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

// Unread is what arrived in a session the person is not looking at.
//
// It is per source and per session, like everything else a person's own state
// touches, and it is cleared by looking: opening a session is the act of
// reading it. A count is kept rather than a flag, because "3 new" tells a person
// whether to go now.

// markUnread records that something arrived in a session nobody is reading.
func (a *App) markUnread(k core.SessionKey) {
	if a.hasSel && a.selected == k {
		return // the person is looking at it: nothing is unread
	}
	a.local.Update(k, func(s *store.SessionLocal) { s.Unread++ })
}

// clearUnread forgets what had arrived, which is what opening a session does.
func (a *App) clearUnread(k core.SessionKey) {
	if a.local.Get(k).Unread == 0 {
		return
	}
	a.local.Update(k, func(s *store.SessionLocal) { s.Unread = 0 })
}

// unreadOf is how many arrived in one session.
func (a *App) unreadOf(k core.SessionKey) int { return a.local.Get(k).Unread }

// unreadTotal is what the window title and the tray icon count: every session's
// unread, across every source.
func (a *App) unreadTotal() int {
	total := 0
	for _, st := range a.local.All() {
		total += st.Unread
	}
	return total
}

// updateTray keeps the menu bar icon honest: a dot when anything is waiting,
// and the count in the title on macOS, where a title is drawn beside the icon.
//
// A tray that cannot be made (no notification area, a phone) is not an error:
// the window title carries the same numbers, and the feature is an addition to
// it rather than a replacement.
func (a *App) updateTray(ask, unread int) {
	if a.tray == nil {
		return
	}
	title := ""
	if n := ask + unread; n > 0 {
		title = itoa(n)
	}
	a.tray.SetTitle(title)
	switch {
	case ask > 0:
		a.tray.SetToolTip(S("tray.waiting"))
	case unread > 0:
		a.tray.SetToolTip(S("tray.unread"))
	default:
		a.tray.SetToolTip("roost")
	}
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

// NewTray makes the menu bar icon, with the entries a person reaches for
// without finding the window first.
func (a *App) NewTray() {
	if !trayAvailable() {
		return
	}
	icon := trayIcon()
	t, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "roost",
		Icon:           icon,
		IconIsTemplate: true,
		ToolTip:        "roost",
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: i18n.S("tray.open"), Click: func(*mygo.MenuItem, *mygo.Window) { a.restoreWindow() }},
			{Type: mygo.MenuItemSeparator},
			{Label: i18n.S("header.settings"), Click: func(*mygo.MenuItem, *mygo.Window) {
				a.restoreWindow()
				a.openSettings()
			}},
			{Type: mygo.MenuItemSeparator},
			{Role: mygo.RoleQuit},
		}),
	})
	if err != nil {
		return
	}
	t.OnClick(func() { a.restoreWindow() })
	a.tray = t
	a.updateTray(a.anyAsk(), a.unreadTotal())
}

// trayAvailable reports whether a menu bar or notification area can exist here.
//
// A phone has none. So does a bare X server with no desktop: GTK's tray blocks
// waiting for a StatusNotifierItem host that will never answer, which hangs the
// main thread before the window is drawn — a headless run of the real window
// found that. A desktop sets XDG_CURRENT_DESKTOP; a bare X server does not.
func trayAvailable() bool {
	switch runtime.GOOS {
	case "ios", "android", "js":
		return false
	case "linux":
		return os.Getenv("XDG_CURRENT_DESKTOP") != ""
	}
	return true
}

// trayIcon draws the menu bar mark: the nest from the app icon, in one color,
// as macOS, Windows and Linux each tint a template icon themselves.
//
// It is drawn rather than shipped as a file so it stays in step with the app
// icon: both are the same three shapes.
func trayIcon() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ink := color.NRGBA{0, 0, 0, 255}

	cx, cy := float64(size)/2, float64(size)/2
	// The rim, open at the top.
	const r, thick = 11.0, 2.6
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			dx, dy := fx-cx, fy-cy
			d := math.Hypot(dx, dy)
			if math.Abs(d-r) > thick/2 {
				continue
			}
			ang := math.Atan2(dy, dx)
			if ang < 0 {
				ang += 2 * math.Pi
			}
			// The opening, between 52 and 308 degrees, as the app icon has it.
			if ang > 52*math.Pi/180 && ang < 308*math.Pi/180 {
				continue
			}
			img.SetNRGBA(x, y, ink)
		}
	}
	// The one that came home.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if math.Hypot(fx-cx, fy-cy-0.5) <= 4.2 {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}
