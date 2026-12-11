package app

import (
	"encoding/json"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func (a *App) structuredAnswerFields(ask core.Ask, disabled bool) {
	answers := make(map[string]string, len(ask.Questions))
	ready := true
	for _, field := range ask.Questions {
		key := askFieldKey(ask.Key(), field.ID)
		_, initialized := a.askHolders[key]
		value := a.askField(key)
		if !initialized && field.Default != "" {
			var raw any
			if json.Unmarshal([]byte(field.Default), &raw) == nil {
				if decoded, ok := raw.(string); ok {
					value.Set(decoded)
				} else if raw != nil {
					value.Set(field.Default)
				}
			}
		}
		label := field.Question
		if field.Optional {
			label += " · " + S("ask.optional")
		}
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text))
		if field.Hint != "" {
			// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(field.Hint).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		}
		if len(field.Options) > 0 {
			// TODO(mygo 1.0): structuredChoices reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
			a.structuredChoices(field, value, disabled)
		} else {
			// TODO(mygo 1.0): textInput reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
			// TODO(mygo 1.0): .MinHeight(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			a.textInput(value).Label(field.Question).Style(style.MinHeight(a.actionSize()), style.Width(style.Fill)).Disabled(disabled)
		}
		if field.Optional && value.Get() == "" {
			continue
		}
		_, err := field.ParseValue(value.Get())
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if err != nil && value.Get() != "" {
			// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("ask.invalidValue")).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
		}
		ready = ready && err == nil && (value.Get() != "" || (field.Multi && field.MinItems == nil))
		answers[field.ID] = value.Get()
	}
	a.primaryButton(S("ask.answer")).Disabled(disabled || !ready).OnClick(func() {
		a.answerAsk(ask, "", answers, "")
	})
}

func (a *App) structuredChoices(field core.AskQ, value *ui.Signal[string], disabled bool) {
	var selected []string
	if field.Multi {
		_ = json.Unmarshal([]byte(value.Get()), &selected)
	}
	ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
		for i, option := range field.Options {
			label := option
			if i < len(field.OptionLabels) {
				label = field.OptionLabels[i]
			}
			chosen := value.Get() == option
			if field.Multi {
				chosen = slices.Contains(selected, option)
			}
			button := a.button(label).AccessSelected(chosen).Disabled(disabled)
			if chosen {
				button.Style(style.Background(a.pal.Selected))
			}
			button.OnClick(func() {
				if !field.Multi {
					if chosen && field.Optional {
						value.Set("")
						return
					}
					value.Set(option)
					return
				}
				if chosen {
					selected = slices.DeleteFunc(selected, func(s string) bool { return s == option })
				} else {
					selected = append(selected, option)
				}
				data, _ := json.Marshal(selected)
				value.Set(string(data))
			})
		}
	})
}
