package app

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func latestResponseMetadata(events []core.Event, preview *core.Event) (model string, tokens *core.Tokens) {
	if preview != nil && preview.Role == core.RoleAssistant && !preview.Streaming {
		model, tokens = preview.Model, preview.Tokens
	}
	for i := len(events) - 1; i >= 0 && (model == "" || tokens == nil); i-- {
		e := events[i]
		if e.Streaming {
			continue
		}
		if model == "" {
			model = e.Model
		}
		if tokens == nil && e.Tokens != nil {
			tokens = e.Tokens
		}
	}
	return
}

func (a *App) contextDetails(c *ui.Context, size float32, s core.Session, model string, tokens *core.Tokens) {
	window := S("composer.contextUnavailable")
	label := S("composer.context")
	if u := s.ContextUsage; u != nil && u.Used >= 0 && u.Size > 0 {
		pct := math.Round(float64(u.Used) / float64(u.Size) * 100)
		label = fmt.Sprintf(S("composer.contextPercent"), pct)
		window = fmt.Sprintf(S("composer.contextTokens"), u.Used, u.Size)
	}
	trigger := ui.ButtonBase(c).Height(size).MinWidth(size).Padding(0, Space8).Gap(Space4).Shrink(0).
		Label(label).Tooltip(window).Radius(RadiusPill)
	open := ui.Local(trigger, "context-open", func() bool { return false })
	if trigger.Clicked() {
		*open = !*open
	}
	trigger.Expanded(*open)
	if *open || trigger.Pressed() {
		trigger.Material(a.pal.controlGlassPressed())
	} else if trigger.Hovered() {
		trigger.Material(a.pal.controlGlassHover())
	}
	if trigger.FocusVisible() {
		trigger.FocusRing(true)
	}
	trigger.Children(func() {
		ui.Text(c, label).FontSize(FontLabel).TextColor(a.pal.Text2).Unselectable()
		ui.Icon(c, icon("chevron-down")).Size(10, 10).TextColor(a.pal.Text2)
	})
	pick := ui.PopoverBase(c, trigger, open, func(panel ui.Element) {
		w, _ := c.Size()
		a.popoverSurface(c, panel.AttachTo(trigger, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(Space8).
			Width(min(320, w-2*Space16)).Radius(RadiusPanel).Padding(Space16).Gap(Space12))
		field := func(key, value string) {
			if value == "" {
				return
			}
			ui.Column(c).Gap(Space4).Children(func() {
				ui.Text(c, S(key)).FontSize(FontLabel).TextColor(a.pal.Text2)
				ui.Text(c, value).FontSize(FontBodySm).TextColor(a.pal.Text).Wrap().Selectable()
			})
		}
		modelKey := "composer.model"
		if s.Model == "" {
			modelKey = "composer.lastModel"
		}
		field(modelKey, model)
		field("composer.contextWindow", window)
		if tokens != nil {
			field("composer.lastResponse", fmt.Sprintf(S("composer.responseTokens"), tokens.In, tokens.Out))
		}
		field("composer.effort", s.ThinkingEffort)
		field("composer.cwd", s.Cwd)
	})
	if pick.Dismissed() {
		trigger.Focus()
	}
}
