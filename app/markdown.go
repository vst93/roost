package main

// Markdown, for the transcript (S1, docs/M153-S1.md).
//
// A message is written by a model, and models write Markdown: headings, lists,
// fenced code, tables, links. Until this milestone the transcript showed that
// text verbatim, so a reply opened with "## Summary" and a code block arrived
// wrapped in backticks. This file turns the core subset into the same nodes the
// rest of the transcript uses — no new colors, no new sizes, no new spacing
// steps: everything comes from app/theme.go.
//
// The subset is deliberately small and total: anything it does not recognize
// stays as plain text, character for character. A renderer that drops what it
// does not understand is worse than no renderer at all.

import (
	"strings"

	"github.com/egoist/asuka/fonts"
	"github.com/egoist/asuka/ui"
)

// mdKind is what a block is.
type mdKind int

const (
	mdKParagraph mdKind = iota
	mdKHeading
	mdKCode
	mdKList
	mdKQuote
	mdKTable
	mdKRule
)

// mdItem is one list entry: its marker ("•", "1.", "☐", "☑") and its text.
type mdItem struct {
	marker string
	text   string
}

// mdBlock is one block of a message.
type mdBlock struct {
	kind  mdKind
	level int      // heading level, 1–6
	lang  string   // a fenced block's language tag, if it had one
	text  string   // a paragraph's, heading's, quote's or code block's text
	items []mdItem // a list's entries
	rows  [][]string
}

// markdownNodes renders a message's text as transcript blocks. Plain text is
// one paragraph, so a message with no Markdown in it looks exactly as before.
func markdownNodes(text string) []ui.Node {
	blocks := parseMarkdown(text)
	nodes := make([]ui.Node, 0, len(blocks))
	for _, b := range blocks {
		nodes = append(nodes, b.node())
	}
	return nodes
}

// ── parsing ────────────────────────────────────────────────────────────────

// parseMarkdown splits text into blocks. It never fails: a line it cannot
// classify is paragraph text.
func parseMarkdown(text string) []mdBlock {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var blocks []mdBlock
	var para []string
	flush := func() {
		if len(para) == 0 {
			return
		}
		blocks = append(blocks, mdBlock{kind: mdKParagraph, text: strings.Join(para, "\n")})
		para = nil
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		if fence, lang, ok := mdFence(trimmed); ok {
			flush()
			var body []string
			j := i + 1
			for ; j < len(lines); j++ {
				if strings.HasPrefix(strings.TrimSpace(lines[j]), fence) {
					break
				}
				body = append(body, lines[j])
			}
			blocks = append(blocks, mdBlock{kind: mdKCode, lang: lang, text: strings.Join(body, "\n")})
			i = j
			continue
		}
		if level, rest, ok := mdHeading(trimmed); ok {
			flush()
			blocks = append(blocks, mdBlock{kind: mdKHeading, level: level, text: rest})
			continue
		}
		if mdRule(trimmed) {
			flush()
			blocks = append(blocks, mdBlock{kind: mdKRule})
			continue
		}
		if strings.HasPrefix(trimmed, ">") {
			flush()
			var quote []string
			for ; i < len(lines); i++ {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					i--
					break
				}
				quote = append(quote, strings.TrimSpace(strings.TrimPrefix(t, ">")))
			}
			blocks = append(blocks, mdBlock{kind: mdKQuote, text: strings.Join(quote, "\n")})
			continue
		}
		if mdTableStart(lines, i) {
			flush()
			rows, next := mdTable(lines, i)
			blocks = append(blocks, mdBlock{kind: mdKTable, rows: rows})
			i = next - 1
			continue
		}
		if item, ok := mdListItem(line); ok {
			flush()
			items := []mdItem{item}
			for i+1 < len(lines) {
				next, ok := mdListItem(lines[i+1])
				if !ok {
					break
				}
				items = append(items, next)
				i++
			}
			blocks = append(blocks, mdBlock{kind: mdKList, items: items})
			continue
		}
		para = append(para, trimmed)
	}
	flush()
	return blocks
}

