package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func latestResponseMetadata(events []core.Event, preview *core.Event) (model, provider string, tokens *core.Tokens) {
	if preview != nil && preview.Role == core.RoleAssistant && !preview.Streaming {
		model, provider, tokens = preview.Model, preview.Provider, preview.Tokens
	}
	for i := len(events) - 1; i >= 0 && (model == "" || tokens == nil); i-- {
		e := events[i]
		if e.Streaming {
			continue
		}
		if model == "" {
			model, provider = e.Model, e.Provider
		}
		if tokens == nil && e.Tokens != nil {
			tokens = e.Tokens
		}
	}
	return
}

func providerLabel(provider string) string {
	switch strings.ToLower(provider) {
	case "openai":
		return "OpenAI"
	case "openai-codex":
		return "OpenAI Codex"
	case "openrouter":
		return "OpenRouter"
	case "anthropic":
		return "Anthropic"
	case "google", "google-gemini":
		return "Google"
	case "deepseek":
		return "DeepSeek"
	default:
		return provider
	}
}

func (p Palette) contextInk(fraction float64) ui.Color {
	switch {
	case fraction >= .90:
		return p.Blocked
	case fraction >= .70:
		return p.Working
	default:
		return p.AccentText
	}
}

func (a *App) contextRing(c *ui.Context, fraction float64, known bool) {
	if !known {
		ui.Icon(c, icon("context")).Size(18, 18).TextColor(a.pal.Text3).Shrink(0)
		return
	}
	ink := a.pal.contextInk(fraction)
	ui.Box(c).Size(18, 18).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		x, y := r.X+r.W/2, r.Y+r.H/2
		p.Fill(ui.Rect{X: x - 5, Y: y - 5, W: 10, H: 10}, ink.Alpha(.14), 5)
		var ring ui.Path
		// Start at twelve o'clock and fill clockwise.
		const radius, corner = 7, 7 * .55228475
		ring.MoveTo(x, y-radius).
			CubeTo(x+corner, y-radius, x+radius, y-corner, x+radius, y).
			CubeTo(x+radius, y+corner, x+corner, y+radius, x, y+radius).
			CubeTo(x-corner, y+radius, x-radius, y+corner, x-radius, y).
			CubeTo(x-radius, y-corner, x-corner, y-radius, x, y-radius).Close()
		p.StrokePath(&ring, 2, a.pal.Text2.Alpha(.24))
		if fraction > 0 {
			p.StrokePath(ring.Trim(0, float32(min(fraction, 1))), 2, ink)
		}
	})
}

func (a *App) contextDetails(c *ui.Context, size float32, s core.Session, model, provider string, tokens *core.Tokens) {
	window := S("composer.contextUnavailable")
	label := S("composer.context")
	u := s.ContextUsage
	known := u != nil && u.Used >= 0 && u.Size > 0
	fraction := float64(0)
	percent := ""
	if known {
		fraction = float64(u.Used) / float64(u.Size)
		pct := math.Round(fraction * 100)
		label = fmt.Sprintf(S("composer.contextPercent"), pct)
		percent = fmt.Sprintf("%g%%", pct)
		window = fmt.Sprintf(S("composer.contextTokens"), u.Used, u.Size)
	}
	trigger := ui.ButtonBase(c).Height(size).MinWidth(size).Padding(0, Space8).Gap(Space4).Center().Shrink(0).
		Label(label).Description(window).Tooltip(label + "\n" + window).Radius(RadiusPill)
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
		a.contextRing(c, fraction, known)
		if known && a.proseWidth(c) >= 440 {
			ui.Text(c, percent).FontSize(FontLabel).TextColor(a.pal.contextInk(fraction)).Unselectable()
		}
	})
	pick := ui.PopoverBase(c, trigger, open, func(panel ui.Element) {
		w, _ := c.Size()
		a.popoverSurface(panel.AttachTo(trigger, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(Space8).
			Width(min(320, w-2*Space16)).Radius(RadiusPanel).Padding(Space16).Gap(Space12))
		field := func(title, value string) {
			if value == "" {
				return
			}
			ui.Column(c).Gap(Space4).Children(func() {
				ui.Text(c, title).FontSize(FontLabel).TextColor(a.pal.Text2)
				ui.Text(c, value).FontSize(FontBodySm).TextColor(a.pal.Text).Wrap().Selectable()
			})
		}
		modelKey := "composer.model"
		if s.Model == "" {
			modelKey = "composer.lastModel"
		}
		field(S("composer.provider"), provider)
		field(S(modelKey), model)
		contextTitle := S("composer.contextWindow")
		if known {
			contextTitle = label
		}
		field(contextTitle, window)
		if tokens != nil {
			field(S("composer.lastResponse"), fmt.Sprintf(S("composer.responseTokens"), tokens.In, tokens.Out))
		}
		field(S("composer.effort"), s.ThinkingEffort)
		field(S("composer.cwd"), s.Cwd)
	})
	if pick.Dismissed() {
		trigger.Focus()
	}
}
