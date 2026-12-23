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
// The leading mark on the title names the pane's agent (its vendor mark when
// the window knows one, otherwise its name). Terminal rows show only the path
// their terminal title carries, without the host prefix. The second line keeps
// the live facts in the order people scan for them:
//
//	agent rows:     [agent] title / [workspace] [directory] [branch] [flags]
//	terminal rows:  path / [terminal] [workspace] [directory] [branch] [flags]
//
// The workspace appears only in the flat and by-kind views; when the list is
// grouped by workspace the heading already names it. The directory is left out
// when the title already is that directory's name. Each second-line field is
// clipped to a fixed length so a long branch or workspace cannot squeeze the
// fields after it off the row; its full text stays in the tooltip. The status
// mark stays at the right edge.
func (a *App) herdrRow(s core.Session, row view.Row, sel func() bool, showRemote bool, remoteName string) {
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
	rawTitle := titleText
	if s.Agent == "" {
		titleText = herdrTerminalTitle(titleText)
	}
	runSize := row.ScreenRunSize
	if runSize <= 0 {
		runSize = row.ScreenSize
	}
	runPart := row.ScreenRunPart
	if runPart <= 0 {
		runPart = row.ScreenPart
	}
	separated := row.ScreenSize > 1 && runSize < row.ScreenSize
	ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
		if row.ScreenSize > 1 {
			// A connector on the row's left edge marks a split screen without
			// making its panes one row. The line is inset at the run's first
			// and last pane so two screens stacked next to each other never
			// merge into one line; a screen whose panes are separated by group
			// headings or filters carries a shared tab tag on its badge and
			// drops the dangling rail.
			a.herdrScreenRail(row, runPart, runSize, separated)
		}
		ui.Column().Style(style.Gap(Space4), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				if s.Agent != "" {
					a.herdrAgentLead(s.Agent)
				}
				title := ui.Text(titleText).Style(style.FontSize(FontBodySm), style.FixedLineHeight(18), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0), style.Dynamic(func() style.Attr {
					if sel() || row.Unread > 0 {
						return style.FontWeight(style.Bold)
					}
					return style.FontWeight(style.Regular)
				}))
				if s.TerminalTitle != "" && s.TerminalTitle != titleText {
					title.Tooltip(s.TerminalTitle)
				} else if rawTitle != titleText {
					title.Tooltip(rawTitle)
				}
			})
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.MaxLines(1), style.MinWidth(0)).Children(func() {
				shown := false
				if s.Agent == "" {
					ui.Row().Style(style.NoShrink(true), style.Gap(Space4), style.Align(style.Center)).Label(S("tab.terminal")).Tooltip(S("tab.terminal")).Children(func() {
						ui.Icon(icon("terminal")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text3), style.NoShrink(true))
					})
					shown = true
				}
				if showRemote {
					a.herdrRemoteMark(s.Source, herdrClip(remoteName, herdrMetaMax))
					shown = true
				}
				if row.ScreenSize > 1 {
					a.herdrScreenBadge(row, separated)
				}
				if a.sidebarNav.grouping != groupWorkspace && s.WorkspaceLabel != "" && s.WorkspaceLabel != titleText && s.WorkspaceLabel != dir {
					ui.Text(herdrClip(s.WorkspaceLabel, herdrMetaMax)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(s.WorkspaceLabel)
					shown = true
				}
				if dir != "" && dir != titleText {
					ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Icon(icon("folder")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
						ui.Text(herdrClip(dir, herdrMetaMax)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(s.Cwd)
					})
					shown = true
				}
				if branch := strings.TrimSpace(s.GitBranch); branch != "" {
					ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Icon(icon("branch")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
						ui.Text(herdrClip(branch, herdrMetaMax)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(S("composer.branch") + ": " + branch)
					})
					shown = true
				}
				if !shown && s.TabLabel != "" && s.TabLabel != titleText {
					ui.Text(herdrClip(s.TabLabel, herdrMetaMax)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(s.TabLabel)
				}
				ui.Spacer()
				a.herdrMarks(s, row)
			})
		})
		// The state sits at the row's right edge, centred on its height: it
		// answers "does this need me" for the whole row, not for one line of it.
		a.statusMark(row.Status, row.Pending, row.Unread)
	})
}

