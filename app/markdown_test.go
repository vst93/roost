package main

// S1: a message's Markdown is rendered, and what it does not understand stays
// as written.
//
// Each test is one construct and its visible text: the assertion is what a
// person reads on screen (the spans' text, the code block's body, the table's
// aligned rows), compared with the source with its markers taken away. The last
// tests are the two ways a renderer can be worse than no renderer: dropping a
// character it did not recognize, and rendering nothing at all.

import (
	"strings"
	"testing"

	"github.com/egoist/asuka/fonts"
	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
)

// visibleBlocks is what the rendered blocks read as: no markers, no syntax.
func visibleBlocks(blocks []mdBlock) string {
	var parts []string
	for _, b := range blocks {
		switch b.kind {
		case mdKCode:
			parts = append(parts, b.text)
		case mdKList:
			for _, it := range b.items {
				parts = append(parts, it.marker+" "+mdInline(it.text).String())
			}
		case mdKTable:
			parts = append(parts, mdTableText(b.rows))
		case mdKRule:
			// a rule has no text
		default:
			parts = append(parts, mdInline(b.text).String())
		}
	}
	return strings.Join(parts, "\n")
}

func TestMarkdownHeading(t *testing.T) {
	blocks := parseMarkdown("## Summary\n\nbody")
	if len(blocks) != 2 || blocks[0].kind != mdKHeading || blocks[0].level != 2 {
		t.Fatalf("blocks = %+v, want a level-2 heading then a paragraph", blocks)
	}
	if got := visibleBlocks(blocks); got != "Summary\nbody" {
		t.Fatalf("visible = %q", got)
	}
}

func TestMarkdownInlineStyles(t *testing.T) {
	rich := mdInline("a **bold** *italic* `code` ~~gone~~")
	if got, want := rich.String(), "a bold italic code gone"; got != want {
		t.Fatalf("visible = %q, want %q", got, want)
	}
	var bold, italic, mono, strike bool
	for _, s := range rich {
		if s.Font.Weight == fonts.Bold {
			bold = true
		}
		if s.Italic {
			italic = true
		}
		if s.Mono {
			mono = true
		}
		if s.Strike {
			strike = true
		}
	}
	if !bold || !italic || !mono || !strike {
		t.Fatalf("styles bold=%v italic=%v mono=%v strike=%v", bold, italic, mono, strike)
	}
}

func TestMarkdownCodeFenceKeepsTheBody(t *testing.T) {
	src := "```go\nfmt.Println(\"## not a heading\")\n```"
	blocks := parseMarkdown(src)
	if len(blocks) != 1 || blocks[0].kind != mdKCode {
		t.Fatalf("blocks = %+v, want one code block", blocks)
	}
	if blocks[0].lang != "go" {
		t.Fatalf("lang = %q, want go", blocks[0].lang)
	}
	if want := "fmt.Println(\"## not a heading\")"; blocks[0].text != want {
		t.Fatalf("body = %q, want %q", blocks[0].text, want)
	}
}

func TestMarkdownLists(t *testing.T) {
	blocks := parseMarkdown("- one\n- two\n\n1. first\n2. second")
	if len(blocks) != 2 {
		t.Fatalf("blocks = %+v, want two lists", blocks)
	}
	if blocks[0].items[0].marker != "•" || blocks[0].items[1].text != "two" {
		t.Fatalf("bullets = %+v", blocks[0].items)
	}
	if blocks[1].items[0].marker != "1." || blocks[1].items[1].marker != "2." {
		t.Fatalf("ordered = %+v", blocks[1].items)
	}
}

func TestMarkdownTaskList(t *testing.T) {
	blocks := parseMarkdown("- [ ] todo\n- [x] done\n- [X] also done")
	if len(blocks) != 1 || len(blocks[0].items) != 3 {
		t.Fatalf("blocks = %+v", blocks)
	}
	got := []string{blocks[0].items[0].marker, blocks[0].items[1].marker, blocks[0].items[2].marker}
	if got[0] != "☐" || got[1] != "☑" || got[2] != "☑" {
		t.Fatalf("markers = %v", got)
	}
	if blocks[0].items[1].text != "done" {
		t.Fatalf("text = %q", blocks[0].items[1].text)
	}
}

func TestMarkdownQuote(t *testing.T) {
	blocks := parseMarkdown("> quoted **line**\n> second")
	if len(blocks) != 1 || blocks[0].kind != mdKQuote {
		t.Fatalf("blocks = %+v", blocks)
	}
	if got := mdInline(blocks[0].text).String(); got != "quoted line\nsecond" {
		t.Fatalf("visible = %q", got)
	}
}

