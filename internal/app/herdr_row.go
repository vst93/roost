package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// herdrRow draws a herdr pane the way herdr's own config asks for it.
//
// The runtime keeps a row layout per kind of row — one for agents, one for plain
// terminals, and a per-agent override — and this draws exactly those fields in
// exactly that order. It is not this window's row with herdr's fields sprinkled in:
// someone who put the tab second and the agent third did so because that is the
// order they read in, and a row that added a source tag and an age on top would be
// showing them a different list from the one in their terminal.
//
// What stays is what a row needs to be a row here: it is still clickable, still
// shows the selected and hovered states, and still carries a status mark. Those are
// not fields of the layout; they are how the list behaves.
func (a *App) herdrRow(s core.Session, row view.Row, sel bool) {
	lines := herdrtui.SidebarRows(s)
	// The row is always named. herdr's layouts describe a row; they do not name
	// it, because in herdr the thing being listed is a workspace or an agent and
	// its own layout says so. This list holds panes, and four panes of one
	// workspace share every field the spaces layout has — without the title they
	// would be four identical lines. The title is what herdr's own tab row shows
	// for the same pane.
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	title := ui.Text(row.Title).Style(style.FontSize(FontBodySm), style.FixedLineHeight(18), style.TextColor(a.pal.Text), style.MaxLines(1))
	if sel || row.Unread > 0 {
		title.Style(style.FontWeight(style.Bold))
	}
	// A layout that already names the pane is not named twice.
	lines = dropTitleLine(lines, row.Title)
	// A row is two lines, and the title is the first of them. herdr's config can
	// ask for more — two rows of tokens, or a row of three long fields — and a row
	// that grew to three lines pushed every row under it down and left the list
	// ragged. What the config asks for is honoured inside the space a row has: the
	// remaining lines are drawn on the second line, in the config's order, and
	// what does not fit is dropped rather than wrapped. The whole row is still
	// named for assistive technology, so nothing is lost to a screen reader.
	if len(lines) == 0 {
		return
	}
	ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.MaxLines(1)).Children(func() {
		// The state is the first thing on the second line: it is this window's
		// answer to "does this need me", and a row whose config fills the line
		// should still say so.
		a.statusMark(row.Status, row.Pending)
		a.herdrMarks(s, row)
		for _, fields := range lines {
			for _, field := range fields {
				a.herdrField(field, s.Status, false, sel)
			}
		}
	})
}

// dropTitleLine removes a configured line that says nothing but the row's own
// title: a config that asks for `terminal_title` has already named the pane, and
// printing the same words above them is one line of the row spent on nothing.
func dropTitleLine(lines [][]herdrtui.SidebarField, title string) [][]herdrtui.SidebarField {
	if title == "" {
		return lines
	}
	out := lines[:0]
	for _, fields := range lines {
		if len(fields) == 1 && fields[0].Text == title {
			continue
		}
		out = append(out, fields)
	}
	return out
}

// herdrField is one configured field of a row.
//
// The state mark is drawn rather than spelled: herdr's `state_icon` is a mark in its
// own UI too, and a row that read "working workspace tab" would be the token list
// rather than the row. Everything else is a word, in the ink and weight the config
// asked for.
func (a *App) herdrField(field herdrtui.SidebarField, status core.Status, first, sel bool) {
	ink := a.pal.Text2
	switch field.Kind {
	case "workspace", "tab":
		ink = a.pal.Text
	case "state_icon":
		// The mark has no text: its colour is the whole of it.
		// TODO(mygo 1.0): .Background(a.stateInk(string(status))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(RadiusPill), style.Background(a.stateInk(string(status))), style.NoShrink(true))
		return
	case "state_text":
		ink = a.stateInk(field.Text)
	}
	if field.Color != "" {
		if parsed, ok := parseHexColor(field.Color); ok {
			ink = parsed
		}
	}
	// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	text := ui.Text(field.Text).Style(style.FontSize(FontLabel), style.TextColor(ink), style.MaxLines(1), style.Shrink(1), style.MinWidth(0))
	if field.Bold || first && sel {
		text.Style(style.FontWeight(style.Bold))
	}
	if field.Dim {
		text.Style(style.TextColor(ink.Alpha(.7)))
	}
	if field.Kind == "terminal_title" || field.Kind == "terminal_title_stripped" {
		// The title is what the program in the pane said; the whole of it is
		// worth keeping, and a cut row title cannot say what it was.
		text.Tooltip(field.Text)
	}
}

// herdrMarks are the row's own facts, drawn after the configured fields.
func (a *App) herdrMarks(s core.Session, row view.Row) {
	mark := func(name, label string) {
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon(name)).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true)).
			Label(label).Tooltip(label)
	}
	if row.Draft {
		mark("chat", S("sidebar.draft"))
	}
	if row.Pinned {
		mark("lock", S("sidebar.pinned"))
	}
	if !s.Writable {
		mark("lock", S("settings.readonly"))
	}
	if row.Unread > 0 {
		// TODO(mygo 1.0): .TextColor(a.pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(fmt.Sprint(row.Unread)).Style(style.FontSize(FontLabel), style.FixedLineHeight(14), style.FontWeight(style.Bold), style.TextColor(a.pal.Bg), style.Background(a.pal.Text), style.Padding(0, Space4), style.Radius(RadiusPill)).
			Tooltip(S("sidebar.unread"))
	}
}

// stateInk is the colour of a state: the same three colours the rest of the window
// uses for the same three states, so a mark means one thing everywhere.
func (a *App) stateInk(state string) style.Color {
	switch state {
	case "working":
		return a.pal.Working
	case "blocked":
		return a.pal.Blocked
	case "idle", "done":
		return a.pal.Done
	}
	return a.pal.Text3
}

// parseHexColor reads the `#rgb` or `#rrggbb` a herdr config writes for a token.
func parseHexColor(value string) (style.Color, bool) {
	if len(value) != 4 && len(value) != 7 {
		return style.Transparent, false
	}
	if value[0] != '#' {
		return style.Transparent, false
	}
	digit := func(b byte) (uint8, bool) {
		switch {
		case b >= '0' && b <= '9':
			return b - '0', true
		case b >= 'a' && b <= 'f':
			return b - 'a' + 10, true
		case b >= 'A' && b <= 'F':
			return b - 'A' + 10, true
		}
		return 0, false
	}
	if len(value) == 4 {
		var rgb [3]uint8
		for i := 0; i < 3; i++ {
			d, ok := digit(value[i+1])
			if !ok {
				return style.Transparent, false
			}
			rgb[i] = d * 17
		}
		return style.RGBA(rgb[0], rgb[1], rgb[2], 1), true
	}
	var rgb [3]uint8
	for i := 0; i < 3; i++ {
		hi, ok1 := digit(value[1+i*2])
		lo, ok2 := digit(value[2+i*2])
		if !ok1 || !ok2 {
			return style.Transparent, false
		}
		rgb[i] = hi*16 + lo
	}
	return style.RGBA(rgb[0], rgb[1], rgb[2], 1), true
}
