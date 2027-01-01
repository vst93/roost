package app

import (
	"regexp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/syntax"
	"github.com/vst93/roost/internal/tasks"
)

type diffLineKind uint8

const (
	diffContext diffLineKind = iota
	diffAdd
	diffDel
)

type diffLine struct {
	kind         diffLineKind
	oldNo, newNo int
	text         string
}

type diffHunk struct {
	header             string
	oldStart, oldCount int
	newStart, newCount int
	lines              []diffLine
}

var diffHunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$`)

// parseUnifiedDiff splits a git unified diff into hunks with line numbers
// assigned. Anything that is not a hunk (file headers, binary notes) is
// ignored; a patch with no hunks falls back to plain text in the view.
func parseUnifiedDiff(patch string) []diffHunk {
	raw := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	var hunks []diffHunk
	inHunk := false
	for i, line := range raw {
		if m := diffHunkHeader.FindStringSubmatch(line); m != nil {
			oldStart, _ := strconv.Atoi(m[1])
			oldCount := 1
			if m[2] != "" {
				oldCount, _ = strconv.Atoi(m[2])
			}
			newStart, _ := strconv.Atoi(m[3])
			newCount := 1
			if m[4] != "" {
				newCount, _ = strconv.Atoi(m[4])
			}
			hunks = append(hunks, diffHunk{
				header: line, oldStart: oldStart, oldCount: oldCount,
				newStart: newStart, newCount: newCount,
			})
			inHunk = true
			continue
		}
		if !inHunk || len(hunks) == 0 {
			continue
		}
		if line == "" {
			if i == len(raw)-1 {
				continue
			}
			hunks[len(hunks)-1].lines = append(hunks[len(hunks)-1].lines, diffLine{kind: diffContext})
			continue
		}
		if strings.HasPrefix(line, "\\") {
			continue
		}
		h := &hunks[len(hunks)-1]
		switch line[0] {
		case ' ':
			h.lines = append(h.lines, diffLine{kind: diffContext, text: line[1:]})
		case '+':
			h.lines = append(h.lines, diffLine{kind: diffAdd, text: line[1:]})
		case '-':
			h.lines = append(h.lines, diffLine{kind: diffDel, text: line[1:]})
		default:
			inHunk = false
		}
	}
	for hi := range hunks {
		h := &hunks[hi]
		oldNo, newNo := h.oldStart, h.newStart
		if h.oldCount > 0 && oldNo == 0 {
			oldNo = 1
		}
		if h.newCount > 0 && newNo == 0 {
			newNo = 1
		}
		for i := range h.lines {
			switch h.lines[i].kind {
			case diffContext:
				h.lines[i].oldNo, h.lines[i].newNo = oldNo, newNo
				oldNo++
				newNo++
			case diffDel:
				h.lines[i].oldNo = oldNo
				oldNo++
			case diffAdd:
				h.lines[i].newNo = newNo
				newNo++
			}
		}
	}
	return hunks
}

type diffRow struct {
	left, right *diffLine
}

// splitDiffRows pairs a hunk's deletions and additions for the side-by-side
// view: context on both sides, runs of removals beside the additions that
// replaced them.
func splitDiffRows(h diffHunk) []diffRow {
	lines := h.lines
	rows := make([]diffRow, 0, len(lines))
	for i := 0; i < len(lines); {
		if lines[i].kind == diffContext {
			rows = append(rows, diffRow{left: &lines[i], right: &lines[i]})
			i++
			continue
		}
		start := i
		for i < len(lines) && lines[i].kind != diffContext {
			i++
		}
		var dels, adds []*diffLine
		for j := start; j < i; j++ {
			if lines[j].kind == diffDel {
				dels = append(dels, &lines[j])
			} else {
				adds = append(adds, &lines[j])
			}
		}
		for k := 0; k < max(len(dels), len(adds)); k++ {
			var row diffRow
			if k < len(dels) {
				row.left = dels[k]
			}
			if k < len(adds) {
				row.right = adds[k]
			}
			rows = append(rows, row)
		}
	}
	return rows
}

type diffHighlighter struct {
	tok                syntax.Tokenizer
	oldState, newState uint64
	colors             *markdown.CodeColors
	base               s.Color
}

func newDiffHighlighter(path string, base s.Color) *diffHighlighter {
	h := &diffHighlighter{colors: markdown.DefaultCodeColors(), base: base}
	if lang := syntax.LanguageFor(path); lang != nil {
		h.tok = lang.Tokenizer
	}
	return h
}

func (h *diffHighlighter) resetHunk() {
	h.oldState, h.newState = 0, 0
}

func (h *diffHighlighter) color(k syntax.TokenKind) s.Color {
	if k == syntax.TokenText {
		return h.base
	}
	if c := h.colors.Tokens[k].Color; c.IsSet() {
		return c
	}
	return h.base
}

func (h *diffHighlighter) tokenSpans(text string, toks []syntax.Token) []ui.Span {
	if len(toks) == 0 {
		if text == "" {
			return []ui.Span{{Text: " ", Style: s.TextColor(h.base)}}
		}
		return []ui.Span{{Text: text, Style: s.TextColor(h.base)}}
	}
	spans := make([]ui.Span, 0, len(toks)+1)
	start := 0
	for _, tk := range toks {
		end := min(tk.End, len(text))
		if end > start {
			st := s.TextColor(h.color(tk.Kind))
			ts := h.colors.Tokens[tk.Kind]
			if ts.Bold {
				st = s.Of(st, s.FontWeight(s.Semibold))
			}
			if ts.Italic {
				st = s.Of(st, s.Italic(true))
			}
			spans = append(spans, ui.Span{Text: text[start:end], Style: st})
			start = end
		}
	}
	if start < len(text) {
		spans = append(spans, ui.Span{Text: text[start:], Style: s.TextColor(h.base)})
	}
	if len(spans) == 0 {
		spans = append(spans, ui.Span{Text: " ", Style: s.TextColor(h.base)})
	}
	return spans
}

// spans tokenizes one line of one side of the diff, carrying the tokenizer's
// state across lines so multi-line strings and comments keep their colour.
func (h *diffHighlighter) spans(text string, oldSide bool) []ui.Span {
	if h.tok == nil {
		return h.tokenSpans(text, nil)
	}
	state := h.newState
	if oldSide {
		state = h.oldState
	}
	var toks []syntax.Token
	toks, next := h.tok.Tokenize(text, state, nil)
	if oldSide {
		h.oldState = next
	} else {
		h.newState = next
	}
	return h.tokenSpans(text, toks)
}

func (h *diffHighlighter) contextSpans(text string) []ui.Span {
	if h.tok == nil {
		return h.tokenSpans(text, nil)
	}
	// A context line exists in both files; keep both states moving.
	_, h.oldState = h.tok.Tokenize(text, h.oldState, nil)
	return h.spans(text, false)
}

func (a *App) taskDiffView(t *tasksOverview, path, patch string) ui.Element {
	return a.diffViewBox("task-patch", path, patch, t.diffMode, func(mode string) {
		t.diffMode = mode
		a.refresh()
	}, true)
}

// diffViewBox renders a file's unified patch. showToggle places the
// unified/split switch in its header; the conversation changes panel keeps the
// switch in the panel header so it stays reachable before a file is expanded.
func (a *App) diffViewBox(key, path, patch, mode string, onMode func(string), showToggle bool) ui.Element {
	box := ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Background(a.pal.Code), s.Radius(RadiusCard),
		s.BorderWidth(1), s.BorderColor(a.pal.Stroke), s.Overflow(s.Clip),
	)
	box.Children(func() {
		a.diffHeaderRow(path, mode, onMode, showToggle)
		hunks := parseUnifiedDiff(patch)
		if len(hunks) == 0 {
			ui.Column().Style(s.Padding(Space12)).Children(func() {
				ui.Text(patch).Style(s.Font(MonoCode), s.FontSize(11), s.LineHeight(1.5), s.TextColor(a.pal.Text))
			})
			return
		}
		hl := newDiffHighlighter(path, a.pal.Text)
		if mode == "split" {
			a.taskDiffSplit(hunks, hl)
		} else {
			a.taskDiffUnified(hunks, hl)
		}
	})
	return box
}

func (a *App) diffHeaderRow(path, mode string, onMode func(string), showToggle bool) {
	label := S("tasks.diff.title")
	if lang := syntax.LanguageFor(path); lang != nil && lang.Name != "" {
		label += " · " + lang.Name
	}
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(Space4, Space8, Space4, Space12), s.Gap(Space8),
		s.Align(s.Center), s.BorderWidth(0, 0, 0, 1), s.BorderColor(a.pal.Hairline),
	).Children(func() {
		ui.Icon(icon("file")).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Text3), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		if !showToggle {
			return
		}
		ui.Row().Style(s.Gap(Space4), s.Padding(0), s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()), s.NoShrink(true)).Children(func() {
			a.diffModeButton("unified", S("tasks.diff.unified"), mode != "split", func() { onMode("unified") })
			a.diffModeButton("split-right", S("tasks.diff.split"), mode == "split", func() { onMode("split") })
		})
	})
}

func (a *App) diffModeButton(iconName, label string, active bool, on func()) ui.Element {
	ink := a.pal.Text2
	bg := s.Transparent
	if active {
		ink = a.pal.AccentText
		bg = a.pal.Selected
	}
	size := a.tapSize(24)
	b := withTip(ui.ButtonBase().Style(
		s.Width(size), s.Height(size), s.Radius(RadiusPill), s.Align(s.Center), s.Justify(s.Center),
		s.Background(bg), s.Hover(s.Background(a.pal.Hover.Alpha(.6))), ui.Animate(colourTransition()),
	).Label(label), label)
	b.FocusRing(true)
	b.Children(func() {
		ui.Icon(icon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(ink))
	})
	b.OnClick(on)
	return b
}

func (a *App) taskDiffHunkHeader(header string) {
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(Space4, Space12), s.Background(a.pal.AccentText.Alpha(.08)),
	).Children(func() {
		ui.Text(header).Style(
			s.Font(MonoCode), s.FontSize(10), s.FontWeight(s.Semibold),
			s.TextColor(a.pal.AccentText), s.Grow(1), s.MinWidth(0),
		)
	})
}

func (a *App) taskDiffUnified(hunks []diffHunk, hl *diffHighlighter) {
	for _, h := range hunks {
		hl.resetHunk()
		a.taskDiffHunkHeader(h.header)
		for _, ln := range h.lines {
			ln := ln
			bg := s.Transparent
			sign, signInk := " ", a.pal.Text3
			switch ln.kind {
			case diffAdd:
				bg, sign, signInk = a.pal.Done.Alpha(.12), "+", a.pal.Done
			case diffDel:
				bg, sign, signInk = a.pal.Danger.Alpha(.12), "-", a.pal.Danger
			}
			var spans []ui.Span
			switch ln.kind {
			case diffAdd:
				spans = hl.spans(ln.text, false)
			case diffDel:
				spans = hl.spans(ln.text, true)
			default:
				spans = hl.contextSpans(ln.text)
			}
			ui.Row().Style(
				s.Width(s.Fill), s.Align(s.Start), s.Background(bg), s.Padding(0, Space8),
				s.Gap(Space4), s.MinHeight(18),
			).Children(func() {
				oldTxt, newTxt := "", ""
				if ln.oldNo > 0 {
					oldTxt = strconv.Itoa(ln.oldNo)
				}
				if ln.newNo > 0 {
					newTxt = strconv.Itoa(ln.newNo)
				}
				ui.Text(oldTxt).Style(s.Width(30), s.TextAlign(s.End), s.Font(MonoCode), s.FontSize(10), s.TextColor(a.pal.Text3.Alpha(.7)), s.NoShrink(true))
				ui.Text(newTxt).Style(s.Width(30), s.TextAlign(s.End), s.Font(MonoCode), s.FontSize(10), s.TextColor(a.pal.Text3.Alpha(.7)), s.NoShrink(true))
				ui.Text(sign).Style(s.Width(10), s.Font(MonoCode), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(signInk), s.NoShrink(true))
				ui.Spans(spans).Style(s.Grow(1), s.MinWidth(0), s.Font(MonoCode), s.FontSize(11), s.LineHeight(1.5), s.TabSize(4))
			})
		}
	}
}

// splitDiffMinWidth is the narrowest a side-by-side row is allowed to get on a
// phone: each half keeps enough room for a line number, a sign and a few code
// characters, and the diff scrolls sideways instead of squeezing both halves.
const splitDiffMinWidth float32 = 560

func (a *App) taskDiffSplit(hunks []diffHunk, hl *diffHighlighter) {
	for _, h := range hunks {
		hl.resetHunk()
		a.taskDiffHunkHeader(h.header)
		rows := func() {
			for _, row := range splitDiffRows(h) {
				row := row
				style := []s.Attr{s.Width(s.Fill), s.Align(s.Stretch)}
				if a.phone() {
					style = []s.Attr{s.Width(splitDiffMinWidth), s.Align(s.Stretch)}
				}
				ui.Row().Style(style...).Children(func() {
					a.taskDiffSplitCell(row.left, true, hl)
					a.taskDiffSplitCell(row.right, false, hl)
				})
			}
		}
		if a.phone() {
			ui.Box().Style(s.Width(s.Fill), s.Overflow(s.ScrollX)).Children(rows)
		} else {
			rows()
		}
	}
}

func (a *App) taskDiffSplitCell(ln *diffLine, oldSide bool, hl *diffHighlighter) {
	bg := a.pal.Elevated.Alpha(.22)
	sign, signInk := " ", a.pal.Text3
	no := 0
	var spans []ui.Span
	if ln != nil {
		if oldSide {
			no = ln.oldNo
		} else {
			no = ln.newNo
		}
		switch ln.kind {
		case diffAdd:
			bg, sign, signInk = a.pal.Done.Alpha(.12), "+", a.pal.Done
		case diffDel:
			bg, sign, signInk = a.pal.Danger.Alpha(.12), "-", a.pal.Danger
		default:
			bg = s.Transparent
		}
		spans = hl.spans(ln.text, oldSide)
	}
	cell := ui.Row().Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(18), s.Align(s.Start),
		s.Padding(0, Space8), s.Gap(Space4), s.Background(bg),
	)
	if !oldSide {
		cell = cell.Style(s.BorderWidth(0, 0, 0, 1), s.BorderColor(a.pal.Hairline))
	}
	cell.Children(func() {
		noTxt := ""
		if no > 0 {
			noTxt = strconv.Itoa(no)
		}
		ui.Text(noTxt).Style(s.Width(26), s.TextAlign(s.End), s.Font(MonoCode), s.FontSize(10), s.TextColor(a.pal.Text3.Alpha(.7)), s.NoShrink(true))
		ui.Text(sign).Style(s.Width(10), s.Font(MonoCode), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(signInk), s.NoShrink(true))
		if ln != nil {
			ui.Spans(spans).Style(s.Grow(1), s.MinWidth(0), s.Font(MonoCode), s.FontSize(11), s.LineHeight(1.5), s.TabSize(4))
		} else {
			ui.Box().Style(s.Grow(1))
		}
	})
}

func (a *App) taskIconBadge(iconName string, ink s.Color, size float32, label string) ui.Element {
	badge := ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(6), s.Background(ink.Alpha(.15)),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	if label != "" {
		badge = withTip(badge.Label(label), label)
	}
	badge.Children(func() {
		ui.Icon(icon(iconName)).Style(s.Width(size*0.6), s.Height(size*0.6), s.TextColor(ink))
	})
	return badge
}

func (a *App) taskFileBadge(status string) {
	name, key, ink := "file", "other", a.pal.Text2
	switch status {
	case "A":
		name, key, ink = "plus", "A", a.pal.Done
	case "M":
		name, key, ink = "pencil", "M", a.pal.Working
	case "D":
		name, key, ink = "close", "D", a.pal.Danger
	case "R":
		name, key, ink = "arrow-right", "R", a.pal.AccentText
	}
	a.taskIconBadge(name, ink, 20, S("tasks.changes."+key))
}

func (a *App) taskSectionLabel(iconName, label string, count int) {
	ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Icon(icon(iconName)).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Text3), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text3))
		if count > 0 {
			ui.Text(strconv.Itoa(count)).Style(
				s.FontSize(10), s.TextColor(a.pal.Text3), s.Padding(0, Space4),
				s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()), s.NoShrink(true),
			)
		}
	})
}

func (a *App) taskInfoChip(iconName, text string, ink s.Color) {
	row := ui.Row().Style(
		s.Gap(Space4), s.Align(s.Center), s.Padding(0, Space8), s.Radius(RadiusPill),
		s.Background(ink.Alpha(.12)),
	)
	row.Children(func() {
		ui.Icon(icon(iconName)).Style(s.Width(11), s.Height(11), s.TextColor(ink), s.NoShrink(true))
		ui.Text(text).Style(s.FontSize(11), s.TextColor(ink), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
	})
}

func (a *App) taskDeliveryChip(iconName, text string, ink s.Color) {
	row := ui.Row().Style(
		s.Gap(Space4), s.Align(s.Center), s.Padding(0, Space8), s.Radius(RadiusPill),
		s.Background(ink.Alpha(.12)), s.NoShrink(true),
	)
	row.Children(func() {
		if iconName != "" {
			ui.Icon(icon(iconName)).Style(s.Width(11), s.Height(11), s.TextColor(ink), s.NoShrink(true))
		}
		ui.Text(text).Style(s.FontSize(11), s.TextColor(ink), s.NoShrink(true), s.SingleLine(true))
	})
}

func (a *App) taskIntegrationTone(integration string) (string, s.Color) {
	switch integration {
	case "merged":
		return "check", a.pal.Done
	case "unmerged":
		return "branch", a.pal.Working
	case "conflict":
		return "alert", a.pal.Danger
	}
	return "branch", a.pal.Text2
}

func (a *App) taskRunTone(st tasks.RunState) (string, s.Color) {
	switch st {
	case tasks.RunDone:
		return "check", a.pal.Done
	case tasks.RunFailed, tasks.RunInterrupted:
		return "alert", a.pal.Danger
	case tasks.RunRunning, tasks.RunStarting, tasks.RunReview:
		return "agent", a.pal.AccentText
	case tasks.RunCanceled:
		return "close", a.pal.Text3
	}
	return "queue", a.pal.Text2
}
