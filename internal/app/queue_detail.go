package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"slices"
)

type queueDetailState struct {
	edit     *queueItemEdit
	overview *queueOverview
	notice   string
	key      core.SessionKey
	index    int
	text     string
	queue    []string // Retain the exact displayed queue so a background delivery cannot retarget a
	// later confirmation to a different row. Viewing does not pause or send it.
	// Plain, complete text: inspect exactly what is queued, not a
	// Markdown interpretation or a three-line excerpt.

	stale   bool
	confirm bool
	err     error
}

func (a *App) closeQueueDetail() {
	if d := a.queueDetail; d != nil && d.edit != nil {
		a.cancelQueueEdit(d)
		return
	}
	a.queueDetail = nil
	a.refresh()
}
func (a *App) queueDetailCurrent(d *queueDetailState) bool {
	bound := a.hasSel.Peek() && a.selected.Peek() == d.key
	if d.overview != nil {
		bound = a.queues == d.overview
	}
	if !bound || !slices.Equal(a.queueOf(d.key), d.queue) {
		d.stale = true
	}
	return !d.stale
}
func (a *App) removeQueued(d *queueDetailState) {
	if a.queueDetail != d || !d.confirm || a.draining[d.key] || !a.queueDetailCurrent(d) {
		return
	}
	removed := false
	d.err = a.local.Update(d.key, func(s *store.SessionLocal) {
		if !slices.Equal(s.Queue, d.queue) || d.index < 0 || d.index >= len(s.Queue) || s.Queue[d.index] != d.text {
			return
		}
		s.Queue = append(s.Queue[:d.index], s.Queue[d.index+1:]...)
		if d.index == 0 {
			retireQueueHead(s)
		}
		removed = true
	})
	if d.err == nil && removed {
		a.closeQueueDetail()
		a.toast(S("queue.removed"))
	}
}

type queueDetailViewKey struct {
	d                 *queueDetailState
	edit              *queueItemEdit
	current           bool
	busy              bool
	confirm           bool
	notice            string
	errText           string
	editable          bool
	composerEmpty     bool
	localErr          bool
	discard           bool
	navigationBlocked bool
}

func (a *App) queueDetailView() {
	ui.DynamicOn(func() queueDetailViewKey {
		a.rev.Get()
		d := a.queueDetail
		if d == nil {
			return queueDetailViewKey{}
		}
		k := queueDetailViewKey{d: d, edit: d.edit, localErr: a.local.Err() != nil}
		if d.edit != nil {
			k.current = a.queueEditCurrent(d)
			k.discard = d.edit.discard
			k.navigationBlocked = d.edit.navigationBlocked
			k.errText = errorText(d.err)
			return k
		}
		k.current = a.queueDetailCurrent(d)
		k.busy = a.draining[d.key]
		k.confirm = d.confirm
		k.notice = d.notice
		k.errText = errorText(d.err)
		k.editable = a.queueEditAllowed(d)
		k.composerEmpty = a.composer.Peek() != ""
		return k
	}, func(k queueDetailViewKey) {
		d := k.d
		if d == nil {
			return
		}
		if d.edit != nil {
			a.queueEditView(d)
			return
		}
		current, busy := k.current, k.busy
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(style.Width(min(float32(600), w-32)), style.Height(min(float32(640), h-32)), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("queue.detailTitle")).Children(func() {
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
						ui.Textf(S("queue.itemNumber"), d.index+1).Style(style.FontSize(FontInput), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
						iconSquare("close", S("action.dismiss"), a.tapSize(28)).AutoFocus().OnClick(func() {
							a.closeQueueDetail()
						})
					})
					ui.Text(string(d.key.Source)+" / "+d.key.ID+" · "+a.sourceName(d.key.Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(2))
					ui.ScrollView().Key("queue-detail-body").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
						ui.Text(d.text).Style(style.FontSize(13), style.LineHeight(1.5), style.TextColor(a.pal.Text)).Selectable()
					})
					if busy {
						ui.Text(S("composer.sending")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					} else if !current {
						ui.Text(S("queue.itemChanged")).Style(style.FontSize(11), style.TextColor(a.pal.Blocked))
					}
					if d.err != nil {
						ui.Text(S("queue.saveFailed")).Style(style.FontSize(11), style.TextColor(a.pal.Blocked)).Selectable()
					}
					if d.notice != "" {
						color := a.pal.Text2
						if d.notice == "queues.copyFailed" {
							color = a.pal.Blocked
						}
						ui.Text(S(d.notice)).Style(style.FontSize(11), style.TextColor(color))
					}
					if d.overview != nil && !d.confirm {
						ui.Text(S("queues.detailHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					}
					if d.confirm {
						ui.Text(S("queue.removeWarning")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
						ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
							a.glassWordedButton("close", S("settings.cancel"), 12).OnClick(func() {
								d.confirm = false
							})
							a.glassWordedButton("trash", S("queue.confirmRemove"), 12).Style(style.TextColor(a.pal.Blocked)).Disabled(!current || busy).OnClick(func() {
								a.removeQueued(d)
							})
						})
					} else {
						ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
							a.glassWordedButton("copy", S("action.copyText"), 12).OnClick(func() {
								if err := a.writeClipboard(d.text); err != nil {
									d.notice = "queues.copyFailed"
								} else {
									d.notice = "queues.copied"
								}
								a.refresh()
							})
							a.glassWordedButton("pencil", S("queue.edit"), 12).Disabled(!k.editable).OnClick(func() {
								a.beginQueueEdit(d)
							})
							if d.overview == nil {
								a.glassWordedButton("undo", S("queue.take"), 12).Disabled(!current || busy || k.composerEmpty).OnClick(func() {
									a.takeQueued(d.key, d.index, d.text)
								})
							}
							a.glassWordedButton("trash", S("queue.remove"), 12).Disabled(!current || busy).OnClick(func() {
								d.confirm = true
								a.refresh()
							})
						})
						if current && !k.editable {
							ui.Text(S("queue.editUnavailable")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
						}
						if d.overview == nil && current && k.composerEmpty {
							ui.Text(S("queue.keepDraft")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
						}
					}
				})
			})
			close := func() {
				a.closeQueueDetail()
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
