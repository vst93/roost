package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// taskTimelinePreviewHeight is how tall a collapsed timeline body may be
// before it folds to a preview. A preview is a glance at the entry, not a
// transcript: roughly seven lines of the timeline's smaller Markdown.
const taskTimelinePreviewHeight float32 = 144

// taskTimelinePlainHeight is the same budget for a state event's plain
// sentence, which is set smaller than Markdown prose.
const taskTimelinePlainHeight float32 = 96

// taskTimelineTextWidth is the width markdown or plain text gets in a
// timeline body: the detail drawer's width less its gutters, the rail, and
// the bubble's horizontal padding. An expanded run adds its own card padding.
func (a *App) taskTimelineTextWidth(inRun bool) float32 {
	w := a.windowWidth()
	if !a.phone() {
		w = a.tasksDrawerWidth()
	}
	if w <= 0 {
		w = 480
	}
	// The detail panel's left and right gutter (16 each), the rail and its
	// gap (14 + 8), and the bubble's horizontal padding (12 each).
	w -= 32 + 22 + 24
	if inRun {
		w -= 24
	}
	if w < 140 {
		w = 140
	}
	return w
}

// taskTimelinePreview returns the source to draw and whether it was folded.
// A body is folded by its rendered height rather than by its character count,
// so a short formula and a long code block each get the room they need.
func (a *App) taskTimelinePreview(kind, body string, width float32, markdownBody bool) (string, bool) {
	if body == "" {
		return body, false
	}
	if markdownBody {
		th := a.timelineTheme
		if th == nil {
			return body, false
		}
		preserve := kind != "task.agent.reply"
		if taskMarkdownHeight(body, width, th, preserve) <= taskTimelinePreviewHeight {
			return body, false
		}
		preview := taskTruncatedMarkdown(body, width, th, taskTimelinePreviewHeight, preserve)
		if preview == "" {
			preview = "…"
		}
		return preview, true
	}
	style := s.Of(s.FontSize(12), s.LineHeight(1.45))
	if taskTextHeight(body, style, width) <= taskTimelinePlainHeight {
		return body, false
	}
	return taskPartialText(body, style, width, taskTimelinePlainHeight), true
}

func taskBodyStyle(th *markdown.Theme) s.Attr {
	return s.Of(s.FontSize(th.FontSize), s.LineHeight(th.LineHeight), s.Font(th.Font))
}

func taskTextHeight(text string, st s.Attr, width float32) float32 {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	l := ui.ShapeText(text, st, width)
	if l == nil {
		return 0
	}
	return l.Height
}

func taskHeadingStyle(th *markdown.Theme, level int) (s.Attr, markdown.HeadingStyle) {
	level = min(max(level, 1), 6)
	h := th.Headings[level-1]
	return s.Of(s.FontSize(th.FontSize*h.Size), s.LineHeight(th.LineHeight), s.FontWeight(h.Weight)), h
}

// taskMarkdownHeight estimates a Markdown document's laid-out height using
// the same text shaper the window uses, block by block. It follows headings,
// code, tables, quotes and lists closely enough to decide whether a preview
// has to fold without laying the real view out twice.
func taskMarkdownHeight(src string, width float32, th *markdown.Theme, preserve bool) float32 {
	if strings.TrimSpace(src) == "" {
		return 0
	}
	d := parser.Parse(src)
	if d.Len() <= 1 {
		return 0
	}
	return taskBlocksHeight(d, 0, width, th, true, preserve)
}

func taskBlocksHeight(d *parser.Document, parent int, width float32, th *markdown.Theme, top, preserve bool) float32 {
	var total float32
	seen := 0
	for i := range d.Children(parent) {
		b := d.Block(i)
		if b.Kind == parser.FootnoteDefinition || b.Kind == parser.Frontmatter {
			continue
		}
		h := taskBlockHeight(d, i, width, th, preserve)
		if h <= 0 {
			continue
		}
		if seen > 0 {
			if top {
				total += th.FontSize * th.BlockSpacing
			} else {
				total += th.FontSize * th.ItemSpacing
			}
		}
		total += h
		seen++
	}
	return total
}