// mdFence reports a fenced code block's opening line: the fence ("```" or
// "~~~") and the language tag after it.
func mdFence(line string) (fence, lang string, ok bool) {
	for _, f := range []string{"```", "~~~"} {
		if strings.HasPrefix(line, f) {
			return f, strings.TrimSpace(strings.TrimPrefix(line, f)), true
		}
	}
	return "", "", false
}

// mdKHeading reports an ATX heading: 1–6 '#' then a space.
func mdHeading(line string) (level int, text string, ok bool) {
	for level < len(line) && level < 6 && line[level] == '#' {
		level++
	}
	if level == 0 {
		return 0, "", false
	}
	rest := line[level:]
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return 0, "", false
	}
	return level, strings.TrimSpace(rest), true
}

// mdKRule reports a horizontal rule: three or more of -, * or _ and nothing
// else.
func mdRule(line string) bool {
	if len(line) < 3 {
		return false
	}
	c := line[0]
	if c != '-' && c != '*' && c != '_' {
		return false
	}
	for i := 0; i < len(line); i++ {
		if line[i] != c {
			return false
		}
	}
	return true
}

// mdListItem reports a list entry: a bullet or an ordered marker, then a
// space. Task boxes are bullets with "[ ]" or "[x]" after the marker.
func mdListItem(line string) (mdItem, bool) {
	s := strings.TrimLeft(line, " \t")
	if len(s) >= 5 && (s[0] == '-' || s[0] == '*' || s[0] == '+') && s[1] == ' ' &&
		s[2] == '[' && s[4] == ']' && (s[3] == ' ' || s[3] == 'x' || s[3] == 'X') {
		mark := "☐"
		if s[3] != ' ' {
			mark = "☑"
		}
		return mdItem{marker: mark, text: strings.TrimSpace(s[5:])}, true
	}
	if len(s) >= 2 && (s[0] == '-' || s[0] == '*' || s[0] == '+') && s[1] == ' ' {
		return mdItem{marker: "•", text: strings.TrimSpace(s[2:])}, true
	}
	j := 0
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j > 0 && j+1 < len(s) && (s[j] == '.' || s[j] == ')') && s[j+1] == ' ' {
		return mdItem{marker: s[:j+1], text: strings.TrimSpace(s[j+2:])}, true
	}
	return mdItem{}, false
}

// mdTableStart reports whether line i opens a table: a row with a pipe and a
// delimiter row under it.
func mdTableStart(lines []string, i int) bool {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") {
		return false
	}
	return mdDelimiterRow(lines[i+1])
}

// mdDelimiterRow reports the "|---|:--:|" line under a table's header.
func mdDelimiterRow(line string) bool {
	s := strings.TrimSpace(line)
	if !strings.Contains(s, "-") {
		return false
	}
	for _, c := range s {
		switch c {
		case '|', '-', ':', ' ', '\t':
		default:
			return false
		}
	}
	return true
}

// mdKTable reads a table from line i: the header, the delimiter (skipped) and
// the body rows. It returns the rows and the index after the table.
func mdTable(lines []string, i int) ([][]string, int) {
	rows := [][]string{mdCells(lines[i])}
	j := i + 2
	for ; j < len(lines); j++ {
		if !strings.Contains(lines[j], "|") || strings.TrimSpace(lines[j]) == "" {
			break
		}
		rows = append(rows, mdCells(lines[j]))
	}
	return rows, j
}

