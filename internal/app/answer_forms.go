package app

import (
	"reflect"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

type answerForm struct {
	ask            core.Ask
	stale, confirm bool
}

func (a *App) bindAnswerForm(ask core.Ask) *answerForm {
	if a.answerForms == nil {
		a.answerForms = map[core.AskKey]*answerForm{}
	}
	f := a.answerForms[ask.Key()]
	if f == nil {
		f = &answerForm{ask: copyRequest(ask)}
		a.answerForms[ask.Key()] = f
	} else if !reflect.DeepEqual(f.ask, ask) {
		f.stale = true // returning to the same text never re-arms an old form
	}
	return f
}

func (a *App) observeAnswerForms(n core.Notice) {
	if n.Ask != nil {
		ask := *n.Ask
		ask.Source = n.Source
		if f := a.answerForms[ask.Key()]; f != nil && !reflect.DeepEqual(f.ask, ask) {
			f.stale = true
		}
	}
	if n.AskDone != "" {
		key := core.AskKey{Source: n.Source, ID: n.AskDone}
		// The UI callback can run after a newer request arrived in the client.
		// Do not erase that replacement's form because of an older queued notice.
		for _, current := range a.client.Asks() {
			if current.Key() == key {
				// Even an identical reissued snapshot must not re-arm an old
				// form after an observed cancellation/completion. Keep inputs.
				if f := a.answerForms[key]; f != nil {
					f.stale = true
				}
				return
			}
		}
		a.clearAsk(key)
	}
}

func (a *App) renewAnswerForm(f *answerForm, live core.Ask) {
	if f == nil || a.answerForms[live.Key()] != f || !f.stale || !f.confirm ||
		a.navigationBlocked() || a.readingFocus || !a.hasSel || a.selected != requestSession(live) || !a.client.AskMatches(live) {
		return
	}
	if st := a.answers[live.Key()]; st != nil && st.busy {
		return
	}
	a.clearAsk(live.Key()) // explicit confirmation discards old inputs, including secrets
	a.bindAnswerForm(live) // new pointer also isolates the native editor's undo history
	ask := copyRequest(live)
	a.requestReveal = &ask // explicit Review starts at the new prompt, without focus
	a.refresh()
}

func (a *App) changedAnswerView(c *ui.Context, f *answerForm, live core.Ask, busy bool) {
	ui.Text(c, S("ask.changed")).FontSize(12).TextColor(a.pal.Blocked)
	ui.Text(c, S("ask.previous")+" · "+localSessionLabel(requestSession(f.ask))+" · "+f.ask.ID).FontSize(11).TextColor(a.pal.Text2)
	if busy {
		ui.Text(c, S("ask.changedBusy")).FontSize(11).TextColor(a.pal.Text2)
	}
	if f.confirm {
		ui.Text(c, S("ask.replaceConfirm")).FontSize(11).TextColor(a.pal.Text2)
		ui.Row(c).Gap(Space8).Wrap().Children(func() {
			if ui.Button(c, S("settings.cancel")).Clicked() {
				f.confirm = false
			}
			if ui.Button(c, S("ask.replace")).Disabled(busy).Clicked() {
				a.renewAnswerForm(f, live)
			}
		})
	} else {
		ui.Row(c).Children(func() {
			if ui.Button(c, S("ask.reviewCurrent")).Disabled(busy).Clicked() {
				f.confirm = true
			}
		})
	}
}
