package app

import (
	"context"
	"fmt"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// A pane can be cut in two, right or down, and each half is its own terminal.
//
// The layout belongs to herdr: the panes inside a tab are real terminals arranged by the
// runtime's own tree, and this window shows one of them at a time. Splitting is therefore
// a request to the runtime, and what comes back is a new pane the window can open — it is
// not a grid this window draws, because a client drawing its own grid would show a
// workspace the terminal does not have.
//
// The buttons are on the terminal's own header, beside the other things a person does to
// the pane they are looking at. Two, not four: a split goes right or down from the pane
// you are in, which is how herdr's API counts them, and "left" and "up" are those same
// cuts seen from the other side.

// splitter is the runtime that can cut a pane for this source.
func (a *App) splitter(source core.SourceID) adapter.Splitter {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected {
		return nil
	}
	splitter, _ := conn.Adapter.(adapter.Splitter)
	return splitter
}

// splitPane cuts the open pane and opens the new half.
//
// The new pane takes the focus, because the reason to split is to work in the new one. The
// old pane keeps running: a split is not a move, and a person who cuts a pane in two wants
// both halves.
func (a *App) splitPane(from core.Session, direction adapter.SplitDirection) {
	splitter := a.splitter(from.Source)
	if splitter == nil || a.splittingPane || a.navigationBlocked() || !a.persistDraft() {
		return
	}
	a.splittingPane = true
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		id, err := splitter.SplitPane(ctx, from, direction)
		if err == nil {
			err = cl.Refresh(ctx, from.Source)
		}
		a.update(func() {
			a.splittingPane = false
			if a.client != cl {
				return
			}
			if err != nil {
				a.toastErr(fmt.Sprintf(S("pane.splitFailed"), err))
				return
			}
			k := core.SessionKey{Source: from.Source, ID: id}
			if _, visible := cl.Session(k); !visible || a.navigationBlocked() {
				a.toast(S("pane.split"))
				return
			}
			a.open(k)
			// The split is one screen with two tiles: show the screen, whether
			// the new pane opened as a terminal on its own or as a conversation.
			if !a.originalTerminalVisible() {
				a.openTerminal()
			}
		})
	}()
}

// splitButtons are the two cuts, on the terminal's header.
//
// They are drawn only when the runtime can do it, and only for a pane that is really
// there: a split of a pane the runtime no longer lists is a request it would refuse.
func (a *App) splitButtons(s core.Session) {
	if a.splitter(s.Source) == nil || s.ID == "" {
		return
	}
	right := bareIconSquare("split-right", S("pane.splitRight"), a.actionSize()).
		Disabled(a.splittingPane).Tooltip(S("pane.splitRightHint"))
	right.OnClick(func() {
		a.splitPane(s, adapter.SplitRight)
	})
	down := bareIconSquare("split-down", S("pane.splitDown"), a.actionSize()).
		Disabled(a.splittingPane).Tooltip(S("pane.splitDownHint"))
	down.OnClick(func() {
		a.splitPane(s, adapter.SplitDown)
	})
}
