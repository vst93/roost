package app

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

type answerState struct {
	busy bool
	err  error
}

func askFieldKey(key core.AskKey, field string) string {
	return string(key.Source) + "\x00" + key.ID + "\x00" + field
}

func (a *App) clearAsk(key core.AskKey) {
	delete(a.answers, key)
	prefix := askFieldKey(key, "")
	for field := range a.askHolders {
		if strings.HasPrefix(field, prefix) {
			delete(a.askHolders, field)
		}
	}
	for field := range a.askDrafts {
		if strings.HasPrefix(field, prefix) {
			delete(a.askDrafts, field)
		}
	}
}

// answerAsk gates repeat submissions and keeps failure feedback with the
// question. A successful answer retires the request even if the adapter does
// not echo an AskDone notice back to its own caller.
func (a *App) answerAsk(ask core.Ask, choice string, values map[string]string, secret string) {
	if a.requestPanel != nil || a.readingFocus {
		return
	}
	key := ask.Key()
	if st := a.answers[key]; st != nil && st.busy {
		return
	}
	k := core.SessionKey{Source: ask.Source, ID: ask.Session}
	if !a.connected(k) || !a.capsOf(k).Has(core.CapApprove) {
		return
	}
	pending := false
	for _, current := range a.client.AsksFor(k) {
		if current.Key() == key {
			pending = true
			break
		}
	}
	if !pending {
		a.clearAsk(key)
		return
	}
	if a.answers == nil {
		a.answers = map[core.AskKey]*answerState{}
	}
	st := &answerState{busy: true}
	a.answers[key] = st
	// No UI-owned map is shared with the transport goroutine.
	answers := make(map[string]string, len(values))
	for k, v := range values {
		answers[k] = v
	}
	cl := a.client
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		err := cl.Answer(ctx, key, choice, answers, secret)
		a.update(func() {
			if a.client != cl || a.answers[key] != st {
				return
			}
			st.busy = false
			st.err = err
			if err != nil {
				return // keep typed answers for a deliberate retry
			}
			a.clearAsk(key) // includes secret holders; none are persisted
			cl.Apply(core.Notice{Source: ask.Source, Session: ask.Session, AskDone: ask.ID})
		})
	}()
}

func (a *App) askCard(c *ui.Context, ask core.Ask) {
	st := a.answers[ask.Key()]
	busy := st != nil && st.busy
	canAnswer := a.connected(core.SessionKey{Source: ask.Source, ID: ask.Session}) &&
		a.capsOf(core.SessionKey{Source: ask.Source, ID: ask.Session}).Has(core.CapApprove)
	disabled := busy || !canAnswer
	card := ui.Column(c).Key(ask.Key()).Padding(12, 14).Radius(10).Gap(9).
		Background(a.pal.Elevated).Border(1, a.pal.Hairline)
	if a.shouldRevealRequest(ask) {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
	}
	card.Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			ui.Text(c, view.AskTitle(ask)).FontSize(13).Bold().TextColor(a.pal.Text).Grow(1)
			ui.Text(c, S("ask.badge")).FontSize(10).TextColor(a.pal.Blocked)
		})
		if ask.Body != "" && ask.Body != ask.Title {
			ui.Text(c, ask.Body).FontSize(12).TextColor(a.pal.Text2).Selectable()
		}
		switch ask.Kind {
		case core.AskApproval:
			ui.Row(c).Gap(8).Wrap().Children(func() {
				for _, opt := range ask.Options {
					button := ui.Button(c, opt.Label).Disabled(disabled)
					if opt.Danger {
						button.TextColor(a.pal.Blocked)
					}
					if button.Clicked() {
						a.answerAsk(ask, opt.Value, nil, "")
					}
				}
			})
		case core.AskClarify:
			a.clarifyFields(c, ask, disabled)
		case core.AskSecret:
			value := a.askField(askFieldKey(ask.Key(), "secret"))
			in := ui.TextInput(c, value).Label(view.AskTitle(ask)).Password().Disabled(disabled).Grow(1)
			submit := in.Submitted()
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, S("ask.secretHint")).FontSize(11).TextColor(a.pal.Text3).Grow(1)
				if ui.PrimaryButton(c, S("ask.answer")).Disabled(disabled || strings.TrimSpace(*value) == "").Clicked() {
					submit = true
				}
			})
			if submit && !disabled && strings.TrimSpace(*value) != "" {
				a.answerAsk(ask, "", nil, *value)
			}
		}
		if busy {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if !c.Preferences().ReduceMotion {
					ui.Spinner(c)
				}
				ui.Text(c, S("ask.submitting")).FontSize(11).TextColor(a.pal.Text3)
			})
		} else if !canAnswer {
			ui.Text(c, S("ask.unavailable")).FontSize(11).TextColor(a.pal.Text3)
		}
		if st != nil && st.err != nil {
			ui.Text(c, st.err.Error()).FontSize(12).TextColor(a.pal.Blocked).Selectable()
			ui.Text(c, S("ask.retryHint")).FontSize(11).TextColor(a.pal.Text3)
		}
	})
}

func (a *App) clarifyFields(c *ui.Context, ask core.Ask, disabled bool) {
	// The existing transport contract carries one string per question. Do not
	// invent an encoding for a multiple-selection answer that it cannot carry.
	for _, q := range ask.Questions {
		if q.Multi {
			ui.Text(c, S("ask.multiUnsupported")).FontSize(12).TextColor(a.pal.Text2)
			return
		}
	}
	if len(ask.Questions) == 0 {
		ui.Text(c, S("ask.unavailable")).FontSize(12).TextColor(a.pal.Text2)
		return
	}
	values := make(map[string]*string, len(ask.Questions))
	submit := false
	for _, q := range ask.Questions {
		value := a.askField(askFieldKey(ask.Key(), q.ID))
		values[q.ID] = value
		ui.Text(c, q.Question).FontSize(12).TextColor(a.pal.Text2)
		if len(q.Options) > 0 {
			ui.Row(c).Gap(6).Wrap().Children(func() {
				for _, opt := range q.Options {
					button := ui.Button(c, opt).Disabled(disabled)
					if *value == opt {
						button.Background(a.pal.Selected)
					}
					if button.Clicked() {
						*value = opt
						// A single choice remains a one-tap answer. Multiple
						// questions collect all values before one submission.
						if len(ask.Questions) == 1 {
							submit = true
						}
					}
				}
			})
		} else if ui.TextInput(c, value).Label(q.Question).Placeholder(q.Question).
			Disabled(disabled).Grow(1).Submitted() {
			submit = true
		}
	}
	ready := true
	answers := make(map[string]string, len(values))
	for key, value := range values {
		answers[key] = *value
		if strings.TrimSpace(*value) == "" {
			ready = false
		}
	}
	if len(ask.Questions) > 1 || len(ask.Questions[0].Options) == 0 {
		if ui.PrimaryButton(c, S("ask.answer")).Disabled(disabled || !ready).Clicked() {
			submit = true
		}
	}
	if submit && ready && !disabled {
		a.answerAsk(ask, "", answers, "")
	}
}
