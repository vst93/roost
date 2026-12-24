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
	pill := ui.Row().Style(
		style.Height(20), style.Padding(0, Space8), style.Gap(Space4), style.Align(style.Center),
		style.Radius(RadiusPill), style.Background(tone.Alpha(.12)), style.Shrink(1), style.MinWidth(0),
	).Label(label).Tooltip(text)
	pill.Children(func() {
		if mark != "" {
			ui.Icon(icon(mark)).Style(style.Width(11), style.Height(11), style.TextColor(tone), style.NoShrink(true))
		}
		ui.Text(label).Style(style.FontSize(FontLabel), style.FixedLineHeight(14), style.TextColor(tone), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
	})
	return pill
}

// centredNotice puts a chip on one line, centred and bounded to the width it
// is given so a long error shortens instead of overflowing a narrow window.
func (a *App) centredNotice(text string, tone style.Color, mark string) {
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(Space8, Space16), style.MinWidth(0)).Children(func() {
		a.noticeChip(text, tone, mark)
	})
}
