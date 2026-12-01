package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

type queueItemEdit struct {
	text              string
	discard           bool
	navigationBlocked bool
}

// External links/notification callbacks are not stopped by the modal's input
// barrier. Keep the editor and do not defer a navigation that could run later.
func (a *App) blockQueueEditNavigation() bool {
	if d := a.queueDetail; d != nil && d.edit != nil {
		d.edit.navigationBlocked = true
		a.refresh()
		return true
	}
	return false
}

func (a *App) queueEditAllowed(d *queueDetailState) bool {
	return d != nil && a.queueDetail == d && a.queueDetailCurrent(d) &&
		!a.draining[d.key] && a.local.Err() == nil && store.QueueEditable(a.local.Get(d.key))
}

func (a *App) beginQueueEdit(d *queueDetailState) {
	if d == nil || d.edit != nil || !a.queueEditAllowed(d) {
		return
	}
	d.edit = &queueItemEdit{text: d.text}
	d.err, d.notice, d.confirm = nil, "", false
	a.refresh()
}

func (a *App) cancelQueueEdit(d *queueDetailState) {
	if a.queueDetail != d || d.edit == nil {
		return
	}
	if d.edit.text != d.text {
		d.edit.discard = true
	} else {
		d.edit = nil
	}
	a.refresh()
}

func (a *App) queueEditCurrent(d *queueDetailState) bool {
	if d == nil || a.queueDetail != d || d.edit == nil {
		return false
	}
	if a.draining[d.key] || !store.QueueEditable(a.local.Get(d.key)) {
		d.stale = true // observing unsafe state permanently retires this edit intent
	}
	return a.queueDetailCurrent(d)
}

func (a *App) saveQueueEdit(d *queueDetailState, edit *queueItemEdit) {
	if d == nil || d.edit != edit || edit == nil || edit.discard || !a.queueEditCurrent(d) {
		return
	}
	err := a.local.ReplaceQueued(d.key, d.queue, d.index, edit.text)
	if err != nil {
		d.err = err
		if errors.Is(err, store.ErrQueueEditChanged) || errors.Is(err, store.ErrQueueEditUnsafe) {
			d.stale = true
		}
		return
	}
	d.text = edit.text
	d.queue = slices.Clone(d.queue)
	d.queue[d.index] = edit.text
	d.edit, d.err, d.notice = nil, nil, "queue.editSaved"
	a.refresh()
}

func (a *App) queueEditView(c *ui.Context, d *queueDetailState) {
	edit := d.edit
	current := a.queueEditCurrent(d)
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Modal().Background(ui.RGBA(0, 0, 0, .55))
		back.Children(func() {
			a.overlaySurface(c, ui.Column(c).Width(min(float32(640), w-32)).Height(min(float32(660), h-32)).Padding(16).Gap(Space12).
				Radius(12)).Border(1, a.pal.Hairline).Role(ui.RoleDialog).Label(S("queue.edit")).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf(S("queue.itemNumber"), d.index+1)).FontSize(14).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, S("settings.cancel")).Clicked() {
						a.cancelQueueEdit(d)
					}
				})
				ui.Text(c, localSessionLabel(d.key)+" · "+a.sourceName(d.key.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
				ui.Text(c, S("queue.editHint")).FontSize(11).TextColor(a.pal.Text2).Wrap()
				ui.TextArea(c.Key(edit), &edit.text).Label(S("queue.editText")).MinHeight(0).Grow(1).FillWidth().
					Padding(8).FixedLineHeight(21).FontSize(13).AutoFocus()
				if edit.navigationBlocked {
					ui.Text(c, S("queue.editNavigation")).FontSize(11).TextColor(a.pal.Text2).Wrap()
				}
				if !current {
					ui.Text(c, S("queue.editChanged")).FontSize(11).TextColor(a.pal.Blocked).Wrap()
				} else if d.err != nil || a.local.Err() != nil {
					ui.Text(c, S("queue.saveFailed")).FontSize(11).TextColor(a.pal.Blocked).Wrap()
				}
				if edit.discard {
					ui.Text(c, S("queue.editDiscardHint")).FontSize(11).TextColor(a.pal.Text2).Wrap()
					ui.Row(c).Gap(Space8).Wrap().Children(func() {
						if ui.Button(c, S("queue.keepEditing")).Clicked() {
							edit.discard = false
						}
						if ui.Button(c, S("queue.discardEdit")).Clicked() {
							d.edit = nil
							d.err = nil
						}
					})
				} else {
					if ui.PrimaryButton(c, S("queue.saveEdit")).Disabled(!current || a.local.Err() != nil || !utf8.ValidString(edit.text) || strings.TrimSpace(edit.text) == "").Clicked() {
						a.saveQueueEdit(d, edit)
					}
				}
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) {
			a.cancelQueueEdit(d)
		}
	})
}
