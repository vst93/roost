package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// latestResponseMetadata is the route the open conversation last ran on, read
// from the events themselves. It is the fallback for a source that does not
// report a live reading: a saved pi, Codex or Claude session records the model
// and the thinking depth on each response, so a read-only history still shows
// them instead of an empty metadata line.
func latestResponseMetadata(events []core.Event, preview *core.Event) (model, provider string, tokens *core.Tokens, reasoning core.Reasoning) {
	if preview != nil && preview.Role == core.RoleAssistant && !preview.Streaming {
		model, provider, tokens, reasoning = preview.Model, preview.Provider, preview.Tokens, preview.Reasoning
	}
	for i := len(events) - 1; i >= 0 && (model == "" || tokens == nil || reasoning.Raw == ""); i-- {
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
		if reasoning.Raw == "" {
			reasoning = e.Reasoning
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

func (p Palette) contextInk(fraction float64) style.Color {
	switch {
	case fraction >= .90:
		return p.Blocked
	case fraction >= .70:
		return p.Working
	default:
		return p.AccentText
	}
}

func (a *App) contextRing(fraction float64, known bool) {
	if !known {
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon("context")).Style(style.Width(18), style.Height(18), style.TextColor(a.pal.Text3), style.NoShrink(true))
		return
	}
	ink := a.pal.contextInk(fraction)
	ui.Box().Style(style.Width(18), style.Height(18), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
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

func (a *App) contextDetails(size float32, s core.Session, model, provider string, tokens *core.Tokens, effort core.Reasoning) {
	c := ui.Current()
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
		window = fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(u.Used)), view.Tokens(int(u.Size)))
	}
	trigger := ui.ButtonBase().Style(style.Height(size), style.MinWidth(size), style.Padding(0, Space8), style.Gap(Space4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Label(label).Description(window).Tooltip(label + "\n" + window)
	open := ui.NewSignal(false)
	trigger.OnClick(func() {
		open.Set(!open.Peek())
	})
	trigger.Expanded(open)
	trigger = withOpenGlassMaterial(trigger, open, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	trigger.FocusRing(true)
	trigger.Children(func() {
		a.contextRing(fraction, known)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if known && a.proseWidth() >= 440 {
			// TODO(mygo 1.0): .TextColor(a.pal.contextInk(fraction)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(percent).Style(style.FontSize(FontLabel), style.TextColor(a.pal.contextInk(fraction))).Unselectable()
		}
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		w, _ := windowSize(c)
		panel.Style(style.Width(min(320, w-2*Space16)), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
		a.popoverSurface(panel)
		field := func(title, value string) {
			if value == "" {
				return
			}
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(title).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
				// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(value).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text)).Selectable()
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
			field(S("composer.lastResponse"), fmt.Sprintf(S("composer.responseTokens"), view.Tokens(tokens.In), view.Tokens(tokens.Out)))
		}
		field(S("composer.effort"), effortValue(effort.Level, effort.Raw))
		field(S("composer.cwd"), s.Cwd)
	}, ui.Placement{Side: ui.SideTop, Align: style.End, Offset: Space8})
	ui.Watch(func() bool { return open.Get() }, func(v, wasOpen bool) {
		// The watch runs once as it is made: only a menu that closes hands
		// the keyboard back.
		if !v && wasOpen {
			trigger.Focus()
		}
	})
}

// effortLabel is a reasoning level as the composer's metadata line says it:
// one short word, so "high" reads as a setting rather than as part of a model
// name. An unknown runtime value is shown as the runtime spelled it.
func effortLabel(level string) string {
	switch level {
	case core.ReasoningOff:
		return S("effort.off")
	case core.ReasoningMinimal:
		return S("effort.minimal")
	case core.ReasoningLow:
		return S("effort.low")
	case core.ReasoningMedium:
		return S("effort.medium")
	case core.ReasoningHigh:
		return S("effort.high")
	case core.ReasoningXHigh:
		return S("effort.xhigh")
	case core.ReasoningMax:
		return S("effort.max")
	}
	return level
}

// effortValue is the detail panel's version: the normalised level and, when the
// runtime spelled it differently, that spelling too. Both are kept because the
// runtime's word is what a person typing /thinking will recognise.
func effortValue(level, raw string) string {
	if level == "" {
		return raw
	}
	label := effortLabel(level)
	if raw == "" || strings.EqualFold(raw, level) {
		return label
	}
	return label + " · " + raw
}
