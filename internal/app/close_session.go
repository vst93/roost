package app

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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

// closeScreenTarget picks the pane the screen should focus after the closed
// pane leaves: the next one in the screen's own order, wrapping to the previous
// one at the end. A split screen stays open on that neighbour instead of
// dropping to the list.
func (a *App) closeScreenTarget(s core.Session) (core.SessionKey, bool) {
	if !a.originalTerminalVisible() || a.term == nil || len(a.terms) < 2 {
		return core.SessionKey{}, false
	}
	closedKey := s.Key()
	if a.terms[closedKey] == nil {
		return core.SessionKey{}, false
	}
	tab := a.term.pane.Tab
	if a.termLayout.Tab != "" && tab != "" && a.termLayout.Tab != tab {
		return core.SessionKey{}, false
	}
	var order []core.SessionKey
	for _, p := range a.termLayout.Panes {
		k := core.SessionKey{Source: s.Source, ID: p.ID}
		if a.terms[k] != nil {
			order = append(order, k)
		}
	}
	if len(order) < 2 {
		for k := range a.terms {
			if k.Source == s.Source {
				order = append(order, k)
			}
		}
	}
	at := -1
	for i, k := range order {
		if k == closedKey {
			at = i
			break
		}
	}
	if at < 0 {
		return core.SessionKey{}, false
	}
	for i := at + 1; i < len(order); i++ {
		if order[i] != closedKey && a.terms[order[i]] != nil {
			return order[i], true
		}
	}
	for i := at - 1; i >= 0; i-- {
		if order[i] != closedKey && a.terms[order[i]] != nil {
			return order[i], true
		}
	}
	return core.SessionKey{}, false
}

// nextSidebarKeyAfter is the next tab in the list's order: the row after the
// closed one, or the previous row when it was last. Empty when the list has
// nothing else.
func (a *App) nextSidebarKeyAfter(k core.SessionKey) core.SessionKey {
	var keys []core.SessionKey
	for _, it := range a.sidebarItems() {
		if it.row.Session.ID == "" {
			continue
		}
		keys = append(keys, it.row.Session.Key())
	}
	at := -1
	for i, key := range keys {
		if key == k {
			at = i
			break
		}
	}
	if len(keys) == 0 {
		return core.SessionKey{}
	}
	if at < 0 {
		return keys[0]
	}
	if at+1 < len(keys) {
		return keys[at+1]
	}
	if at-1 >= 0 {
		return keys[at-1]
	}
	return core.SessionKey{}
}

// finishSplitClose stays on the split screen after one pane closed, focusing
// its neighbour and applying the runtime's new geometry for the tab.
func (a *App) finishSplitClose(closed core.SessionKey, target *termPane, layout adapter.Layout, haveLayout bool) {
	if closedPane := a.terms[closed]; closedPane != nil && closedPane != target {
		a.closeTermPane(closedPane)
		delete(a.terms, closed)
	}
	a.splitDrag = splitDragState{}
	a.splitAreas = nil
	a.splitSeq++
	if sess, ok := a.client.Session(target.key); ok {
		target.pane = sess
	}
	// Take the keyboard before the selection changes: the page can rebuild as
	// the signal is set, and the single view it makes consumes this flag.
	// A phone pane raises the keyboard only on its own double tap, so a
	// closed pane must not hand focus back to the grid.
	if !a.phone() {
		target.focusGrid = true
	}
	if a.term == nil || a.selected.Get() == closed || a.term.key == closed {
		a.term = target
		a.selected.Set(target.key)
		a.hasSel.Set(true)
		a.clearUnread(target.key)
		a.selectSessionInventory(target.pane)
		if len(a.navigation.keys) == 0 {
			a.navigation.record(a.selected.Peek())
		}
		a.navigation.record(target.key)
	}
	a.termOpen.Set(true)
	if haveLayout {
		a.applyTerminalLayout(target, layout)
	} else {
		a.loadTerminalLayout(target)
	}
	a.refresh()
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
	closedKey := s.Key()
	splitTarget, splitClose := a.closeScreenTarget(s)
	nextKey := a.nextSidebarKeyAfter(closedKey)
	a.closingSession = true
	cl := a.client
	wasOpen := a.hasSel.Get() && a.selected.Get() == closedKey
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := closer.CloseSession(ctx, s)
		if err == nil {
			err = cl.Refresh(ctx, s.Source)
		}
		var layout adapter.Layout
		haveLayout := false
		if err == nil && splitClose {
			if _, ok := cl.Session(splitTarget); ok {
				if l, lerr := cl.Layout(ctx, splitTarget); lerr == nil {
					layout, haveLayout = l, true
				}
			}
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
			a.dropTermSnapshot(closedKey)
			if splitClose && a.originalTerminalVisible() && a.terms[closedKey] != nil {
				if target := a.terms[splitTarget]; target != nil {
					if _, ok := cl.Session(splitTarget); ok {
						a.finishSplitClose(closedKey, target, layout, haveLayout)
						return
					}
				}
			}
			a.dropWarmTerm(closedKey)
			// A pane reopened while the close was in flight is the new
			// conversation, not the one being closed.
			cur, reopened := cl.Session(closedKey)
			reopened = reopened && identityOf(cur) != identityOf(s)
			if wasOpen && a.selected.Get() == closedKey && !reopened {
				if a.term != nil && a.term.key == closedKey {
					a.detachTerminal(false)
				}
				if nextKey.ID != "" {
					if _, ok := cl.Session(nextKey); ok {
						a.open(nextKey)
						return
					}
				}
				a.showSessionList()
				return
			}
			if !wasOpen && a.terms[closedKey] != nil && a.originalTerminalVisible() {
				a.closeTermPane(a.terms[closedKey])
				delete(a.terms, closedKey)
				a.loadTerminalLayout(a.term)
				a.refresh()
			}
		})
	}()
}
func (a *App) closeButton(s core.Session) {
	if !a.closable(s) {
		return
	}
	label := S("pane.close")
	b := withTip(ui.ButtonBase().Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Radius(RadiusPill),
		style.Hover(style.Background(a.pal.Danger.Alpha(.16))),
		style.Pressed(style.Background(a.pal.Danger.Alpha(.26)), style.Scale(.94)),
		ui.Animate(colourTransition())).Label(label), label).Disabled(func() bool {
		a.rev.Get()
		return a.closingSession
	})
	b.FocusRing(true)
	b.Group()
	b.Children(func() {
		ui.Icon(icon("close")).Style(style.Width(16), style.Height(16), style.TextColor(a.pal.Text2), style.GroupHover(style.TextColor(a.pal.Danger)))
	})
	b.OnClick(func() {
		a.requestCloseSession(s)
	})
}

