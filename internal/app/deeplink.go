package app

import (
	"net/url"
	"strings"

	"github.com/vst93/roost/internal/core"
)

// Deep links are how another program — a notification, a script, a terminal
// alias — puts a session in front of the person:
//
//	roost://session/<source>/<id>   open one session
//	roost://open                    the window, with nothing chosen
//	roost://settings                the settings page
//	roost://search?q=<text>         the palette, already searching
//
// The ids are escaped, because a session id can hold anything a runtime chose.

// scheme is the URL scheme roost registers.
const scheme = "roost"

// HandleURL acts on a deep link, and reports whether it was one roost knows.
//
// An unknown link is not an error the person needs to see: a stale shortcut or
// another app's typo should not open a dialog. It returns false so the caller
// can decide, and the window stays as it was.
func (a *App) HandleURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != scheme {
		return false
	}
	path := strings.Trim(u.Host+u.Path, "/")
	parts := strings.Split(path, "/")
	switch parts[0] {
	case "", "open":
		a.restoreWindow()
		a.refresh()
		return true

	case "settings":
		a.restoreWindow()
		a.openSettings()
		return true

	case "search":
		if a.blockQueueEditNavigation() { a.restoreWindow(); return true }
		q := u.Query().Get("q")
		a.restoreWindow()
		a.openPalette()
		if q != "" {
			a.palette.query = q
			a.searchAll(q)
		}
		return true

	case "session":
		if len(parts) < 3 {
			return false
		}
		src, err := url.PathUnescape(parts[1])
		if err != nil {
			return false
		}
		id, err := url.PathUnescape(strings.Join(parts[2:], "/"))
		if err != nil {
			return false
		}
		a.restoreWindow()
		a.open(core.SessionKey{Source: core.SourceID(src), ID: id})
		return true
	}
	return false
}

// SessionURL is the link that opens one session, which is what a notification
// carries and what a person can paste into a script.
func SessionURL(k core.SessionKey) string {
	return scheme + "://session/" + url.PathEscape(string(k.Source)) + "/" + url.PathEscape(k.ID)
}

// restoreWindow brings the window back if it was minimized or hidden, so a link
// that arrives while roost is in the background is seen.
func (a *App) restoreWindow() {
	if a.win == nil {
		return
	}
	a.win.Restore()
	a.win.Focus()
}

// CommandLineURL finds a deep link in a command line, which is how Windows and
// Linux deliver one: the system starts the app with the URL as an argument.
func CommandLineURL(args []string) string {
	for _, arg := range args {
		if strings.HasPrefix(strings.ToLower(arg), scheme+"://") {
			return arg
		}
	}
	return ""
}

// Restore brings the window forward, which is what a second launch asks for.
func (a *App) Restore() { a.restoreWindow() }
