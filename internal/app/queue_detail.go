package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// Retain the exact displayed queue so a background delivery cannot retarget a
// later confirmation to a different row. Viewing does not pause or send it.
type queueDetailState struct {
	key     core.SessionKey
	index   int
	text    string
	queue   []string
	stale   bool
	confirm bool
	err     error
}

func (a *App) closeQueueDetail() {
	a.queueDetail = nil
	a.refresh()
}

func (a *App) queueDetailCurrent(d *queueDetailState) bool {
	if !a.hasSel || a.selected != d.key || !slices.Equal(a.queueOf(d.key), d.queue) {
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
		a.queueConfirm = false
		a.closeQueueDetail()
		a.toast(S("queue.removed"))
	}
}

func (a *App) queueDetailView(c *ui.Context) {
	d := a.queueDetail
	if d == nil {
		return
	}
	current := a.queueDetailCurrent(d)
	busy := a.draining[d.key]
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			AlignItems(ui.Center).Justify(ui.Center).Modal().Background(ui.RGBA(0, 0, 0, 0.55))
		back.Children(func() {
			ui.Column(c).Width(min(float32(600), w-32)).MaxHeight(h-32).Padding(16).Gap(10).
				Radius(12).Background(a.pal.Elevated).Border(1, a.pal.Hairline).
				Role(ui.RoleDialog).Label(S("queue.detailTitle")).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf(S("queue.itemNumber"), d.index+1)).FontSize(14).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, "✕").Width(28).Label(S("action.dismiss")).AutoFocus().Clicked() {
						a.closeQueueDetail()
					}
				})
				ui.Text(c, a.sourceName(d.key.Source)+" · "+d.key.ID).FontSize(11).TextColor(a.pal.Text3).MaxLines(1)
				ui.Scroll(c.Key("queue-detail-body")).MaxHeight(max(float32(80), h-310)).Children(func() {
					// Plain, complete text: inspect exactly what is queued, not a
					// Markdown interpretation or a three-line excerpt.
					ui.Text(c, d.text).FontSize(13).LineHeight(1.5).TextColor(a.pal.Text).Selectable()
				})
				if !current {
					ui.Text(c, S("queue.itemChanged")).FontSize(11).TextColor(a.pal.Blocked)
				} else if busy {
					ui.Text(c, S("queue.sending")).FontSize(11).TextColor(a.pal.Text3)
				}
				if d.err != nil {
					ui.Text(c, S("queue.saveFailed")+" "+d.err.Error()).FontSize(11).TextColor(a.pal.Blocked).Selectable()
				}
				if d.confirm {
					ui.Text(c, S("queue.removeWarning")).FontSize(12).TextColor(a.pal.Text2)
					ui.Row(c).Gap(8).Wrap().Children(func() {
						if ui.Button(c, S("settings.cancel")).Clicked() {
							d.confirm = false
						}
						if ui.Button(c, S("queue.confirmRemove")).TextColor(a.pal.Blocked).Disabled(!current || busy).Clicked() {
							a.removeQueued(d)
						}
					})
				} else {
					ui.Row(c).Gap(8).Wrap().Children(func() {
						if ui.Button(c, S("action.copyText")).Clicked() {
							a.copyText(d.text)
						}
						if ui.Button(c, S("queue.take")).Disabled(!current || busy || a.composer != "").Clicked() {
							a.takeQueued(d.key, d.index, d.text)
						}
						if ui.Button(c, S("queue.remove")).Disabled(!current || busy).Clicked() {
							d.confirm = true
						}
					})
					if current && a.composer != "" {
						ui.Text(c, S("queue.keepDraft")).FontSize(11).TextColor(a.pal.Text3)
					}
				}
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) || back.PressedOutside() {
			a.closeQueueDetail()
		}
	})
}