// requestCloseSession is the one path to closing a pane: the header's close
// button and the phone's overflow menu both ask here, so the confirmation
// setting applies to both.
func (a *App) requestCloseSession(s core.Session) {
	if !a.closable(s) {
		return
	}
	if a.phone() && a.mobileDrawerOpen() {
		a.closeMobileDrawer()
	}
	if !a.settings.Get().ConfirmClose {
		a.closeSession(s)
		return
	}
	body := S("pane.closeConfirmBody")
	if title := a.sessionTitle(s); title != "" {
		body = title + "\n" + body
	}
	a.confirm = confirmState{open: true, title: S("pane.closeConfirmTitle"), body: body, action: S("pane.closeConfirmAction"), closeShortcut: true, onYes: func() {
		a.closeSession(s)
	}}
	a.refresh()
}

// confirmOverlayKey is what a confirmation shows. The layer is mounted again
// only when this changes; unchanged revisions leave its arrival pose alone.
type confirmOverlayKey struct {
	open             bool
	title, body, act string
}

// dismissConfirm closes the confirmation without acting on it.
func (a *App) dismissConfirm() {
	if !a.confirm.open {
		return
	}
	a.confirm = confirmState{}
	a.refresh()
}

// quickCloseConfirm accepts a close confirmation with the close shortcut
// again: pressing the same chord in the dialog means "close now", skipping
// the second confirmation a person already saw.
func (a *App) quickCloseConfirm() {
	if !a.confirm.open || !a.confirm.closeShortcut {
		return
	}
	fn := a.confirm.onYes
	a.confirm = confirmState{}
	if fn != nil {
		fn()
	}
	a.refresh()
}

// confirmOverlay draws the destructive confirmation outside the settings page:
// closing a pane from the header asks here, while settings keeps its inline
// card for removing a source.
//
// It is a centered, non-modal layer: a press outside it closes the dialog and
// still reaches what is under the pointer, so a confirmation never stands
// between a person and the rest of the window.
func (a *App) confirmOverlay() {
	ui.DynamicOn(func() confirmOverlayKey {
		a.rev.Get()
		return confirmOverlayKey{
			// A phone's settings confirmations (discard, delete) use the same
			// sheet as the rest of the phone, so they land in view instead of
			// at the foot of a scrolling form.
			open:  a.confirm.open && (a.screen.Peek() != ScreenSettings || a.phone()),
			title: a.confirm.title,
			body:  a.confirm.body,
			act:   a.confirm.action,
		}
	}, func(k confirmOverlayKey) {
		if !k.open {
			return
		}

		w, _ := windowSize()
		ui.Overlay(func() {
			back := a.overlayBackWith(false)
			back.Style(style.Align(style.Center), style.Justify(style.Center))
			back.Children(func() {
				panel := ui.Column().Style(
					style.Width(min(float32(420), w-32)),
					style.Padding(Space16),
					style.Gap(Space12),
					style.Radius(RadiusPanel),
				).Role(ui.RoleDialog).Label(a.confirm.title).OnPressOutside(a.dismissConfirm)
				panel = a.floatingSurface(panel, a.pal.glassSurface(.78, .74))
				panel.Children(func() {
					ui.Text(a.confirm.title).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
					ui.Text(a.confirm.body).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					ui.Row().Style(style.Gap(Space8), style.Wrap(true), style.Justify(style.End)).Children(func() {
						a.button(S("settings.cancel")).OnClick(a.dismissConfirm)
						action := a.confirm.action
						if action == "" {
							action = S("settings.delete")
						}
						// The action is the dialog's default button, so Enter
						// confirms in one key; Escape still cancels.
						a.button(action).AutoFocus().Style(style.TextColor(a.pal.Danger), style.FontWeight(style.Bold)).OnClick(func() {
							fn := a.confirm.onYes
							a.confirm = confirmState{}
							if fn != nil {
								fn()
							}
							a.refresh()
						})
					})
				})
			})
			if chord := a.shortcutChord("close"); a.confirm.closeShortcut && !chord.IsZero() {
				back.OverlayShortcut(chord.Mods, chord.Key, a.quickCloseConfirm)
			}
			back.OverlayShortcut(0, ui.KeyEscape, a.dismissConfirm)
		})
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