func TestMarkdownLink(t *testing.T) {
	rich := mdInline("see [roost](https://example.test/docs) now")
	if got, want := rich.String(), "see roost now"; got != want {
		t.Fatalf("visible = %q, want %q", got, want)
	}
	var link string
	for _, s := range rich {
		if s.Text == "roost" {
			link = s.Link
			if !s.Underline {
				t.Fatalf("a link must be underlined")
			}
		}
	}
	if link != "https://example.test/docs" {
		t.Fatalf("link = %q", link)
	}
}

func TestMarkdownTable(t *testing.T) {
	blocks := parseMarkdown("| name | value |\n|:-----|------:|\n| a | 1 |\n| bb | 22 |")
	if len(blocks) != 1 || blocks[0].kind != mdKTable {
		t.Fatalf("blocks = %+v", blocks)
	}
	text := mdTableText(blocks[0].rows)
	if strings.Contains(text, "|") || strings.Contains(text, ":--") {
		t.Fatalf("table still carries its syntax:\n%s", text)
	}
	for _, want := range []string{"name", "value", "a", "1", "bb", "22", "─"} {
		if !strings.Contains(text, want) {
			t.Fatalf("table lost %q:\n%s", want, text)
		}
	}
}

// TestMarkdownFallbackKeepsUnknownText is the rule that matters most: text the
// parser does not understand is still text. A footnote, an HTML comment and a
// bare pipe all survive character for character.
func TestMarkdownFallbackKeepsUnknownText(t *testing.T) {
	src := "see [^1] and <!-- hidden --> and a | b\n\n[^1]: the note"
	blocks := parseMarkdown(src)
	if got, want := visibleBlocks(blocks), strings.ReplaceAll(src, "\n\n", "\n"); got != want {
		t.Fatalf("visible = %q, want the source unchanged %q", got, want)
	}
}

// TestMarkdownPlainTextIsOneParagraph is the no-regression case: a message
// with no Markdown reads as it always did.
func TestMarkdownPlainTextIsOneParagraph(t *testing.T) {
	src := "Refactored the probe; it now stops the server.\nSecond line stays."
	blocks := parseMarkdown(src)
	if len(blocks) != 1 || blocks[0].kind != mdKParagraph {
		t.Fatalf("blocks = %+v", blocks)
	}
	if got := visibleBlocks(blocks); got != src {
		t.Fatalf("visible = %q, want %q", got, src)
	}
}

// TestMarkdownSnakeCaseIsNotItalic guards the '_' rule from eating identifiers.
func TestMarkdownSnakeCaseIsNotItalic(t *testing.T) {
	rich := mdInline("call snake_case_name here")
	if got, want := rich.String(), "call snake_case_name here"; got != want {
		t.Fatalf("visible = %q, want %q", got, want)
	}
	for _, s := range rich {
		if s.Italic {
			t.Fatalf("snake_case turned italic: %+v", s)
		}
	}
}

// TestMarkdownMixedDocumentDoesNotBreak is the long, mixed case: every
// construct in one message, and the visible text still holds every word.
func TestMarkdownMixedDocumentDoesNotBreak(t *testing.T) {
	src := "# Title\n\nIntro with **bold**, *italic*, `code`, [link](https://x.test) and ~~old~~.\n\n" +
		"## Steps\n\n1. first\n2. second\n\n- [x] done\n- [ ] todo\n\n" +
		"> a quote\n\n```sh\ngo test ./...\n```\n\n| k | v |\n|---|---|\n| a | 1 |\n\n---\n\nEnd."
	blocks := parseMarkdown(src)
	got := visibleBlocks(blocks)
	for _, want := range []string{"Title", "bold", "italic", "code", "link", "old", "Steps",
		"first", "second", "done", "todo", "a quote", "go test ./...", "End."} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q in:\n%s", want, got)
		}
	}
	for _, bad := range []string{"**", "##", "```", "~~", "]("} {
		if strings.Contains(got, bad) {
			t.Fatalf("visible text still carries %q:\n%s", bad, got)
		}
	}
}

// TestAppRendersMarkdownInTheTranscript is the window-level check: the app
// mounts a transcript row holding Markdown and the screen shows the words, not
// the markers.
func TestAppRendersMarkdownInTheTranscript(t *testing.T) {
	const text = "## Summary\n\n- **one** thing\n- `two` things\n\n```go\nfmt.Println(1)\n```"
	a := uitest.Mount(t, func() ui.Node {
		return ui.Column(ui.Style{Width: ui.Pt(600)}, markdownNodes(text)...)
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("Summary")
	a.Expect("one thing", "two things", "fmt.Println(1)")
	for _, v := range a.All(ops.KindText) {
		s := v.String(ops.PropTextText)
		if strings.Contains(s, "##") || strings.Contains(s, "**") || strings.Contains(s, "```") {
			t.Fatalf("the screen still shows syntax: %q", s)
		}
	}
}
