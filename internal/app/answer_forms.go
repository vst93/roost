package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"reflect"
)

type answerForm struct {
	ask            core.Ask
	stale, confirm bool
	// rev changes when the form's own state does, so the card showing it
	// builds again without rebuilding on unrelated changes.
	rev *ui.Signal[int]
}

// touch marks the form's card stale.
func (f *answerForm) touch() {
	if f != nil && f.rev != nil {
		f.rev.Set(f.rev.Peek() + 1)
	}
}

// setStale marks the form as answering an older request. It does not touch
// rev: it runs while a card is built, and the card is already being made.
func (f *answerForm) setStale() {
	f.stale = true
}

func (a *App) bindAnswerForm(ask core.Ask) *answerForm {
	if a.answerForms == nil {
		a.answerForms = map[ // returning to the same text never re-arms an old form
		// The UI callback can run after a newer request arrived in the client.
		// Do not erase that replacement's form because of an older queued notice.
		// Even an identical reissued snapshot must not re-arm an old
		// form after an observed cancellation/completion. Keep inputs.
		// explicit confirmation discards old inputs, including secrets
		// new pointer also isolates the native editor's undo history
		// explicit Review starts at the new prompt, without focus
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this handler changes f.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		core.AskKey]*answerForm{}
	}
	f := a.answerForms[ask.Key()]
	if f == nil {
		f = &answerForm{ask: copyRequest(ask), rev: ui.NewSignal(0)}
		a.answerForms[ask.Key()] = f
	} else if !reflect.DeepEqual(f.ask, ask) && a.client.AskMatches(ask) {
		// The card renders a request the client still holds, so the form's
		// snapshot answers an older one. A card still rendering a retired
		// request marks nothing: it is on its way out.
		// Plain write: this runs as the card is built, and touching rev there
		// would wake the build again.
		f.stale = true
	}
	return f
}
func (a *App) observeAnswerForms(n core.Notice) {
	if n.Ask != nil {
		ask := *n.Ask
		ask.Source = n.Source
		if f := a.answerForms[ask.Key()]; f != nil && !reflect.DeepEqual(f.ask, ask) {
			f.setStale()
		}
	}
	if n.AskDone != "" {
		key := core.AskKey{Source: n.Source, ID: n.AskDone}
		for _, current := range a.client.Asks() {
			if current.Key() == key {
				if f := a.answerForms[key]; f != nil {
					f.setStale()
				}
				return
			}
		}
		a.clearAsk(key)
	}
}
func (a *App) renewAnswerForm(f *answerForm, live core.Ask) {
	if f == nil || a.answerForms[live.Key()] != f || !f.stale || !f.confirm || a.navigationBlocked() || !a.hasSel.Get() || a.selected.Get() != requestSession(live) || !a.client.AskMatches(live) {
		return
	}
	if st := a.answers[live.Key()]; st != nil && st.busy {
		return
	}
	a.clearAsk(live.Key())
	a.bindAnswerForm(live)
	ask := copyRequest(live)
	a.requestReveal = &ask
	a.refresh()
}
func (a *App) changedAnswerView(f *answerForm, live core.Ask, busy bool) {
	ui.Text(S("ask.changed")).Style(s.FontSize(12), s.TextColor(a.pal.Blocked))
	ui.Text(S("ask.previous")+" · "+localSessionLabel(requestSession(f.ask))+" · "+f.ask.ID).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
	if busy {
		ui.Text(S("ask.changedBusy")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
	}
	if f.confirm {
		ui.Text(S("ask.replaceConfirm")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
		ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
			a.button(S("settings.cancel")).OnClick(func() {
				f.confirm = false
				f.touch()
				a.refresh()
			})
			a.button(S("ask.replace")).Disabled(busy).OnClick(func() {
				a.renewAnswerForm(f, live)
			})
		})
	} else {
		ui.Row().Children(func() {
			a.button(S("ask.reviewCurrent")).Disabled(busy).OnClick(func() {
				f.confirm = true
				f.touch()
				a.refresh()
			})
		})
	}
}
