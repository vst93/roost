package app

import (
	"time"

	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// A connection that blinks is not an outage. Mobile operating systems tear
// sockets down while an app is in the background, and a phone returning to the
// foreground almost always fails its first request before the reconnect lands.
// Painting that moment red made every app switch look like a failure, so
// connection trouble is shown only once it has lasted.
const (
	// connTroubleQuiet is how long a link that dropped may stay reconnecting
	// before the interface calls it out.
	connTroubleQuiet = 2 * time.Second
	// connResumeQuiet is the window after returning to the foreground or onto
	// a new network. Sources that were connected then get this long to recover
	// before their errors show.
	connResumeQuiet = 5 * time.Second
)

// trackConnStates records when each source's connection started failing, so a
// brief reconnect can be kept quiet and a real outage still shown once it
// lasts, and reports the sources that just moved from non-connected to
// connected. It runs on the UI side before a revision is rendered.
func (a *App) trackConnStates() []core.SourceID {
	if a.client == nil {
		return nil
	}
	now := time.Now()
	started := false
	var reconnected []core.SourceID
	a.connErrMu.Lock()
	if a.connDownSince == nil {
		a.connDownSince = map[core.SourceID]time.Time{}
	}
	if a.connStates == nil {
		a.connStates = map[core.SourceID]client.State{}
	}
	seen := map[core.SourceID]bool{}
	for _, conn := range a.client.Conns() {
		id := conn.Source.ID
		seen[id] = true
		prev, known := a.connStates[id]
		a.connStates[id] = conn.State
		if conn.State == client.StateConnected {
			delete(a.connDownSince, id)
			if known && prev != client.StateConnected {
				reconnected = append(reconnected, id)
			}
			continue
		}
		if _, ok := a.connDownSince[id]; !ok {
			a.connDownSince[id] = now
			started = true
		}
	}
	for id := range a.connStates {
		if !seen[id] {
			delete(a.connStates, id)
			delete(a.connReconnectRefresh, id)
		}
	}
	a.connErrMu.Unlock()
	if started {
		a.scheduleConnTroubleReveal(connTroubleQuiet)
	}
	return reconnected
}

func containsSourceID(ids []core.SourceID, id core.SourceID) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// markConnRefreshed notes that a reconnected source's open view was already
// refreshed on the state-change callback, so the source-wide push that follows
// does not read it twice.
func (a *App) markConnRefreshed(ids []core.SourceID) {
	if len(ids) == 0 || !a.hasSel.Get() {
		return
	}
	selected := a.selected.Peek().Source
	a.connErrMu.Lock()
	if a.connReconnectRefresh == nil {
		a.connReconnectRefresh = map[core.SourceID]bool{}
	}
	for _, id := range ids {
		if id == selected {
			a.connReconnectRefresh[id] = true
		}
	}
	a.connErrMu.Unlock()
}

func (a *App) takeConnRefreshed(id core.SourceID) bool {
	if id == "" {
		return false
	}
	a.connErrMu.Lock()
	ok := a.connReconnectRefresh[id]
	if ok {
		delete(a.connReconnectRefresh, id)
	}
	a.connErrMu.Unlock()
	return ok
}

// refreshAfterReconnect reads the open view once as soon as a source returns
// from a non-connected state instead of waiting for the list interval: the
// transcript reloads and every mounted terminal pane restarts its snapshot
// read, replacing the stale screen with a fresh one when it lands.
func (a *App) refreshAfterReconnect(source core.SourceID) {
	if a == nil || a.client == nil || source == "" || !a.hasSel.Get() || a.selected.Peek().Source != source {
		return
	}
	if conn, ok := a.client.Conn(source); !ok || conn.State != client.StateConnected {
		return
	}
	if a.originalTerminalVisible() {
		found := false
		for _, t := range a.terms {
			if t != nil && t.key.Source == source {
				a.restartTerminalPaneRead(t)
				found = true
			}
		}
		if !found && a.term != nil && a.term.original && a.term.key.Source == source {
			a.restartTerminalPaneRead(a.term)
		}
	}
	s, ok := a.session()
	if !ok {
		return
	}
	if s.TerminalOnly {
		if !a.originalTerminalVisible() {
			a.openTerminal()
		}
		return
	}
	if a.terminalOnly() {
		return
	}
	a.transcriptOlder.Set(false)
	a.loadingQuiet = false
	a.load(a.selected.Peek())
}

// scheduleConnTroubleReveal repaints once a quiet window has passed, so a
// problem that is still there after being hidden comes on screen.
func (a *App) scheduleConnTroubleReveal(delay time.Duration) {
	if delay <= 0 {
		return
	}
	time.AfterFunc(delay, func() {
		if a.ctx == nil || a.ctx.Err() != nil {
			return
		}
		a.update(func() { a.bump() })
	})
}

// connTroubleHidden reports whether a source's current connection trouble is
// still inside its quiet window and should not be shown yet. A source that has
// never connected is a real error at once; only a link that worked and is
// retrying (or one that was healthy when the app resumed) gets the quiet.
func (a *App) connTroubleHidden(source core.SourceID) bool {
	if a.client == nil || source == "" {
		return false
	}
	conn, ok := a.client.Conn(source)
	if !ok {
		return false
	}
	now := time.Now()
	a.connErrMu.Lock()
	defer a.connErrMu.Unlock()
	if a.resumeHealthy[source] && !a.resumeAt.IsZero() && now.Sub(a.resumeAt) < connResumeQuiet {
		return true
	}
	if conn.State != client.StateReconnecting {
		return false
	}
	since, ok := a.connDownSince[source]
	if !ok {
		return false
	}
	if now.Sub(since) < connTroubleQuiet {
		return true
	}
	return !a.resumeAt.IsZero() && since.After(a.resumeAt) && now.Sub(a.resumeAt) < connResumeQuiet
}

// reachable is what the interface treats as connected: a source in its quiet
// reconnect window keeps showing its content instead of flipping to offline
// and back. Sends still check the real connection.
func (a *App) reachable(k core.SessionKey) bool {
	return a.connected(k) || a.connTroubleHidden(k.Source)
}

// visibleLoadErr is the transcript read failure the page should show, or nil
// while it is just the quiet reconnect after a resume.
func (a *App) visibleLoadErr() error {
	err := a.loadErr.Peek()
	if err == nil {
		return nil
	}
	if a.connTroubleHidden(a.selected.Peek().Source) {
		return nil
	}
	return err
}
