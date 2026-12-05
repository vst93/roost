package app

import (
	"encoding/json"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func (a *App) structuredAnswerFields(c *ui.Context, ask core.Ask, disabled bool) {
	answers := make(map[string]string, len(ask.Questions))
	ready := true
	for _, field := range ask.Questions {
		c := c.Key(field.ID)
		key := askFieldKey(ask.Key(), field.ID)
		_, initialized := a.askHolders[key]
		value := a.askField(key)
		if !initialized && field.Default != "" {
			var raw any
			if json.Unmarshal([]byte(field.Default), &raw) == nil {
				if decoded, ok := raw.(string); ok {
					*value = decoded
				} else if raw != nil {
					*value = field.Default
				}
			}
		}
		label := field.Question
		if field.Optional {
			label += " · " + S("ask.optional")
		}
		ui.Text(c, label).FontSize(13).TextColor(a.pal.Text).Wrap()
		if field.Hint != "" {
			ui.Text(c, field.Hint).FontSize(12).TextColor(a.pal.Text2).Wrap()
		}
		if len(field.Options) > 0 {
			a.structuredChoices(c, field, value, disabled)
		} else {
			a.textInput(c.Key("value"), value).Label(field.Question).MinHeight(a.actionSize()).FillWidth().Disabled(disabled)
		}
		if field.Optional && *value == "" {
			continue
		}
		_, err := field.ParseValue(*value)
		if err != nil && *value != "" {
			ui.Text(c, S("ask.invalidValue")).FontSize(12).TextColor(a.pal.Blocked)
		}
		ready = ready && err == nil && (*value != "" || (field.Multi && field.MinItems == nil))
		answers[field.ID] = *value
	}
	if a.primaryButton(c, S("ask.answer")).Disabled(disabled || !ready).Clicked() {
		a.answerAsk(ask, "", answers, "")
	}
}

func (a *App) structuredChoices(c *ui.Context, field core.AskQ, value *string, disabled bool) {
	var selected []string
	if field.Multi {
		_ = json.Unmarshal([]byte(*value), &selected)
	}
	ui.Row(c).Gap(Space8).Wrap().Children(func() {
		for i, option := range field.Options {
			label := option
			if i < len(field.OptionLabels) {
				label = field.OptionLabels[i]
			}
			chosen := *value == option
			if field.Multi {
				chosen = slices.Contains(selected, option)
			}
			button := a.button(c.Key(i), label).AccessSelected(chosen).Disabled(disabled)
			if chosen {
				button.Background(a.pal.Selected)
			}
			if !button.Clicked() {
				continue
			}
			if !field.Multi {
				*value = option
				if chosen && field.Optional {
					*value = ""
				}
				continue
			}
			if chosen {
				selected = slices.DeleteFunc(selected, func(s string) bool { return s == option })
			} else {
				selected = append(selected, option)
			}
			data, _ := json.Marshal(selected)
			*value = string(data)
		}
	})
}
