package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// markdownPlainText renders Markdown source as the text a reader sees, for
// copying a reply as plain text: formatting markers are gone, code is its
// content, lists keep their markers and tables keep their cells apart.
func markdownPlainText(source string) string {
	if strings.TrimSpace(source) == "" {
		return ""
	}
	doc := parser.Parse(source)
	out := renderMarkdownBlocks(doc, 0, "")
	return strings.TrimRight(out, "\n")
}

func renderMarkdownBlocks(doc *parser.Document, parent int, indent string) string {
	var parts []string
	for i := range doc.Children(parent) {
		if text := renderMarkdownBlock(doc, i, indent); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func renderMarkdownBlock(doc *parser.Document, i int, indent string) string {
	b := doc.Block(i)
	switch b.Kind {
	case parser.Paragraph, parser.Heading:
		text := strings.TrimSpace(parser.PlainText(doc.Inlines(i)))
		if text == "" {
			return ""
		}
		return prefixMarkdownLines(text, indent)
	case parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
		return prefixMarkdownLines(strings.TrimRight(doc.Lines(i), "\n"), indent)
	case parser.ThematicBreak, parser.Frontmatter:
		return ""
	case parser.Quote:
		inner := renderMarkdownBlocks(doc, i, indent)
		if b.Alert != parser.NoAlert {
			title := b.Alert.String()
			if inner == "" {
				return indent + title
			}
			return indent + title + ": " + strings.TrimPrefix(inner, indent)
		}
		return inner
	case parser.List:
		return renderMarkdownList(doc, i, indent)
	case parser.Item:
		return renderMarkdownBlocks(doc, i, indent)
	case parser.Table:
		return renderMarkdownTable(doc, i, indent)
	case parser.TableRow:
		return renderMarkdownTableRow(doc, i, indent)
	case parser.TableCell:
		return strings.TrimSpace(parser.PlainText(doc.Inlines(i)))
	case parser.FootnoteDefinition:
		inner := renderMarkdownBlocks(doc, i, "")
		if inner == "" {
			return ""
		}
		return prefixMarkdownLines("["+b.Label()+"]: "+inner, indent)
	}
	return strings.TrimSpace(parser.PlainText(doc.Inlines(i)))
}

func renderMarkdownList(doc *parser.Document, i int, indent string) string {
	b := doc.Block(i)
	var items []string
	number := b.Number
	if number == 0 {
		number = 1
	}
	for j := range doc.Children(i) {
		item := doc.Block(j)
		marker := "- "
		switch {
		case b.Ordered:
			marker = fmt.Sprintf("%d. ", number)
			number++
		case item.Task == parser.Checked:
			marker = "- [x] "
		case item.Task == parser.Unchecked:
			marker = "- [ ] "
		}
		inner := renderMarkdownBlocks(doc, j, "")
		pad := indent + strings.Repeat(" ", len(marker))
		if inner == "" {
			items = append(items, indent+strings.TrimRight(marker, " "))
			continue
		}
		lines := strings.Split(inner, "\n")
		for k := range lines {
			if k == 0 {
				lines[k] = indent + marker + lines[k]
			} else if lines[k] != "" {
				lines[k] = pad + lines[k]
			}
		}
		items = append(items, strings.Join(lines, "\n"))
	}
	return strings.Join(items, "\n")
}

func renderMarkdownTable(doc *parser.Document, i int, indent string) string {
	var rows []string
	for j := range doc.Children(i) {
		if b := doc.Block(j); b.Kind == parser.TableRow {
			rows = append(rows, renderMarkdownTableRow(doc, j, indent))
		}
	}
	return strings.Join(rows, "\n")
}

func renderMarkdownTableRow(doc *parser.Document, i int, indent string) string {
	var cells []string
	for j := range doc.Children(i) {
		if b := doc.Block(j); b.Kind == parser.TableCell {
			cells = append(cells, strings.TrimSpace(parser.PlainText(doc.Inlines(j))))
		}
	}
	if len(cells) == 0 {
		return ""
	}
	return indent + strings.Join(cells, " | ")
}

func prefixMarkdownLines(text, indent string) string {
	if indent == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		if lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}
