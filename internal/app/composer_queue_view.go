package app

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

const queueVisibleRows = 3

func (a *App) composerQueue(k core.SessionKey) {
	queue := a.queuedOf(k)
	if len(queue) == 0 {
		return
	}
	box := ui.Column().Key("composer-queue").Style(s.Gap(Space4))
	if !ui.Untrack(ui.Current().Preferences).ReduceMotion {
		box = box.Style(
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
			s.Enter(s.Opacity(0), s.Y(6)),
			s.Exit(s.Opacity(0), s.Y(6)),
		)
	}
	box.Children(func() {
		smallH := a.tapSize(22)
		moreH := a.tapSize(26)
		if a.queuePausedAt(k) {
			ui.Row().Key("composer-queue-paused").Style(s.Width(s.Fill), s.Height(a.tapSize(26)), s.Padding(0, Space8), s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusControl)).Material(a.pal.queueGlass()).Children(func() {
				ui.Icon(icon("alert")).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Working), s.NoShrink(true))
				ui.Text(S("queue.pausedAfterStop")).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.MaxLines(1)).Tooltip(S("queue.pauseHint"))
				a.button(S("queue.resume")).Style(s.FontSize(11), s.Height(smallH), s.MinHeight(smallH)).OnClick(func() {
					a.resumeQueue(k)
				})
			})
		}
		total := len(queue)
		expanded := a.queueBacklogExpanded || total <= queueVisibleRows
		start := 0
		if !expanded {
			start = total - queueVisibleRows
		}
		row := func() {
			for i := start; i < total; i++ {
				a.composerQueueBar(k, queue[i], i, total)
			}
		}
		if !expanded && start > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
				a.button(fmt.Sprintf(S("queue.more"), start)).Style(s.FontSize(11), s.Height(moreH), s.MinHeight(moreH)).OnClick(func() {
					a.queueBacklogExpanded = true
					a.refresh()
				})
			})
		}
		if expanded && total > queueVisibleRows {
			ui.ScrollView().Style(s.MaxHeight(170), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(row)
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
				a.button(S("queue.collapse")).Style(s.FontSize(11), s.Height(moreH), s.MinHeight(moreH)).OnClick(func() {
					a.queueBacklogExpanded = false
					a.refresh()
				})
			})
		} else {
			ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(row)
		}
	})
}

func (a *App) composerQueueBar(k core.SessionKey, msg queuedMessage, index, total int) {
	text := msg.text
	if len(msg.attachments) > 0 {
		note := fmt.Sprintf(S("attachment.count"), len(msg.attachments))
		if text == "" {
			text = note
		} else {
			text += " · " + note
		}
	}
	stateLabel := S("queue.waiting")
	ink := a.pal.Text2
	rule := a.pal.AccentText.Alpha(.55)
	iconName := ""
	switch msg.state {
	case queueSending:
		stateLabel = S("queue.sending")
		rule = a.pal.Working
		iconName = "send"
	case queueFailed:
		stateLabel = S("queue.sendFailed")
		ink = a.pal.Blocked
		rule = a.pal.Blocked
		iconName = "alert"
	}
	label := stateLabel + ": " + text
	if msg.state == queueFailed && msg.err != "" {
		label += " — " + msg.err
	}
	tip := barTip(text) + "\n\n" + stateLabel
	if msg.state == queueFailed && msg.err != "" {
		tip += "\n" + msg.err
	}
	bar := ui.Row().Key(fmt.Sprintf("queue-%d", msg.id)).Style(s.Width(s.Fill), s.Height(a.tapSize(26)), s.Padding(0, Space8), s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusControl))
	if !reduceMotionNow() {
		bar = bar.Style(
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
			s.Exit(s.Opacity(0), s.Y(4)),
		)
	}
	bar = bar.Material(a.pal.queueGlass()).Role(ui.RoleGroup).Label(label).Tooltip(tip)
	hovered := ui.NewSignal(false)
	bar.OnHover(hovered.Set)
	bar.MaterialFunc(func() ui.Material {
		if hovered.Get() {
			return a.pal.queueGlassHover()
		}
		return a.pal.queueGlass()
	})
	bar.Children(func() {
		ui.Box().Style(s.Width(2), s.Height(12), s.Radius(RadiusPill), s.Background(rule), s.NoShrink(true))
		if iconName != "" {
			ui.Icon(icon(iconName)).Style(s.Width(11), s.Height(11), s.TextColor(rule), s.NoShrink(true))
		}
		ui.Text(firstLine(text)).Style(s.FontSize(FontLabel), s.TextColor(ink), s.MaxLines(1), s.Shrink(1), s.MinWidth(0))
		ui.Spacer()
		ui.Text(view.Ago(msg.at, time.Now())).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.NoShrink(true))
		labelNow, tipNow := S("queue.sendNow"), S("queue.sendNowHint")
		if msg.state == queueFailed {
			labelNow, tipNow = S("queue.retry"), S("queue.retryHint")
		}
		now := bareIconSquare("send", labelNow, a.tapSize(20))
		now.Tooltip(tipNow)
		now.Disabled(a.draining[k] || msg.state == queueSending)
		now.OnClick(func() {
			a.sendQueuedNow(k, index)
		})
		take := bareIconSquare("close", S("queue.take"), a.tapSize(20))
		take.Tooltip(S("queue.take"))
		take.Disabled(msg.state == queueSending)
		take.OnClick(func() {
			a.takeQueuedMessage(k, index)
		})
	})
}

// firstLine is what a queued bar shows: the message's own first line, cut
// to the bar's length. The rest of the message is the bar's tip.
func firstLine(text string) string {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	return barLine(text, 72)
}
