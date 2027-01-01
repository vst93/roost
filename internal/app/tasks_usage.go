package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// taskUsageBucket is one row of the task usage breakdown with the colour its
// bar segment and legend dot share.
type taskUsageBucket struct {
	label  string
	tokens int64
	color  s.Color
}

// taskUsageBuckets splits a task's cumulative counters into the buckets a
// provider bills, keeping zero buckets visible so the breakdown always names
// input, output and both cache directions.
func (a *App) taskUsageBuckets(u core.TokenUsage) []taskUsageBucket {
	reasoning := min(u.Reasoning, u.Output)
	if reasoning < 0 {
		reasoning = 0
	}
	buckets := []taskUsageBucket{
		{S("composer.usageInput"), u.Input, a.pal.ScreenTones[0]},
		{S("composer.usageOutput"), u.Output - reasoning, a.pal.ScreenTones[1]},
		{S("composer.usageCacheRead"), u.CacheRead, a.pal.ScreenTones[2]},
		{S("composer.usageCacheWrite"), u.CacheWrite, a.pal.ScreenTones[3]},
	}
	if reasoning > 0 {
		buckets = append(buckets, taskUsageBucket{S("composer.usageReasoning"), reasoning, a.pal.ScreenTones[5]})
	}
	return buckets
}

// formatTokenCost writes an estimated cost in USD: four decimals under a cent
// so a small task does not read as free, then two decimals once it matters.
func formatTokenCost(v float64) string {
	switch {
	case v <= 0:
		return "$0"
	case v < 0.01:
		return fmt.Sprintf("$%.4f", v)
	case v < 1:
		return fmt.Sprintf("$%.3f", v)
	default:
		return fmt.Sprintf("$%.2f", v)
	}
}

// taskDetailUsage is the collapsible token-usage card on the task detail page:
// the task's total and optional estimated cost stay on the header when folded,
// and the expanded body shows the proportional bar and each token bucket.
func (a *App) taskDetailUsage(t *tasksOverview) {
	d := t.detail
	if d == nil || d.Usage == nil || d.Usage.Empty() {
		return
	}
	u := *d.Usage
	total := u.Total()
	cost, priced := a.settings.Get().TokenPricing.Cost(u)
	costHint := S("tasks.usage.cost")
	if !priced && d.UsageCostUSD != nil && *d.UsageCostUSD > 0 {
		cost, priced = *d.UsageCostUSD, true
		costHint = S("tasks.usage.costHint")
	}

	card := ui.Column().Style(
		s.Width(s.Fill), s.Radius(RadiusCard), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
		s.Background(a.pal.tasksCardFill()), s.Overflow(s.Clip),
	)
	card.Children(func() {
		toggle := ui.ButtonBase().Key("task-usage-toggle").Label(S("tasks.usage")).Style(
			s.Width(s.Fill), s.Padding(Space8, Space12), s.Gap(Space8), s.Align(s.Center),
			s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		)
		toggle.OnClick(func() {
			t.usageCollapsed = !t.usageCollapsed
			a.refresh()
		})
		toggle.Children(func() {
			chevron := "chevron-down"
			if t.usageCollapsed {
				chevron = "chevron-right"
			}
			ui.Icon(icon(chevron)).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text2), s.NoShrink(true))
			ui.Text(S("tasks.usage")).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.NoShrink(true))
			withTip(ui.Text(view.Tokens(int(total))).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text)), fmt.Sprintf(S("composer.usageExact"), view.TokensExact(int(total))))
			ui.Text(S("composer.usageTokens")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0))
			if priced {
				withTip(ui.Text(formatTokenCost(cost)).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2), s.NoShrink(true)), costHint)
			}
		})
		if t.usageCollapsed {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8), s.Padding(0, Space12, Space12, Space12)).Children(func() {
			a.usageBar(a.usageSlices(u), total)
			ui.Row().Style(s.Width(s.Fill), s.Gap(Space12), s.Wrap(true), s.Align(s.Center)).Children(func() {
				for _, b := range a.taskUsageBuckets(u) {
					ui.Row().Style(s.Gap(Space4), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(RadiusPill), s.Background(b.color), s.NoShrink(true))
						withTip(ui.Text(fmt.Sprintf("%s %s", b.label, view.Tokens(int(b.tokens)))).Style(s.FontSize(11), s.TextColor(a.pal.Text2)), view.TokensExact(int(b.tokens)))
					})
				}
			})
			if priced {
				ui.Text(S("tasks.usage.cost")+": "+formatTokenCost(cost)).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			}
		})
	})
}