// mdCells splits a table row into its cells.
func mdCells(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	parts := strings.Split(s, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// ── inline spans ───────────────────────────────────────────────────────────

// mdInline turns one run of text into styled spans: **bold**, *italic*,
// `code`, ~~strike~~, [text](url). A marker with no partner stays literal.
func mdInline(text string) ui.Rich {
	var out ui.Rich
	var plain strings.Builder
	flush := func() {
		if plain.Len() > 0 {
			out = append(out, ui.Plain(plain.String()))
			plain.Reset()
		}
	}
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\\' && i+1 < len(text):
			plain.WriteByte(text[i+1])
			i += 2
		case c == '`':
			if j := strings.IndexByte(text[i+1:], '`'); j >= 0 {
				flush()
				out = append(out, ui.Span{Text: text[i+1 : i+1+j], Mono: true, Background: theme.Elevated})
				i += j + 2
			} else {
				plain.WriteByte(c)
				i++
			}
		case strings.HasPrefix(text[i:], "**") || strings.HasPrefix(text[i:], "__"):
			mark := text[i : i+2]
			if j := strings.Index(text[i+2:], mark); j > 0 {
				flush()
				out = append(out, ui.Strong(text[i+2:i+2+j]))
				i += j + 4
			} else {
				plain.WriteString(mark)
				i += 2
			}
		case strings.HasPrefix(text[i:], "~~"):
			if j := strings.Index(text[i+2:], "~~"); j > 0 {
				flush()
				out = append(out, ui.Span{Text: text[i+2 : i+2+j], Strike: true})
				i += j + 4
			} else {
				plain.WriteString("~~")
				i += 2
			}
		case c == '[':
			if close := strings.IndexByte(text[i:], ']'); close > 0 && i+close+1 < len(text) && text[i+close+1] == '(' {
				if end := strings.IndexByte(text[i+close+2:], ')'); end >= 0 {
					flush()
					out = append(out, ui.Span{
						Text:      text[i+1 : i+close],
						Link:      text[i+close+2 : i+close+2+end],
						Underline: true,
					})
					i += close + 3 + end
					continue
				}
			}
			plain.WriteByte(c)
			i++
		case c == '*' || c == '_':
			// "_" inside a word (snake_case) is not emphasis.
			if c == '_' && i > 0 && isWordByte(text[i-1]) {
				plain.WriteByte(c)
				i++
				continue
			}
			if j := strings.IndexByte(text[i+1:], c); j > 0 {
				flush()
				out = append(out, ui.Em(text[i+1:i+1+j]))
				i += j + 2
			} else {
				plain.WriteByte(c)
				i++
			}
		default:
			plain.WriteByte(c)
			i++
		}
	}
	flush()
	if len(out) == 0 {
		out = append(out, ui.Plain(""))
	}
	return out
}

// isWordByte reports a letter, digit or underscore: the characters that make
// an underscore part of a word rather than an emphasis marker.
func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ── rendering ──────────────────────────────────────────────────────────────

