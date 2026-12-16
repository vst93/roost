package app

import (
	"context"
	"fmt"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"time"
)

func (a *App) closable(s core.Session) bool {
	if a.sessionInventoryKind(s) != inventoryHerdr {
		return false
	}
	conn, ok := a.client.Conn(s.Source)
	if !ok || conn.State != client.StateConnected {
		return false
	}
	_, ok = conn.Adapter.(adapter.Closer)
	return ok
}
func (a *App) closeSession(s core.Session) {
	if !a.closable(s) || a.closingSession {
		return
	}
	conn, ok := a.client.Conn(s.Source)
	if !ok {
		return
	}
	closer, ok := conn.Adapter.(adapter.Closer)
	if !ok {
		return
	}
	a.closingSession = true
	cl := a.client
	wasOpen := a.hasSel.Get() && a.selected.Get() == s.Key()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := closer.CloseSession(ctx, s)
		if err == nil {
			err = cl.Refresh(ctx, s.Source)
		}
		a.update(func() {
			a.closingSession = false
			if a.client != cl {
				return
			}
			if err != nil {
				a.toastErr(fmt.Sprintf(S("terminal.closeFailed"), err))
				return
			}
			if wasOpen && a.selected.Get() == s.Key() {
				a.showSessionList()
			}
		})
	}()
}
func (a *App) closeButton(s core.Session) {
	if !a.closable(s) {
		return
	}
	label := S("pane.close")
	b := bareIconSquare("close", label, a.actionSize()).Disabled(a.closingSession)
	b.Tooltip(label)
	b.OnClick(func() {
		a.closeSession(s)
	})
}

// A herdr pane can be closed from this window: it is a live thing, and closing it is
// what closing it in the terminal does.
//
// A conversation cannot. A Hermes chat and a saved history file are records of
// something that already happened; "closing" one would either mean deleting a
// record this window does not own, or hiding it, and a hide is a filter with a worse
// name. So the action exists exactly where the thing is live.
// closable reports whether a session is a live pane this window can close.
// closeSession asks the runtime to close a pane, then re-reads the list.
//
// The pane is not removed here. herdr decides what closing a pane means — a tab with
// no panes goes, a workspace with no tabs goes — and it may refuse outright, as it
// does for the last pane of a worktree group. So the list that follows is the
// runtime's answer rather than this window's assumption, and a refusal is shown
// instead of swallowed.
// A closed pane takes the conversation with it: what is on screen is a
// pane that no longer exists, so the window goes back to the list
// rather than showing the last frame of a dead terminal.
// closeButton is the header's close control, drawn at the same size as the
// actions beside it. It is shown whenever the pane can be closed rather than
// hidden while holding its slot open: an empty gap in the cluster reads as a
// layout mistake.
//
// It is a real button with a real hit area rather than a mark that happens to be
// clickable: a control a person only finds by accident has to be one they can also
// reach from the keyboard, and a row's trailing marks are not that.