func taskBlockText(d *parser.Document, i int, b *parser.Block, preserve bool) string {
	if preserve {
		return strings.TrimSpace(d.Source()[b.Start:b.End])
	}
	return strings.TrimSpace(parser.PlainText(d.Inlines(i)))
}

func taskBlockHeight(d *parser.Document, i int, width float32, th *markdown.Theme, preserve bool) float32 {
	b := d.Block(i)
	switch b.Kind {
	case parser.Paragraph:
		return taskTextHeight(taskBlockText(d, i, b, preserve), taskBodyStyle(th), width)
	case parser.Heading:
		st, h := taskHeadingStyle(th, b.Level)
		height := taskTextHeight(taskBlockText(d, i, b, preserve), st, width)
		if h.Rule {
			height += 1 + th.FontSize*0.3
		}
		height += (h.Top + h.Bottom) * th.FontSize * 0.5
		return height
	case parser.CodeBlock:
		lines := max(1, d.LineCount(i))
		codeSize := th.FontSize * th.CodeSize
		lineH := codeSize * th.CodeLineHeight
		// The code block's own header is about 24 DIPs high, with the
		// theme's padding above and below the code.
		return float32(lines)*lineH + 24 + 2*th.FontSize*th.CodeBlockPadding
	case parser.Quote:
		innerW := max(width-6*th.FontSize*0.5, 80)
		return taskBlocksHeight(d, i, innerW, th, false, preserve)
	case parser.List:
		innerW := max(width-th.FontSize*th.ListIndent, 80)
		return taskBlocksHeight(d, i, innerW, th, false, preserve)
	case parser.Item:
		return taskBlocksHeight(d, i, width, th, false, preserve)
	case parser.Table:
		cols := max(1, len(b.Align))
		cellW := max((width-float32(cols-1))/float32(cols)-2*th.FontSize*th.TableCellPadding[0], 40)
		var total float32
		rows := 0
		for j := range d.Children(i) {
			if d.Block(j).Kind != parser.TableRow {
				continue
			}
			rowH := float32(0)
			for k := range d.Children(j) {
				if d.Block(k).Kind != parser.TableCell {
					continue
				}
				text := strings.TrimSpace(parser.PlainText(d.Inlines(k)))
				rowH = max(rowH, taskTextHeight(text, taskBodyStyle(th), cellW))
			}
			if rowH == 0 {
				rowH = th.FontSize * th.LineHeight
			}
			total += rowH + 2*th.FontSize*th.TableCellPadding[1]
			rows++
		}
		if rows == 0 {
			return 2 * th.FontSize * th.LineHeight
		}
		return total
	case parser.HTMLBlock, parser.MathBlock:
		lines := max(1, d.LineCount(i))
		return float32(lines) * th.FontSize * th.CodeSize * th.CodeLineHeight
	case parser.ThematicBreak:
		return th.FontSize * th.LineHeight
	}
	return taskTextHeight(taskBlockText(d, i, b, preserve), taskBodyStyle(th), width)
}

