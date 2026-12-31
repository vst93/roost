package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/tasks"
	"github.com/vst93/roost/internal/view"
)

// taskUsageCore converts a task's API usage into the shared token accounting
// the usage bar and legend already understand.
func taskUsageCore(u tasks.TokenUsage) core.TokenUsage {
	return core.TokenUsage{
		Input: u.Input, Output: u.Output,
		CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
		Reasoning: u.Reasoning,
	}
}

// taskDetailUsage is the task detail's token usage card: one summary line
// with the total (and estimated cost when model prices are configured), and
// a folded breakdown by bucket that expands on a click.
func (a *App) taskDetailUsage(t *tasksOverview) {
	if t == nil || t.detail == nil || t.detail.Usage == nil {
		return
	}
	u := *t.detail.Usage
	total := u.Input + u.Output + u.CacheRead + u.CacheWrite
	if total <= 0 && u.Reasoning <= 0 && u.CostUSD <= 0 {
		return
	}
	slices := a.usageSlices(taskUsageCore(u))
	header := func() {
		b := ui.ButtonBase().Label(S("tasks.usage.title")).FocusRing(true).Style(
			s.Width(s.Fill), s.Padding(Space8, Space12), s.Gap(Space8), s.Align(s.Center),
			s.Radius(RadiusControl),
			s.Hover(s.Background(a.pal.hoverWash())), s.Pressed(s.Background(a.pal.pressWash())),
			ui.Animate(colourTransition()),
		)
		b.Children(func() {
			chevron := "chevron-right"
			if t.usageOpen {
				chevron = "chevron-down"
			}
			ui.Icon(icon(chevron)).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text2), s.NoShrink(true))
			ui.Icon(icon("context")).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text3), s.NoShrink(true))
			ui.Text(S("tasks.usage.title")).Style(s.FontSize(FontLabel), s.FontWeight(s.Bold), s.TextColor(a.pal.Text3))
			ui.Box().Style(s.Grow(1))
			if total > 0 {
				ui.Text(fmt.Sprintf("%s %s", view.Tokens(int(total)), S("composer.usageTokens"))).Style(
					s.FontSize(FontBodySm), s.FontWeight(s.Medium), s.TextColor(a.pal.Text),
				).Tooltip(fmt.Sprintf(S("composer.usageExact"), view.TokensExact(int(total))))
			}
			if u.CostUSD > 0 {
				ui.Text(view.CostUSD(u.CostUSD)).Style(
					s.FontSize(FontLabel), s.FontWeight(s.Medium), s.TextColor(a.pal.Text),
				).Tooltip(S("tasks.usage.costHint"))
			}
		})
		b.OnClick(func() {
			t.usageOpen = !t.usageOpen
			a.refresh()
		})
	}
	card := ui.Column().Style(
		s.Width(s.Fill), s.Radius(RadiusCard), s.Overflow(s.Clip),
		s.Background(a.pal.tasksCardFill()),
		s.BorderWidth(1), s.BorderColor(a.pal.Hairline.Alpha(.55)),
	)
	card.Children(func() {
		header()
		if !t.usageOpen {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, Space12, Space12, Space12), s.Gap(Space8)).Children(func() {
			if total > 0 {
				a.usageBar(slices, total)
			}
			if len(slices) > 0 && total > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
					for _, sl := range slices {
						pct := contextPercentText(float64(sl.tokens) / float64(total))
						ui.Row().Style(s.Gap(Space4), s.Align(s.Center)).Children(func() {
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(RadiusPill), s.Background(sl.color), s.NoShrink(true))
							ui.Text(fmt.Sprintf("%s %s · %s", sl.label, view.Tokens(int(sl.tokens)), pct)).Style(
								s.FontSize(FontLabel), s.TextColor(a.pal.Text2),
							)
						})
					}
				})
			}
			if u.CostUSD > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text(S("tasks.usage.cost")).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3))
					ui.Text(view.CostUSD(u.CostUSD)).Style(s.FontSize(FontBodySm), s.FontWeight(s.Medium), s.TextColor(a.pal.Text))
					ui.Text(S("tasks.usage.costHint")).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.MaxLines(2))
				})
			}
		})
	})
}
