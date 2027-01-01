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

// maxScreenPanes is the most panes one tab may hold, across both split
// directions together: one pane plus three cuts. Past it the cut buttons are
// disabled and a cut request is refused, so a screen cannot grow into a grid
// of slivers that no terminal can draw.
const maxScreenPanes = 4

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
	if splitter == nil || a.splittingPane || a.navigationBlocked() || a.splitLimitReached(from) || !a.persistDraft() {
		return
	}
	a.splittingPane = true
	stageOpen := a.phone() && a.mobileDeckStageOpen()
	cl := a.client
	stageLayout := adapter.Layout{}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		id, err := splitter.SplitPane(ctx, from, direction)
		if err == nil {
			err = cl.Refresh(ctx, from.Source)
		}
		if err == nil && stageOpen {
			// On a phone the switcher stays on screen: read the new layout here
			// so the new card appears without storing and reopening the terminal,
			// which remade the whole stage and flashed.
			if lay, lerr := cl.Layout(ctx, from.Key()); lerr == nil {
				stageLayout = lay
			}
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
			if stageOpen && a.phone() && a.originalTerminalVisible() && a.term != nil {
				if len(stageLayout.Panes) > 0 {
					a.applyTerminalLayout(a.term, stageLayout)
				} else {
					a.loadTerminalLayout(a.term)
				}
				a.mobileDeckStageKeyBump()
				a.refresh()
				return
			}
			a.open(k)
			// The split is one screen with two tiles: show the screen, whether
			// the new pane opened as a terminal on its own or as a conversation.
			if !a.originalTerminalVisible() {
				a.openTerminal()
			}
			if a.term != nil && a.originalTerminalVisible() && !a.phone() {
				a.term.focusGrid = true
			}
			if stageOpen && a.phone() {
				// The split opened through navigation, which temporarily
				// stashed the terminal; keep the stage switcher on screen so
				// the new board appears in it.
				a.ensureMobileDeckStage().Set(true)
				a.refresh()
			}
		})
	}()
}

// screenPaneCount is how many panes the pane's tab currently holds. The
// runtime's listing is the usual answer; the open screen's layout covers a
// runtime that omits panes from that list, and is checked against the tab so a
// stale layout cannot count a different screen.
func (a *App) screenPaneCount(s core.Session) int {
	count := 0
	if a.client != nil && s.Source != "" && s.Tab != "" {
		for _, other := range a.client.Sessions() {
			if other.Source != s.Source || other.Tab != s.Tab {
				continue
			}
			if s.Workspace != "" && other.Workspace != "" && other.Workspace != s.Workspace {
				continue
			}
			count++
		}
	}
	if a.termLayout.Tab != "" && (s.Tab == "" || a.termLayout.Tab == s.Tab) &&
		(s.Workspace == "" || a.termLayout.Workspace == "" || a.termLayout.Workspace == s.Workspace) &&
		len(a.termLayout.Panes) > count {
		count = len(a.termLayout.Panes)
	}
	if count < 1 {
		count = 1
	}
	return count
}

// splitLimitReached reports whether the pane's tab already has as many panes
// as a screen may hold.
func (a *App) splitLimitReached(s core.Session) bool {
	return a.screenPaneCount(s) >= maxScreenPanes
}

// splitButtons are the two cuts, on the terminal's header.
//
// They are drawn only when the runtime can do it, and only for a pane that is really
// there: a split of a pane the runtime no longer lists is a request it would refuse.
// At the screen's pane limit both are disabled with the reason in their tip.
func (a *App) splitButtons(s core.Session) {
	if a.splitter(s.Source) == nil || s.ID == "" {
		return
	}
	limited := func() bool {
		a.rev.Get()
		return a.splitLimitReached(s)
	}
	disabled := func() bool {
		a.rev.Get()
		return a.splittingPane || a.splitLimitReached(s)
	}
	tip := func(normal, limit string) func() string {
		return func() string {
			if limited() {
				return S(limit)
			}
			return S(normal)
		}
	}
	right := withTip(bareIconSquare("split-right", S("pane.splitRight"), a.actionSize()).
		Disabled(disabled), tip("pane.splitRightHint", "pane.splitLimit"))
	right.OnClick(func() {
		a.splitPane(s, adapter.SplitRight)
	})
	down := withTip(bareIconSquare("split-down", S("pane.splitDown"), a.actionSize()).
		Disabled(disabled), tip("pane.splitDownHint", "pane.splitLimit"))
	down.OnClick(func() {
		a.splitPane(s, adapter.SplitDown)
	})
}
