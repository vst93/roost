package app

import (
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// Retain the exact displayed queue so a background delivery cannot retarget a
// later confirmation to a different row. Viewing does not pause or send it.
type queueDetailState struct {
	edit     *queueItemEdit
	overview *queueOverview
	notice   string
	key      core.SessionKey
	index    int
	text     string
	queue    []string
	stale    bool
	confirm  bool
	err      error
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
	bound := a.hasSel && a.selected == d.key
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

func (a *App) queueDetailView() {
	c := ui.Current()
	d := a.queueDetail
	if d == nil {
		return
	}
	if d.edit != nil {
		a.queueEditView(d)
		return
	}
	current := a.queueDetailCurrent(d)
	busy := a.draining[d.key]
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := windowSize(c)
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			// TODO(mygo 1.0): .Width(min(float32(600), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(min(float32(640), h-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel = a.overlaySurface(ui.Column().Style(style.Width(min(float32(600), w-32)), style.Height(min(float32(640), h-32)), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).
				Role(ui.RoleDialog).Label(S("queue.detailTitle")).Children(func() {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf(S("queue.itemNumber"), d.index+1).Style(style.FontSize(FontInput), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
					iconSquare("close", S("action.dismiss"), a.tapSize(28)).AutoFocus().OnClick(func() {
						a.closeQueueDetail()
					})
				})
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(string(d.key.Source)+" / "+d.key.ID+" · "+a.sourceName(d.key.Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(2))
				ui.ScrollView().Key("queue-detail-body").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
					// Plain, complete text: inspect exactly what is queued, not a
					// Markdown interpretation or a three-line excerpt.
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(d.text).Style(style.FontSize(13), style.LineHeight(1.5), style.TextColor(a.pal.Text)).Selectable()
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if busy {
					// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("composer.sending")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				} else if !current {
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.itemChanged")).Style(style.FontSize(11), style.TextColor(a.pal.Blocked))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d.err != nil {
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.saveFailed")).Style(style.FontSize(11), style.TextColor(a.pal.Blocked)).Selectable()
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d.notice != "" {
					color := a.pal.Text2
					if d.notice == "queues.copyFailed" {
						color = a.pal.Blocked
					}
					// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S(d.notice)).Style(style.FontSize(11), style.TextColor(color))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d.overview != nil && !d.confirm {
					// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queues.detailHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d.confirm {
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.removeWarning")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
						// TODO(mygo 1.0): this handler changes d.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						a.button(S("settings.cancel")).OnClick(func() {
							d.confirm = false
						})
						// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						a.button(S("queue.confirmRemove")).Style(style.TextColor(a.pal.Blocked)).Disabled(!current || busy).OnClick(func() {
							a.removeQueued(d)
						})
					})
				} else {
					ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
						// TODO(mygo 1.0): this handler changes d.notice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						a.button(S("action.copyText")).OnClick(func() {
							if err := mygo.Clipboard.Write(transfer.TextData(d.text), mygo.ClipboardOptions{}); err != nil {
								d.notice = "queues.copyFailed"
							} else {
								d.notice = "queues.copied"
							}
						})
						a.button(S("queue.edit")).Disabled(!a.queueEditAllowed(d)).OnClick(func() {
							a.beginQueueEdit(d)
						})
						if d.overview == nil {
							a.button(S("queue.take")).Disabled(!current || busy || a.composer.Get() != "").OnClick(func() {
								a.takeQueued(d.key, d.index, d.text)
							})
						}
						a.button(S("queue.remove")).Disabled(!current || busy).OnClick(func() {
							d.confirm = true
						})
					})
					if current && !a.queueEditAllowed(d) {
						// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("queue.editUnavailable")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					}
					if d.overview == nil && current && a.composer.Get() != "" {
						// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("queue.keepDraft")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					}
				}
			})
		})
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		close := func() {
			a.closeQueueDetail()
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
