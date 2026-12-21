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
	seq := a.loadSeq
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
			// A pane reopened while the close was in flight is the new
			// conversation, not the one being closed.
			if wasOpen && a.selected.Get() == s.Key() && a.loadSeq == seq {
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
	b := ui.ButtonBase().Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Radius(RadiusPill),
		style.Hover(style.Background(a.pal.Danger.Alpha(.16))),
		style.Pressed(style.Background(a.pal.Danger.Alpha(.26))),
		ui.Animate(colourTransition())).Label(label).Tooltip(label).Disabled(a.closingSession)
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
	if !a.settings.Get().ConfirmClose {
		a.closeSession(s)
		return
	}
	body := S("pane.closeConfirmBody")
	if title := a.sessionTitle(s); title != "" {
		body = title + "\n" + body
	}
	a.confirm = confirmState{open: true, title: S("pane.closeConfirmTitle"), body: body, action: S("pane.closeConfirmAction"), onYes: func() {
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
			open:  a.confirm.open && a.screen.Peek() != ScreenSettings,
			title: a.confirm.title,
			body:  a.confirm.body,
			act:   a.confirm.action,
		}
	}, func(k confirmOverlayKey) {
		if !k.open {
			return
		}
		c := ui.Current()
		w, _ := windowSize(c)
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