// taskTruncatedMarkdown folds src at maxH: it keeps whole top-level blocks
// that fit and cuts the first block that does not, ending the excerpt with an
// ellipsis. Keeping whole blocks avoids leaving a list or a fence half open.
func taskTruncatedMarkdown(src string, width float32, th *markdown.Theme, maxH float32, preserve bool) string {
	d := parser.Parse(src)
	if d.Len() <= 1 {
		return ""
	}
	var out strings.Builder
	var used float32
	added := 0
	for i := range d.Children(0) {
		b := d.Block(i)
		if b.Kind == parser.FootnoteDefinition || b.Kind == parser.Frontmatter {
			continue
		}
		h := taskBlockHeight(d, i, width, th, preserve)
		if h <= 0 {
			continue
		}
		gap := float32(0)
		if added > 0 {
			gap = th.FontSize * th.BlockSpacing
		}
		raw := strings.TrimRight(d.Source()[b.Start:b.End], "\n")
		if used+gap+h <= maxH {
			if added > 0 {
				out.WriteString("\n\n")
			}
			out.WriteString(raw)
			used += gap + h
			added++
			continue
		}
		remaining := maxH - used - gap
		if added > 0 && remaining < th.FontSize*th.LineHeight*0.8 {
			break
		}
		var part string
		switch b.Kind {
		case parser.Paragraph:
			part = taskPartialText(taskBlockText(d, i, b, preserve), taskBodyStyle(th), width, remaining)
		case parser.Heading:
			st, _ := taskHeadingStyle(th, b.Level)
			part = taskPartialText(taskBlockText(d, i, b, preserve), st, width, remaining)
		case parser.CodeBlock:
			part = taskPartialCode(raw, width, th, remaining, preserve)
		default:
			part = taskPartialText(raw, taskBodyStyle(th), width, remaining)
		}
		if part != "" {
			if added > 0 {
				out.WriteString("\n\n")
			}
			out.WriteString(part)
		}
		break
	}
	res := strings.TrimSpace(out.String())
	if res == "" {
		// A block smaller than one line still gets a visible preview.
		raw := strings.TrimSpace(src)
		res = taskPartialText(raw, taskBodyStyle(th), width, maxH)
	}
	if res != "" && !strings.HasSuffix(res, "…") {
		res += "…"
	}
	return res
}

func taskPartialText(raw string, st s.Attr, width, maxH float32) string {
	runes := []rune(strings.TrimRight(raw, "\r\n"))
	if len(runes) == 0 {
		return ""
	}
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimRight(string(runes[:mid]), " \t\r\n")
		if cand == "" || taskTextHeight(cand+"…", st, width) <= maxH {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		lo = min(len(runes), 8)
	}
	// Prefer ending an English excerpt between words rather than in the
	// middle of one.
	if lo < len(runes) && asciiWordRune(runes[lo-1]) && asciiWordRune(runes[lo]) {
		if k := lo; k > 0 {
			for k > 0 && asciiWordRune(runes[k-1]) {
				k--
			}
			if k > 0 && lo-k <= 24 {
				lo = k
			}
		}
	}
	part := strings.TrimRight(string(runes[:lo]), " \t\r\n")
	if part == "" {
		return "…"
	}
	return part + "…"
}

func taskPartialCode(raw string, width float32, th *markdown.Theme, maxH float32, preserve bool) string {
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if len(lines) == 0 {
		return ""
	}
	fenced := strings.HasPrefix(strings.TrimSpace(lines[0]), "```") || strings.HasPrefix(strings.TrimSpace(lines[0]), "~~~")
	opener, closer := "", ""
	start, end := 0, len(lines)
	if fenced {
		opener = lines[0]
		start = 1
		closer = opener[:3]
		if len(lines) > 1 && strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), closer) {
			end = len(lines) - 1
		}
	}
	codeSize := th.FontSize * th.CodeSize
	lineH := codeSize * th.CodeLineHeight
	budget := maxH - (24 + 2*th.FontSize*th.CodeBlockPadding)
	fit := int(budget / max(lineH, 1))
	fit = max(1, fit-1) // leave a line for the ellipsis
	fit = min(fit, max(1, end-start))
	body := lines[start:min(start+fit, end)]
	var out []string
	if fenced {
		out = append(out, opener)
	}
	out = append(out, body...)
	out = append(out, "…")
	if fenced {
		out = append(out, closer)
	}
	res := strings.Join(out, "\n")
	if taskMarkdownHeight(res, width, th, preserve) <= maxH || !fenced {
		return res
	}
	// Fall back to a shorter code excerpt if the estimate ran over.
	for n := len(body) - 1; n >= 1; n-- {
		try := append([]string{opener}, body[:n]...)
		try = append(try, "…", closer)
		if taskMarkdownHeight(strings.Join(try, "\n"), width, th, preserve) <= maxH {
			return strings.Join(try, "\n")
		}
	}
	return "…"
}

func asciiWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
}
