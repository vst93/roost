package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/client"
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
	delete(a.answerForms, key)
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
	if a.navigationBlocked() || !a.hasSel || a.selected != requestSession(ask) {
		return
	}
	key := ask.Key()
	if st := a.answers[key]; st != nil && st.busy {
		return
	}
	if !a.client.AskMatches(ask) {
		if f := a.answerForms[key]; f != nil {
			f.stale = true
		}
		return
	}
	form := a.bindAnswerForm(ask)
	if form.stale || !a.connected(requestSession(ask)) || !a.capsOf(requestSession(ask)).Has(core.CapApprove) {
		return
	}
	ask = copyRequest(ask)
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
		err := cl.AnswerCurrent(ctx, ask, choice, answers, secret)
		a.update(func() { a.finishAnswer(cl, form, st, ask, err) })
	}()
}

func (a *App) finishAnswer(cl *client.Client, form *answerForm, st *answerState, ask core.Ask, err error) {
	if a.client != cl || a.answerForms[ask.Key()] != form || a.answers[ask.Key()] != st {
		return
	}
	st.busy, st.err = false, err
	if form.stale || !cl.AskMatches(ask) {
		form.stale = true
		return // an old response cannot clear or label a replacement's answer
	}
	if err == nil {
		cl.CompleteAnswer(ask)
		// The form is done: clear it here rather than waiting for the notice the
		// client echoes back. Behind a window that echo is a separate UI-thread
		// callback, so a form would linger (and its inputs stay live) until it
		// arrived; nothing about this form is still usable once the runtime
		// accepted the answer.
		a.clearAsk(ask.Key())
	}
}

func (a *App) askCard(c *ui.Context, ask core.Ask) {
	live := ask
	form := a.bindAnswerForm(live)
	ask = form.ask // a stale form keeps its original prompts and input holders
	st := a.answers[ask.Key()]
	busy := st != nil && st.busy
	canAnswer := a.connected(core.SessionKey{Source: ask.Source, ID: ask.Session}) &&
		a.capsOf(core.SessionKey{Source: ask.Source, ID: ask.Session}).Has(core.CapApprove)
	disabled := busy || !canAnswer || form.stale
	// The card reads as part of the transcript, so it takes the transcript's
	// reading column: the same width, centred on the same axis. Left to fill the
	// pane it reached past the prose on both sides and stood out as the one block
	// that ignored the column.
	ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
		card := ui.Column(c.Key(struct {
			Key  core.AskKey
			Form *answerForm
		}{ask.Key(), form})).Width(a.proseWidth(c)).Padding(Space12, Space16).Radius(RadiusCard).Gap(Space8).
			Border(1, a.pal.Stroke).Material(a.pal.controlGlass())
		if a.shouldRevealRequest(live) {
			card.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
		}
		card.Children(func() {
			if form.stale {
				a.changedAnswerView(c, form, live, busy)
				if a.answerForms[live.Key()] != form {
					return
				}
			}
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, view.AskTitle(ask)).FontSize(13).Bold().TextColor(a.pal.Text).Grow(1)
				badge := "ask.badge"
				if form.stale {
					badge = "ask.previous"
				}
				ui.Text(c, S(badge)).FontSize(11).TextColor(a.pal.Blocked)
			})
			if ask.Body != "" && ask.Body != ask.Title {
				ui.Text(c, ask.Body).FontSize(12).TextColor(a.pal.Text2).Selectable()
			}
			switch ask.Kind {
			case core.AskApproval:
				ui.Row(c).Gap(Space8).Wrap().Children(func() {
					for _, opt := range ask.Options {
						button := a.button(c, opt.Label).Disabled(disabled)
						if opt.Danger {
							button.TextColor(a.pal.Blocked)
						}
						if button.Clicked() {
							a.answerAsk(ask, opt.Value, nil, "")
						}
					}
				})
			case core.AskClarify:
				if ask.Review {
					a.structuredAnswerFields(c, ask, disabled)
				} else {
					a.clarifyFields(c, ask, disabled, form.stale)
				}
			case core.AskSecret:
				value := a.askField(askFieldKey(ask.Key(), "secret"))
				in := a.textInput(c.Key("answer-secret"), value).Label(view.AskTitle(ask)).Password().ReadOnly(form.stale).Disabled(disabled && !form.stale).Grow(1)
				submit := in.Submitted()
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("ask.secretHint")).FontSize(11).TextColor(a.pal.Text3).Grow(1)
					if a.primaryButton(c, S("ask.answer")).Disabled(disabled || strings.TrimSpace(*value) == "").Clicked() {
						submit = true
					}
				})
				if submit && !disabled && strings.TrimSpace(*value) != "" {
					a.answerAsk(ask, "", nil, *value)
				}
			}
			if ask.CanDismiss {
				ui.Row(c).Gap(Space8).Wrap().Children(func() {
					if ask.Review && a.button(c, S("ask.decline")).Disabled(disabled).Clicked() {
						a.answerAsk(ask, "decline", nil, "")
					}
					choice := ""
					if ask.Review {
						choice = "cancel"
					}
					if a.button(c, S("settings.cancel")).Disabled(disabled).Clicked() {
						a.answerAsk(ask, choice, nil, "")
					}
				})
			}

			if busy {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					if !c.Preferences().ReduceMotion {
						ui.Spinner(c)
					}
					ui.Text(c, S("ask.submitting")).FontSize(11).TextColor(a.pal.Text3)
				})
			} else if !canAnswer {
				ui.Text(c, S("ask.unavailable")).FontSize(11).TextColor(a.pal.Text3)
			}
			if st != nil && st.err != nil {
				ui.Text(c, S("ask.failed")).FontSize(12).TextColor(a.pal.Blocked)
				ui.Text(c, S("ask.retryHint")).FontSize(11).TextColor(a.pal.Text3)
			}
		})
	})
}

func (a *App) clarifyFields(c *ui.Context, ask core.Ask, disabled, stale bool) {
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
			ui.Row(c).Gap(Space8).Wrap().Children(func() {
				for _, opt := range q.Options {
					button := a.button(c, opt).Radius(RadiusPill).Disabled(disabled)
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
		} else {
			_, h := c.Size()
			form := a.answerForms[ask.Key()]
			in := a.textArea(c.Key(struct{ Field string }{q.ID}), value).Label(q.Question).Placeholder(q.Question).
				Lines(1, 6).MinHeight(0).MaxHeight(min(float32(120), h*.16)).Padding(Space8, Space8).FixedLineHeight(20).FontSize(13).
				ReadOnly(stale).Disabled(disabled && !stale).FillWidth()
			in.OnTextKey(func(key ui.TextKey) bool {
				if !clarifySubmit(key.Key, key.Mods) {
					return false
				}
				a.submitClarify(ask, form, q.ID, key.Text())
				return true
			})
			if in.Focused() && !disabled {
				mod := "Ctrl"
				if runtime.GOOS == "darwin" {
					mod = "Cmd"
				}
				ui.Text(c, fmt.Sprintf(S("ask.editKeys"), mod)).FontSize(11).TextColor(a.pal.Text3)
			}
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
		if a.primaryButton(c, S("ask.answer")).Disabled(disabled || !ready).Clicked() {
			submit = true
		}
	}
	if submit && ready && !disabled {
		a.answerAsk(ask, "", answers, "")
	}
}
