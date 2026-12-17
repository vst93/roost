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
//	roost://search?q=<text>         the session-list search, already searching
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
	// roost://settings puts the verb in the host; roost://session/src/id puts it in
	// the path. Both are read, with the host first so the two forms agree.
	//
	// Segments are split *before* decoding: u.Path has already been decoded, so a
	// source or session id containing "/" (which SessionURL escapes as %2F) would
	// be ill split — "a%2Fb" became two parts and the link opened source "a" with
	// session "b/x/y".
	segments := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	parts := make([]string, 0, len(segments)+1)
	if host := u.Hostname(); host != "" {
		parts = append(parts, host) // the host is not escaped in a URL, so it is used as is
	}
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		decoded, derr := url.PathUnescape(seg)
		if derr != nil {
			return false
		}
		parts = append(parts, decoded)
	}
	if len(parts) == 0 {
		return false
	}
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
		if a.blockQueueEditNavigation() {
			a.restoreWindow()
			return true
		}
		q := u.Query().Get("q")
		a.restoreWindow()
		if a.screen.Get() == ScreenSettings {
			a.closeSettings()
		}
		a.setSidebarQuery(q)
		a.focusSidebarSearch()
		return true

	case "session":
		// Exactly three segments: "session", the source and the id. An id that
		// contains "/" arrives as one segment because SessionURL escapes it, so a
		// link with more segments is a different (unknown) link, not a session
		// whose id happens to contain slashes.
		if len(parts) != 3 {
			return false
		}
		src, id := parts[1], parts[2]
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
