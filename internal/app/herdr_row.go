package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// herdrRow draws a herdr pane as a roost row: the pane's title on top and one
// compact line of what tells it apart from its neighbours below.
//
// herdr's own row layout is a terminal sidebar's vocabulary: workspace, tab and
// agent tokens repeated on every pane, with branch and directory depending on
// which of its two layouts a pane happens to use. In this window that read as a
// pile of workspace names and tab labels and left the things a person scans for
// — the branch, the directory, whether the pane is an agent or a shell — either
// buried or missing. The fixed shape below keeps the title first and puts the
// live facts beside it in the order people look for them:
//
//	agent rows:     title / [agent] [workspace] [branch] [directory] [flags]
//	terminal rows:  title / [terminal] [workspace] [branch] [directory] [flags]
//
// The workspace appears only in the flat and by-kind views; when the list is
// grouped by workspace the heading already names it. The directory is left out
// when the title already is that directory's name. Everything that does not fit
// keeps its full text in a tooltip, and the status mark stays at the right edge.
func (a *App) herdrRow(s core.Session, row view.Row, sel, showSource bool) {
	titleText := row.Title
	dir := herdrDirName(s.Cwd)
	if strings.TrimSpace(titleText) == "" {
		titleText = dir
		if titleText == "" {
			titleText = s.WorkspaceLabel
		}
		if titleText == "" {
			titleText = s.TabLabel
		}
	}
	ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
		if row.ScreenSize > 1 {
			// A rail on the row's left edge: consecutive panes of one screen
			// draw one unbroken line, which is the mark that they share a
			// screen without making them one row.
			ui.Box().Style(style.Width(2), style.Height(a.sidebarRowHeight()), style.NoShrink(true), style.Radius(1), style.Background(a.pal.Accent.Alpha(.45))).
				Label(S("sidebar.sameScreen")).Tooltip(fmt.Sprintf(S("sidebar.sameScreenPart"), row.ScreenPart, row.ScreenSize))
		}
		ui.Column().Style(style.Gap(Space4), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				title := ui.Text(titleText).Style(style.FontSize(FontBodySm), style.FixedLineHeight(18), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				if sel || row.Unread > 0 {
					title.Style(style.FontWeight(style.Bold))
				}
				if s.TerminalTitle != "" && s.TerminalTitle != titleText {
					title.Tooltip(s.TerminalTitle)
				}
				if showSource {
					a.herdrSourceTag(s.Source)
				}
			})
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.MaxLines(1), style.MinWidth(0)).Children(func() {
				shown := false
				if s.Agent != "" {
					a.herdrAgentBadge(s.Agent)
					shown = true
				} else {
					ui.Row().Style(style.NoShrink(true), style.Gap(Space4), style.Align(style.Center)).Label(S("tab.terminal")).Tooltip(S("tab.terminal")).Children(func() {
						ui.Icon(icon("terminal")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text3), style.NoShrink(true))
					})
					shown = true
				}
				if row.ScreenSize > 1 {
					ui.Row().Style(style.NoShrink(true), style.Gap(Space4), style.Align(style.Center)).Label(fmt.Sprintf(S("sidebar.sameScreenPart"), row.ScreenPart, row.ScreenSize)).Tooltip(S("sidebar.sameScreen")).Children(func() {
						ui.Icon(icon("split-right")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Accent.Alpha(.8)), style.NoShrink(true))
						ui.Text(fmt.Sprintf("%d/%d", row.ScreenPart, row.ScreenSize)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1))
					})
				}
				if a.sidebarNav.grouping != groupWorkspace && s.WorkspaceLabel != "" && s.WorkspaceLabel != titleText && s.WorkspaceLabel != dir {
					ui.Text(s.WorkspaceLabel).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(s.WorkspaceLabel)
					shown = true
				}
				if branch := strings.TrimSpace(s.GitBranch); branch != "" {
					ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Icon(icon("branch")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
						ui.Text(branch).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(S("composer.branch") + ": " + branch)
					})
					shown = true
				}
				if dir != "" && dir != titleText {
					ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Icon(icon("folder")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
						ui.Text(dir).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(s.Cwd)
					})
					shown = true
				}
				if !shown && s.TabLabel != "" && s.TabLabel != titleText {
					ui.Text(s.TabLabel).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(s.TabLabel)
				}
				ui.Spacer()
				a.herdrMarks(s, row)
			})
		})
		// The state sits at the row's right edge, centred on its height: it
		// answers "does this need me" for the whole row, not for one line of it.
		a.statusMark(row.Status, row.Pending)
	})
}

// herdrAgentBadge is the agent mark and name at the start of an agent row's
// metadata line. A known vendor gets its mark; an unknown one gets the generic
// agent drawing in the row's muted ink, so the kind is still readable.
func (a *App) herdrAgentBadge(agent string) {
	ui.Row().Style(style.NoShrink(true), style.Gap(Space4), style.Align(style.Center)).Label(agent).Tooltip(agent).Children(func() {
		if _, known := agentIcon(agent); known {
			agentMark(agent, 12)
		} else {
			ui.Icon(icon("agent")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text3), style.NoShrink(true))
		}
		ui.Text(agent).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1))
	})
}

