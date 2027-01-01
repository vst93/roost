package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// noticeChip is a compact one-line status chip: it asks for one line of height,
// ellipsizes long text and keeps the full wording in its tooltip and accessible
// label, so a connection error cannot stretch a phone's layout. mark is the
// leading glyph name, empty for a quiet notice.
func (a *App) noticeChip(text string, tone style.Color, mark string) ui.Element {
	label := oneLine(text, 240)
	pill := withTip(ui.Row().Style(
		style.Height(20), style.Padding(0, Space8), style.Gap(Space4), style.Align(style.Center),
		style.Radius(RadiusPill), style.Background(tone.Alpha(.14)),
		style.BorderWidth(1), style.BorderColor(tone.Alpha(.32)),
		style.Shrink(1), style.MinWidth(0),
	).Label(label), text)
	pill.Children(func() {
		if mark != "" {
			ui.Icon(icon(mark)).Style(style.Width(11), style.Height(11), style.TextColor(tone), style.NoShrink(true))
		}
		ui.Text(label).Style(style.FontSize(FontLabel), style.FontWeight(style.Medium), style.FixedLineHeight(14), style.TextColor(tone), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
	})
	return pill
}

// Page-level notices share one fixed-height strip so an outage reads the same
// on every page and cannot reflow the content around it.
const (
	noticeBarHeight      float32 = 30
	noticeBarHeightPhone float32 = 36
)

// noticeBar is the page-level connection notice: one bounded strip with an
// alert mark, a single clipped line of text and an optional inline action. It
// replaces loose red paragraphs on the session, terminal, tasks and detail
// pages.
func (a *App) noticeBar(text string, tone style.Color, action func()) ui.Element {
	label := oneLine(text, 240)
	h := noticeBarHeight
	if a.phone() {
		h = noticeBarHeightPhone
	}
	bar := withTip(ui.Row().Style(
		style.Width(style.Fill), style.Height(h), style.MinHeight(h),
		style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center),
		style.Radius(RadiusControl), style.Background(tone.Alpha(.10)),
		style.BorderWidth(1), style.BorderColor(tone.Alpha(.30)),
		style.Shrink(1), style.MinWidth(0),
	).Label(label), text)
	bar.Children(func() {
		ui.Icon(icon("alert")).Style(style.Width(13), style.Height(13), style.TextColor(tone), style.NoShrink(true))
		ui.Text(label).Style(style.FontSize(FontLabel), style.FontWeight(style.Medium), style.FixedLineHeight(14), style.TextColor(tone), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		if action != nil {
			action()
		}
	})
	return bar
}

// noticeAction is the compact inline action a notice strip carries, such as
// Retry. It stays inside the strip's fixed height instead of stretching it.
func (a *App) noticeAction(label string, onClick func()) {
	h := float32(22)
	if a.phone() {
		h = 28
	}
	b := ui.Button("")
	b.Label(label)
	b.Style(
		style.Height(h), style.MinHeight(h), style.Padding(0, Space8), style.Radius(RadiusPill),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.97)),
		ui.Animate(colourTransition()),
	)
	b.FocusRing(true)
	b.OnClick(onClick)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(FontLabel), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.SingleLine(true), style.NoShrink(true))
	})
}

// centredNotice puts a bounded notice strip on one line, centred in the width
// it is given so a long error shortens instead of overflowing a narrow window.
func (a *App) centredNotice(text string, tone style.Color) {
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(Space8, Space16), style.MinWidth(0)).Children(func() {
		a.noticeBar(text, tone, nil).Style(style.MaxWidth(560))
	})
}
