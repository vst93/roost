package app

import (
	"context"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"runtime"
	"strings"
	"time"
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
	for field := range // answerAsk gates repeat submissions and keeps failure feedback with the
	// question. A successful answer retires the request even if the adapter does
	// not echo an AskDone notice back to its own caller.
	// No UI-owned map is shared with the transport goroutine.
	// an old response cannot clear or label a replacement's answer
	// The form is done: clear it here rather than waiting for the notice the
	// client echoes back. Behind a window that echo is a separate UI-thread
	// callback, so a form would linger (and its inputs stay live) until it
	// arrived; nothing about this form is still usable once the runtime
	// accepted the answer.
	// a stale form keeps its original prompts and input holders
	// The card reads as part of the transcript, so it takes the transcript's
	// reading column: the same width, centred on the same axis. Left to fill the
	// pane it reached past the prose on both sides and stood out as the one block
	// that ignored the column.
	// TODO(mygo 1.0): .Width(a.proseWidth()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// The existing transport contract carries one string per question. Do not
	// invent an encoding for a multiple-selection answer that it cannot carry.
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this handler changes value.Get(), submit, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	// A single choice remains a one-tap answer. Multiple
	// questions collect all values before one submission.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): textArea no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .MaxHeight(min(float32(120), h*.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	a.askHolders {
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
func (a *App) answerAsk(ask core.Ask, choice string, values map[string]string, secret string) {
	if a.navigationBlocked() || !a.hasSel.Get() || a.selected.Get() != requestSession(ask) {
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
		a.update(func() {
			a.finishAnswer(cl, form, st, ask, err)
		})
	}()
}
func (a *App) finishAnswer(cl *client.Client, form *answerForm, st *answerState, ask core.Ask, err error) {
	if a.client != cl || a.answerForms[ask.Key()] != form || a.answers[ask.Key()] != st {
		return
	}
	st.busy, st.err = false, err
	if form.stale || !cl.AskMatches(ask) {
		form.stale = true
		return
	}
	if err == nil {
		cl.CompleteAnswer(ask)
		a.clearAsk(ask.Key())
	}
}
func (a *App) askCard(ask core.Ask) {
	ui.Dynamic(func() {
		a.rev.Get()
		a.askCardBody(ask)
	})
}

func (a *App) askCardBody(ask core.Ask) {
	c := ui.Current()
	live := ask
	form := a.bindAnswerForm(live)
	ask = form.ask
	st := a.answers[ask.Key()]
	busy := st != nil && st.busy
	canAnswer := a.connected(core.SessionKey{Source: ask.Source, ID: ask.Session}) && a.capsOf(core.SessionKey{Source: ask.Source, ID: ask.Session}).Has(core.CapApprove)
	disabled := busy || !canAnswer || form.stale
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
		card := ui.Column().Key(struct {
			Key  core.AskKey
			Form *answerForm
		}{ask.Key(), form}).Style(s.Width(a.proseWidth()), s.Padding(Space12, Space16), s.Radius(RadiusCard), s.Gap(Space8), s.BorderWidth(1), s.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass())
		if a.shouldRevealRequest(live) {
			card.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start})
		}
		card.Children(func() {
			if form.stale {
				a.changedAnswerView(form, live, busy)
				if a.answerForms[live.Key()] != form {
					return
				}
			}
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
				ui.Text(view.AskTitle(ask)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
				badge := "ask.badge"
				if form.stale {
					badge = "ask.previous"
				}
				ui.Text(S(badge)).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
			})
			if ask.Body != "" && ask.Body != ask.Title {
				ui.Text(ask.Body).Style(s.FontSize(12), s.TextColor(a.pal.Text2)).Selectable()
			}
			switch ask.Kind {
			case core.AskApproval:
				ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
					for _, opt := range ask.Options {
						button := a.button(opt.Label).Disabled(disabled)
						if opt.Danger {
							button.Style(s.TextColor(a.pal.Blocked))
						}
						button.OnClick(func() {
							a.answerAsk(ask, opt.Value, nil, "")
						})
					}
				})
			case core.AskClarify:
				if ask.Review {
					a.structuredAnswerFields(ask, disabled)
				} else {
					a.clarifyFields(ask, disabled, form.stale)
				}
			case core.AskSecret:
				value := a.askField(askFieldKey(ask.Key(), "secret"))
				in := a.textInput(value)
				in.Password(true)
				in.ReadOnly(form.stale)
				in.Element = in.Element.Style(s.Grow(1))
				in.Label(view.AskTitle(ask)).Disabled(disabled && !form.stale)
				submit := func() {
					if !disabled && strings.TrimSpace(value.Get()) != "" {
						a.answerAsk(ask, "", nil, value.Get())
					}
				}
				in.OnSubmit(func() {
					submit()
				})
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Text(S("ask.secretHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1))
					a.primaryButton(S("ask.answer")).Disabled(func() bool {
						return disabled || strings.TrimSpace(value.Get()) == ""
					}).OnClick(submit)
				})
			}
			if ask.CanDismiss {
				ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
					if ask.Review {
						a.button(S("ask.decline")).Disabled(disabled).OnClick(func() {
							a.answerAsk(ask, "decline", nil, "")
						})
					}
					choice := ""
					if ask.Review {
						choice = "cancel"
					}
					a.button(S("settings.cancel")).Disabled(disabled).OnClick(func() {
						a.answerAsk(ask, choice, nil, "")
					})
				})
			}
			if busy {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					if !ui.Untrack(c.Preferences).ReduceMotion {
						ui.Spinner()
					}
					ui.Text(S("ask.submitting")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
				})
			} else if !canAnswer {
				ui.Text(S("ask.unavailable")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			}
			if st != nil && st.err != nil {
				ui.Text(S("ask.failed")).Style(s.FontSize(12), s.TextColor(a.pal.Blocked))
				ui.Text(S("ask.retryHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			}
		})
	})
}
func (a *App) clarifyFields(ask core.Ask, disabled, stale bool) {
	c := ui.Current()
	for _, q := range ask.Questions {
		if q.Multi {
			ui.Text(S("ask.multiUnsupported")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
			return
		}
	}
	if len(ask.Questions) == 0 {
		ui.Text(S("ask.unavailable")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		return
	}
	values := make(map[string]*ui.Signal[string], len(ask.Questions))
	submit := false
	for _, q := range ask.Questions {
		value := a.askField(askFieldKey(ask.Key(), q.ID))
		values[q.ID] = value
		ui.Text(q.Question).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		if len(q.Options) > 0 {
			ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
				for _, opt := range q.Options {
					button := a.button(opt).Style(s.Radius(RadiusPill), s.Dynamic(func() s.Attr {
						if value.Get() == opt {
							return s.Background(a.pal.Selected)
						}
						return s.Attr{}
					})).Disabled(disabled)
					button.OnClick(func() {
						value.Set(opt)
						if len(ask.Questions) == 1 {
							submit = true
						}
					})
				}
			})
		} else {
			_, h := windowSize(c)
			form := a.answerForms[ask.Key()]
			in := a.textArea(value)
			in.Lines(1, 6).Placeholder(q.Question).ReadOnly(stale)
			in.Element = in.Element.Style(s.MinHeight(0), s.MaxHeight(min(float32(120), h*.16)), s.Padding(Space8, Space8), s.FixedLineHeight(20), s.FontSize(13), s.Width(s.Fill))
			in.Label(q.Question).Disabled(disabled && !stale)
			in.OnTextKey(func(key ui.TextKey) bool {
				if !clarifySubmit(key.Key, key.Mods) {
					return false
				}
				a.submitClarify(ask, form, q.ID, key.Text())
				return true
			})
			ui.Show(func() bool { return in.Focused() && !disabled }, func() {
				mod := "Ctrl"
				if runtime.GOOS == "darwin" {
					mod = "Cmd"
				}
				ui.Textf(S("ask.editKeys"), mod).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			})
		}
	}
	answers := make(map[string]string, len(values))
	for key, value := range values {
		answers[key] = value.Peek()
	}
	ready := func() bool {
		for _, value := range values {
			if strings.TrimSpace(value.Get()) == "" {
				return false
			}
		}
		return true
	}
	if len(ask.Questions) > 1 || len(ask.Questions[0].Options) == 0 {
		a.primaryButton(S("ask.answer")).Disabled(func() bool { return disabled || !ready() }).OnClick(func() {
			submit = true
		})
	}
	if submit && ready() && !disabled {
		a.answerAsk(ask, "", answers, "")
	}
}
