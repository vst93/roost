package app

import (
	"errors"

	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

type queueItemEdit struct {
	text              *ui.Signal[string]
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
	d.edit = &queueItemEdit{text: ui.NewSignal(d.text)}
	d.err, d.notice, d.confirm = nil, "", false
	a.refresh()
}

func (a *App) cancelQueueEdit(d *queueDetailState) {
	if a.queueDetail != d || d.edit == nil {
		return
	}
	if d.edit.text.Get() != d.text {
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
	err := a.local.ReplaceQueued(d.key, d.queue, d.index, edit.text.Get())
	if err != nil {
		d.err = err
		if errors.Is(err, store.ErrQueueEditChanged) || errors.Is(err, store.ErrQueueEditUnsafe) {
			d.stale = true
		}
		return
	}
	d.text = edit.text.Get()
	d.queue = slices.Clone(d.queue)
	d.queue[d.index] = edit.text.Get()
	d.edit, d.err, d.notice = nil, nil, "queue.editSaved"
	a.refresh()
}

func (a *App) queueEditView(d *queueDetailState) {
	c := ui.Current()
	edit := d.edit
	current := a.queueEditCurrent(d)
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := windowSize(c)
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			// TODO(mygo 1.0): .Width(min(float32(640), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(min(float32(660), h-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(660), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("queue.edit")).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf(S("queue.itemNumber"), d.index+1).Style(s.FontSize(FontInput), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
					a.button(S("settings.cancel")).OnClick(func() {
						a.cancelQueueEdit(d)
					})
				})
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(localSessionLabel(d.key)+" · "+a.sourceName(d.key.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(S("queue.editHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				// TODO(mygo 1.0): textArea no longer takes a context: give the key to the element it makes with .Key
				in := a.textArea(edit.text)
				in.Element = in.Element.Style(s.MinHeight(0), s.Grow(1), s.Width(s.Fill), s.Padding(Space8), s.FixedLineHeight(21), s.FontSize(13))
				in.Label(S("queue.editText")).AutoFocus()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if edit.navigationBlocked {
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.editNavigation")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !current {
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.editChanged")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
				} else if d.err != nil || a.local.Err() != nil {
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.saveFailed")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if edit.discard {
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("queue.editDiscardHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
					ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
						// TODO(mygo 1.0): this handler changes edit.discard, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						a.button(S("queue.keepEditing")).OnClick(func() {
							edit.discard = false
						})
						// TODO(mygo 1.0): this handler changes d.edit, d.err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						a.button(S("queue.discardEdit")).OnClick(func() {
							d.edit = nil
							d.err = nil
						})
					})
				} else {
					a.primaryButton(S("queue.saveEdit")).Disabled(!current || a.local.Err() != nil || !utf8.ValidString(edit.text.Peek()) || strings.TrimSpace(edit.text.Peek()) == "").OnClick(func() {
						a.saveQueueEdit(d, edit)
					})
				}
			})
		})
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		close := func() {
			a.cancelQueueEdit(d)
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