// node renders one block with the transcript's existing tokens.
func (b mdBlock) node() ui.Node {
	switch b.kind {
	case mdKHeading:
		return ui.RichText(ui.RichTextProps{
			Text:  ui.Val(mdInline(b.text)),
			Style: ui.Style{Font: mdHeadingFont(b.level), Color: theme.Text, Padding: ui.Edges{Top: space2}},
			Role:  ui.RoleHeader,
		})
	case mdKCode:
		return mdCodeBlock(b.lang, b.text)
	case mdKList:
		rows := make([]ui.Node, 0, len(b.items))
		for _, item := range b.items {
			rows = append(rows, ui.Row(ui.Style{Gap: space2, Align: ui.AlignStart},
				ui.Text(ui.Val(item.marker), ui.Style{Font: fontBody, Color: theme.Text3, MinWidth: ui.Pt(18)}),
				ui.RichText(ui.RichTextProps{
					Text:  ui.Val(mdInline(item.text)),
					Style: ui.Style{Font: fontBody, Color: theme.Text, Grow: 1},
				}),
			))
		}
		return ui.Column(ui.Style{Gap: space1}, rows...)
	case mdKQuote:
		card := cardGlass(theme.Panel, radiusRow)
		return ui.View(ui.ViewProps{Style: ui.Style{
			Background:   card.Background,
			Gradient:     card.Gradient,
			Material:     card.Material,
			CornerRadius: card.CornerRadius,
			BorderWidth:  card.BorderWidth,
			BorderColor:  card.BorderColor,
			Padding:      ui.All(space3),
		}},
			ui.RichText(ui.RichTextProps{
				Text:  ui.Val(mdInline(b.text)),
				Style: ui.Style{Font: fontBody, Color: theme.Text2},
			}),
		)
	case mdKTable:
		card := cardGlass(theme.Panel, radiusRow)
		return ui.View(ui.ViewProps{Style: ui.Style{
			Background:   card.Background,
			Gradient:     card.Gradient,
			Material:     card.Material,
			CornerRadius: card.CornerRadius,
			BorderWidth:  card.BorderWidth,
			BorderColor:  card.BorderColor,
			Padding:      ui.All(space3),
		}},
			ui.Text(ui.Val(mdTableText(b.rows)), ui.Style{Font: fontMono, Color: theme.Text2}),
		)
	case mdKRule:
		return ui.View(ui.ViewProps{Style: ui.Style{
			Height:     ui.Pt(hairlineWidth),
			Background: theme.Hairline,
			Margin:     ui.Edges{Top: space2, Bottom: space2},
		}})
	default:
		return ui.RichText(ui.RichTextProps{
			Text:  ui.Val(mdInline(b.text)),
			Style: ui.Style{Font: fontBody, Color: theme.Text},
		})
	}
}

// mdHeadingFont is the heading scale: one step above body for h1, body for the
// rest, weight doing the rest of the work (§2's type scale has no display
// sizes inside a message).
func mdHeadingFont(level int) fonts.Font {
	switch level {
	case 1:
		return fonts.System(20).Weighted(fonts.Semibold)
	case 2:
		return fonts.System(17).Weighted(fonts.Semibold)
	case 3:
		return fonts.System(15).Weighted(fonts.Bold)
	default:
		return fonts.System(15).Weighted(fonts.Semibold)
	}
}

// mdCodeBlock is a fenced block: the elevated step, radius 12, the language
// tag (or "code") and a Copy button over it, the text in the monospaced face.
// It is the same shape as an unfolded tool block (views.go codeBlock), because
// a code block is a code block wherever it came from.
func mdCodeBlock(lang, text string) ui.Node {
	label := lang
	if label == "" {
		label = "code"
	}
	card := cardGlass(theme.Elevated, radiusCode)
	return ui.View(ui.ViewProps{Style: ui.Style{
		Background:   card.Background,
		Gradient:     card.Gradient,
		Material:     card.Material,
		CornerRadius: card.CornerRadius,
		BorderWidth:  card.BorderWidth,
		BorderColor:  card.BorderColor,
		Padding:      ui.All(space3),
		Gap:          space2,
	}},
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			ui.Text(ui.Val(label), ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 1, Grow: 1}),
			ghostButton(ui.Val(copyLabel), func() { ui.Copy(text) }, nil),
		),
		ui.Scroll(ui.ScrollProps{Style: ui.Style{MaxHeight: ui.Pt(codeMaxHeight)}},
			ui.Text(ui.Val(text), ui.Style{Font: fontMono, Color: theme.Text2}),
		),
	)
}

// mdTableText lays a table out as aligned monospaced lines: the header, a rule
// of "─", then the body. Pipes are syntax, not content, so they are gone.
func mdTableText(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	widths := make([]int, 0, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			if n := len([]rune(cell)); n > widths[i] {
				widths[i] = n
			}
		}
	}
	var b strings.Builder
	for r, row := range rows {
		for i := range widths {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			b.WriteString(cell)
			if i < len(widths)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-len([]rune(cell))+2))
			}
		}
		b.WriteString("\n")
		if r == 0 {
			for i := range widths {
				b.WriteString(strings.Repeat("─", widths[i]))
				if i < len(widths)-1 {
					b.WriteString("  ")
				}
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}