// herdrScreenBadge is the row's split-screen marker: a plain part count when
// the screen's panes are contiguous here, and an accent capsule naming the
// peer panes and their direction when grouping put them in another section.
// Naming the actual peer pane is what makes the relationship readable across
// a group heading, without inventing a code the person has to decode.
func (a *App) herdrScreenBadge(row view.Row, separated bool) {
	badge := []style.Attr{style.NoShrink(true), style.Gap(Space4), style.Align(style.Center)}
	if !separated {
		label := fmt.Sprintf(S("sidebar.sameScreenPart"), row.ScreenPart, row.ScreenSize)
		ui.Row().Style(badge...).Label(label).Tooltip(S("sidebar.sameScreen")).Children(func() {
			ui.Icon(icon("split-right")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Accent.Alpha(.8)), style.NoShrink(true))
			ui.Textf("%d/%d", row.ScreenPart, row.ScreenSize).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1))
		})
		return
	}
	badge = append(badge, style.Padding(0, Space4), style.Radius(RadiusPill), style.Background(a.pal.Accent.Alpha(.10)))
	if len(row.ScreenPeers) == 0 {
		label := fmt.Sprintf(S("sidebar.sameScreenSeparatedPart"), row.ScreenPart, row.ScreenSize)
		ui.Row().Style(badge...).Label(label).Tooltip(S("sidebar.sameScreenSeparated")).Children(func() {
			ui.Icon(icon("split-right")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Accent), style.NoShrink(true))
			ui.Textf("%d/%d", row.ScreenPart, row.ScreenSize).Style(style.FontSize(FontLabel), style.TextColor(a.pal.AccentText), style.MaxLines(1))
		})
		return
	}
	text := herdrClip(row.ScreenPeers[0], 10)
	if extra := len(row.ScreenPeers) - 1; extra > 0 {
		text += fmt.Sprintf(" +%d", extra)
	}
	label := fmt.Sprintf(S("sidebar.sameScreenWithPart"), row.ScreenPart, row.ScreenSize, text)
	arrow := ""
	if row.ScreenPeerDir < 0 {
		arrow = "arrow-up"
	} else if row.ScreenPeerDir > 0 {
		arrow = "arrow-down"
	}
	ui.Row().Style(badge...).Label(label).Tooltip(label).Children(func() {
		ui.Icon(icon("split-right")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Accent), style.NoShrink(true))
		if arrow != "" {
			ui.Icon(icon(arrow)).Style(style.Width(9), style.Height(9), style.TextColor(a.pal.Accent.Alpha(.8)), style.NoShrink(true))
		}
		ui.Text(text).Style(style.FontSize(FontLabel), style.TextColor(a.pal.AccentText), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
	})
}

// herdrScreenRail paints the split-screen connector: a line joining contiguous
// panes of one screen, inset at the run's outer ends so separate screens never
// read as one long rail. A screen spread across groups or filtered away has no
// contiguous run to join and leaves the gutter empty, its identity carried by
// the shared tab tag on the row's badge instead.
func (a *App) herdrScreenRail(row view.Row, runPart, runSize int, separated bool) {
	// A screen split across groups has no contiguous run to connect; its
	// shared tab tag on the badge is the identity. Keep the gutter so the row
	// lines up with the grouped panes without drawing a dangling stub.
	if separated && runSize <= 1 {
		ui.Box().Style(style.Width(2), style.Height(a.sidebarRowHeight()), style.NoShrink(true))
		return
	}
	tip := fmt.Sprintf(S("sidebar.sameScreenPart"), row.ScreenPart, row.ScreenSize)
	label := S("sidebar.sameScreen")
	if separated {
		tip = fmt.Sprintf(S("sidebar.sameScreenSeparatedPart"), row.ScreenPart, row.ScreenSize)
		label = S("sidebar.sameScreenSeparated")
	}
	box := ui.Box().Style(style.Width(2), style.Height(a.sidebarRowHeight()), style.NoShrink(true)).
		Label(label).Tooltip(tip)
	first := runPart <= 1
	last := runPart >= runSize
	box.DrawOver(func(p *ui.Painter, r ui.Rect) {
		top, bottom := r.Y, r.Y+r.H
		if first {
			top += Space8
		}
		if last {
			bottom -= Space8
		}
		if bottom <= top {
			return
		}
		x := r.X + (r.W-2)/2
		ink := a.pal.Accent.Alpha(.55)
		// Rounded caps only on the run's outer ends; internal pane joins stay
		// square so panes read as one continuous line.
		if first {
			p.Fill(ui.Rect{X: x, Y: top, W: 2, H: 2}, ink, 1)
			top++
		}
		if last {
			p.Fill(ui.Rect{X: x, Y: bottom - 2, W: 2, H: 2}, ink, 1)
			bottom--
		}
		if bottom > top {
			p.Fill(ui.Rect{X: x, Y: top, W: 2, H: bottom - top}, ink, 0)
		}
	})
}