// herdrDirName is the last segment of a working directory, the part a person
// recognises in a list. It accepts both path separators because a remote pane
// can report a path from another platform.
func herdrDirName(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	cwd = strings.TrimRight(cwd, "/\\")
	if cwd == "" {
		return ""
	}
	if i := strings.LastIndexAny(cwd, "/\\"); i >= 0 {
		return cwd[i+1:]
	}
	return cwd
}

// herdrMarks are the row's own facts, drawn after the metadata fields. The
// terminal/agent distinction is already the leading mark of the line.
func (a *App) herdrMarks(s core.Session, row view.Row) {
	mark := func(name, label string) {
		ui.Icon(icon(name)).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true)).
			Label(label).Tooltip(label)
	}
	if row.Draft {
		mark("chat", S("sidebar.draft"))
	}
	if row.Pinned {
		mark("lock", S("sidebar.pinned"))
	}
	if s.Agent != "" && !s.Writable && !s.ReadOnly {
		mark("lock", S("settings.readonly"))
	}
	if row.Unread > 0 {
		ui.Text(fmt.Sprint(row.Unread)).Style(style.FontSize(FontLabel), style.FixedLineHeight(14), style.FontWeight(style.Bold), style.TextColor(a.pal.Bg), style.Background(a.pal.Text), style.Padding(0, Space4), style.Radius(RadiusPill)).
			Tooltip(S("sidebar.unread"))
	}
}

// herdrSourceTag marks which host a pane lives on in a multi-host list. It is
// a tiny monogram at the start of the title line, not a long name pill at the
// right (where the status mark lives): a fixed 16-point tinted tile carrying
// one or two letters in the host's colour, with the full name in its tooltip
// and the row's accessible name. Titles stay aligned, nothing truncates it,
// and it reads like a small source avatar rather than a moving status chip.
func (a *App) herdrSourceTag(source core.SourceID) {
	a.sourceMarker(source)
}

func (a *App) sourceMarker(source core.SourceID) {
	label := a.sourceName(source)
	code := a.sourceCode(source)
	color := a.sourceMarkColor(source)
	ui.Row().Style(
		style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center),
		style.NoShrink(true), style.Radius(5), style.Background(color.Alpha(.18)),
	).Label(label).Tooltip(label).AccessHidden(true).Children(func() {
		ui.Text(code).Style(
			style.FontSize(9), style.FixedLineHeight(12), style.FontWeight(style.Bold),
			style.TextColor(color), style.MaxLines(1), style.SingleLine(true),
		).AccessHidden(true)
	})
}

// sourceCode is the monogram a source marker carries: its first letter, or two
// initials when another connected source starts with the same letter, so two
// hosts with a shared first letter still tell themselves apart at a glance.
func (a *App) sourceCode(source core.SourceID) string {
	label := strings.TrimSpace(a.sourceName(source))
	if label == "" {
		return "?"
	}
	runes := []rune(label)
	first := string(runes[0])
	for _, conn := range a.inventoryConnections() {
		if conn.Source.ID == source {
			continue
		}
		other := []rune(strings.TrimSpace(view.SourceLabel(conn.Source)))
		if len(other) > 0 && strings.EqualFold(string(other[0]), first) {
			words := strings.Fields(label)
			if len(words) >= 2 {
				head, next := []rune(words[0]), []rune(words[1])
				if len(head) > 0 && len(next) > 0 {
					return strings.ToUpper(string(head[:1]) + string(next[:1]))
				}
			}
			if len(runes) >= 2 {
				return strings.ToUpper(string(runes[:2]))
			}
		}
	}
	return strings.ToUpper(first)
}

var (
	darkSourceMarks  = []style.Color{style.Hex("#5aa9ff"), style.Hex("#4fd1c5"), style.Hex("#8bc34a"), style.Hex("#f2b84b"), style.Hex("#c58af9"), style.Hex("#ff8a80")}
	lightSourceMarks = []style.Color{style.Hex("#1b6fd1"), style.Hex("#0f7b7b"), style.Hex("#2e7d32"), style.Hex("#a86a00"), style.Hex("#7a4bbf"), style.Hex("#c0392b")}
)

// sourceMarkColor gives each source a stable mark colour for the active theme.
// It is a name hash rather than a connection order: adding a host must not
// repaint the other hosts' dots.
func (a *App) sourceMarkColor(source core.SourceID) style.Color {
	palette := darkSourceMarks
	if a.pal.isLight() {
		palette = lightSourceMarks
	}
	h := uint32(2166136261)
	for i := 0; i < len(source); i++ {
		h ^= uint32(source[i])
		h *= 16777619
	}
	return palette[int(h)%len(palette)]
}