// herdrMetaMax bounds one second-line field, in runes including the ellipsis.
// Without it a long branch or directory takes the width of the row and clips
// every field after it to nothing.
const herdrMetaMax = 14

// herdrClip shortens a metadata field to max runes including its ellipsis.
func herdrClip(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

// herdrAgentBadge is the agent mark and name used in a split screen's tile
// header. The sidebar row's leading mark is herdrAgentLead.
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

// herdrAgentLead is the agent mark at the start of an agent row's title line.
// A known vendor gets its own mark; an agent the window has no drawing for
// keeps its name, because a generic drawing beside a name says less than the
// name alone.
func (a *App) herdrAgentLead(agent string) {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return
	}
	if _, known := agentIcon(agent); known {
		ui.Row().Style(style.NoShrink(true), style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center)).Label(agent).Tooltip(agent).Children(func() {
			agentMark(agent, 14)
		})
		return
	}
	ui.Text(herdrClip(agent, herdrMetaMax)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true)).Tooltip(agent)
}

// herdrTerminalTitle drops a terminal title's machine prefix, leaving its path:
// a shell that titles itself "host: ~/work/app" shows only "~/work/app" in the
// list, with the original title in the tooltip. Titles that do not carry a
// machine:path shape are left as they are.
func herdrTerminalTitle(title string) string {
	title = strings.TrimSpace(title)
	i := strings.Index(title, ":")
	if i <= 0 {
		return title
	}
	host := strings.TrimSpace(title[:i])
	rest := strings.TrimSpace(title[i+1:])
	if host == "" || len([]rune(host)) <= 1 || strings.ContainsAny(host, "/\\") {
		return title
	}
	if !herdrLooksLikePath(rest) {
		return title
	}
	return rest
}

func herdrLooksLikePath(s string) bool {
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "~/") || s == "~" || (strings.HasPrefix(s, "~") && strings.Contains(s, "/")) {
		return true
	}
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return true
	}
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return true
	}
	if len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' && (s[2] == '/' || s[2] == '\\') {
		return true
	}
	return false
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

// remoteIconPill is the app's remote symbol in its small tinted pill, the
// same mark Hermes and History rows use for a remote source. It is decorative
// here: the row's accessible name already carries the host.
func (a *App) remoteIconPill() ui.Element {
	return ui.Row().Style(
		style.Width(Space16), style.Height(Space16), style.Align(style.Center), style.Justify(style.Center),
		style.NoShrink(true), style.Radius(RadiusPill), style.Background(a.pal.Accent.Alpha(.10)),
	).AccessHidden(true).Children(func() {
		ui.Icon(icon("remote")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.AccentText))
	})
}

// herdrRemoteMark keeps remote panes readable inside a merged list without
// decorating every row: one quiet system remote symbol, and the host's name
// only when several remote hosts are live at once.
func (a *App) herdrRemoteMark(source core.SourceID, name string) {
	full := a.sourceName(source)
	tip := S("sidebar.remote") + " · " + full
	ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Label(tip).Tooltip(tip).Children(func() {
		a.remoteIconPill()
		if name != "" {
			ui.Text(name).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).Tooltip(full)
		}
	})
}
