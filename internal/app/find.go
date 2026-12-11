package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/vst93/roost/internal/core"
	"html"
	"sort"
	"strings"
	"time"
)

func (a *App) openFind() {
	if !a.hasSel.Get() || a.termOpen.Get() {
		return
	}
	a.searching.Set(true)
	a.reindexFind()
	a.refresh()
}
func (a *App) closeFind() {
	// Closing the search starts the next one from the default options.
	a.findOptions = newFindOptions()
	a.closeFindQuiet()
}

// closeFindQuiet closes the bar without resetting its options: an outside
// press that hands the bar over to another window keeps the choices the
// person had made.
func (a *App) closeFindQuiet() {
	a.findTarget = nil
	a.findNotice = ""
	a.searching.Set(false)
	a.query.Set("")
	a.findMatches = nil
	a.findID = ""
	a.findIndex = -1
	a.findMarkdownCache = nil
	a.refresh()
}
func (a *App) reindexFind() {
	a.findMatches = nil
	a.findIndex = -1
	q := strings.TrimSpace(a.query.Peek())
	if !a.findOptions.matchCase.Peek() {
		q = strings.ToLower(q)
	}
	if q == "" {
		a.findID = ""
		return
	}
	present := false
	for i, e := range // Closing never scrolls or resumes following over a historical match.
	// Count matching history entries, not raw occurrences inside Markdown. Snapshot
	// refreshes preserve the selected event by ID, but never navigate implicitly.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): textInput no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// findSpans turns a plain transcript string into runs with the active query
	// marked in yellow. Matching is literal and follows the same case rule as the
	// result index, so the visible treatment never disagrees with the counter.
	// highlightMarkdown preserves Markdown formatting while marking literal text
	// matches. It only edits parsed text nodes, so code fences and inline code stay
	// intact. Results are memoized by event while the find surface is open.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// The search layer owns the space below the header. It is modal for
	// pointer routing, but has no scrim: the transcript remains visible
	// underneath while the panel floats above it.
	// TODO(mygo 1.0): .Top(a.headerReserve(bar)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MaxHeight(min(h-a.headerReserve(bar)-Space16, h*.72)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// A result navigation is consumed once, after the first complete history read.
	// Ordinary refreshes reindex matches but never repeat a search-result jump.
	a.transcript.Get() {
		if e.ID == a.findID {
			present = true
		}
		if a.findOptions.matches(e, q) {
			if e.ID == a.findID {
				a.findIndex = len(a.findMatches)
			}
			a.findMatches = append(a.findMatches, i)
		}
	}
	if !present {
		a.findID = ""
		if a.findNotice == "search.exactResult" {
			a.findNotice = ""
		}
	}
	if len(a.findMatches) > 0 && a.findNotice == "search.resultMissing" {
		a.findNotice = ""
	}
}
func (a *App) jumpToMatch() {
	a.stepFind(1)
}
func (a *App) stepFind(direction int) {
	a.findTarget = nil
	a.findNotice = ""
	n := len(a.findMatches)
	if n == 0 {
		return
	}
	if a.findIndex < 0 {
		a.findIndex = 0
		if direction < 0 {
			a.findIndex = n - 1
		}
	} else {
		a.findIndex = (a.findIndex + direction + n) % n
	}
	a.locateHistoryRow(a.findMatches[a.findIndex])
}
func (a *App) locateHistoryRow(i int) {
	e := a.transcript.Get()[i]
	a.findID = e.ID
	a.findPulseUntil = time.Now().Add(900 * time.Millisecond)
	if e.Kind == core.EventTool || e.Kind == core.EventThinking {
		if a.folded == nil {
			a.folded = map[string]bool{}
		}
		a.folded[e.ID] = true
	}
	a.following.Set(false)
	a.turnJump = turnJumpState{}
	a.turnGlide = turnGlide{}
	if a.list != nil {
		a.list.ScrollTo(i, s.Start)
	}
	a.refresh()
}
func (a *App) searchBar() ui.Element {
	c := ui.Current()
	w, _ := windowSize(c)
	if wide() {
		w -= a.sidebarWidth
	}
	width := min(float32(460), max(0, w-2*Space16))
	height := float32(120)
	if a.phone() {
		height = 156
	}
	if _, h := windowSize(c); h > 0 {
		height = min(height, max(80, h-a.headerReserve(c.TitleBar().Peek())-Space24))
	}
	panel := ui.Column().Style(s.Width(width), s.Height(height), s.AlignSelf(s.End), s.Padding(Space12), s.Gap(Space8), s.Radius(RadiusPanel)).Material(a.pal.chrome())
	panel.Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusCard), s.Padding(Space4, Space8)).Material(a.pal.controlGlass()).Children(func() {
			in := a.textInput(a.query)
			in.Placeholder(S("search.placeholder"))
			in.Element = in.Element.Style(s.Grow(1))
			in.Label(S("search.label")).AutoFocus()
			ui.Watch(func() string {
				return a.query.Get()
			}, func(v, _ string) {
				a.findTarget = nil
				a.findNotice = ""
				a.findID = ""
				a.reindexFind()
			})
			in.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closeFind()
					return true
				case ui.KeyEnter:
					if a.query.Get() != k.Text() {
						a.query.Set(k.Text())
						a.findID = ""
						a.reindexFind()
					}
					direction := 1
					if k.Mods&ui.Shift != 0 {
						direction = -1
					}
					a.stepFind(direction)
					return true
				}
				return false
			})
			// The count follows the query and the match index, both of which
			// change as the person types and steps: a binding, not a read at
			// the bar's first frame.
			n := len(a.findMatches)
			ui.Text(func() string {
				a.query.Get()
				count := len(a.findMatches)
				if strings.TrimSpace(a.query.Peek()) == "" {
					return ""
				}
				label := S("search.none")
				if count > 0 {
					label = fmt.Sprintf(S("search.messages"), count)
				}
				if a.findIndex >= 0 {
					label = fmt.Sprintf(S("search.count"), a.findIndex+1, count)
				}
				if a.findTarget != nil {
					label = S("search.locating")
				}
				return label
			}).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			iconSquare("arrow-up", S("search.previous"), a.tapSize(28)).Disabled(n == 0).OnClick(func() {
				a.stepFind(-1)
			})
			iconSquare("arrow-down", S("search.next"), a.tapSize(28)).Disabled(n == 0).OnClick(func() {
				a.stepFind(1)
			})
			iconSquare("close", S("action.dismiss"), a.tapSize(28)).OnClick(func() {
				a.closeFind()
			})
		})
		a.findOptionsView()
		if a.findNotice != "" {
			ui.Text(S(a.findNotice)).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
		}
	})
	return panel
}

type findMarkdownCacheEntry struct {
	source    string
	query     string
	matchCase bool
	marked    string
}

func (a *App) highlightMarkdown(id, source string) string {
	query := strings.TrimSpace(a.query.Peek())
	if !a.searching.Peek() || query == "" || source == "" {
		return source
	}
	if a.findMarkdownCache == nil {
		a.findMarkdownCache = make(map[string]findMarkdownCacheEntry)
	}
	if cached, ok := a.findMarkdownCache[id]; ok && cached.source == source && cached.query == query && cached.matchCase == a.findOptions.matchCase.Peek() {
		return cached.marked
	}
	marked := markMarkdownText(source, query, a.findOptions.matchCase.Peek())
	a.findMarkdownCache[id] = findMarkdownCacheEntry{source: source, query: query, matchCase: a.findOptions.matchCase.Peek(), marked: marked}
	return marked
}

type markdownMatch struct{ start, end int }

func markMarkdownText(source, query string, matchCase bool) string {
	needle := []rune(strings.TrimSpace(query))
	if len(needle) == 0 {
		return source
	}
	needleText := string(needle)
	if !matchCase {
		needleText = strings.ToLower(needleText)
		needle = []rune(needleText)
	}
	doc := parser.New(parser.Default)
	doc.Set(source)
	var matches []markdownMatch
	seen := make(map[markdownMatch]struct{})
	for block := 1; block < doc.Len(); block++ {
		b := doc.Block(block)
		if b.Kind == parser.CodeBlock || b.Kind == parser.HTMLBlock || b.Kind == parser.MathBlock || b.Kind == parser.Frontmatter {
			continue
		}
		for _, in := range doc.Inlines(block) {
			if in.Kind != parser.Text || in.Start < 0 || in.End > len(source) || in.Start >= in.End || source[in.Start:in.End] != in.Text {
				continue
			}
			haystack := []rune(in.Text)
			folded := haystack
			if !matchCase {
				folded = []rune(strings.ToLower(in.Text))
			}
			byteOffsets := make([]int, 0, len(haystack)+1)
			for offset := range in.Text {
				byteOffsets = append(byteOffsets, offset)
			}
			byteOffsets = append(byteOffsets, len(in.Text))
			for at := 0; at+len(needle) <= len(folded); {
				found := true
				for j, r := range needle {
					if folded[at+j] != r {
						found = false
						break
					}
				}
				if !found {
					at++
					continue
				}
				m := markdownMatch{in.Start + byteOffsets[at], in.Start + byteOffsets[at+len(needle)]}
				if _, exists := seen[m]; !exists {
					seen[m] = struct{}{}
					matches = append(matches, m)
				}
				at += len(needle)
			}
		}
	}
	if len(matches) == 0 {
		return source
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].start < matches[j].start
	})
	var out strings.Builder
	out.Grow(len(source) + len(matches)*13)
	last := 0
	for _, m := range matches {
		if m.start < last {
			continue
		}
		out.WriteString(source[last:m.start])
		out.WriteString("<mark>")
		out.WriteString(html.EscapeString(source[m.start:m.end]))
		out.WriteString("</mark>")
		last = m.end
	}
	out.WriteString(source[last:])
	return out.String()
}

// highlightPad is the room a search highlight gives its glyphs on each side:
// half a spacing unit, which hugs the run without touching the letters beside
// it.
const highlightPad float32 = 2

func (a *App) findSpans(text string) []ui.Span {
	q := strings.TrimSpace(a.query.Peek())
	if !a.searching.Peek() || q == "" || text == "" {
		return nil
	}
	needle, haystack := []rune(q), []rune(text)
	folded := haystack
	if !a.findOptions.matchCase.Peek() {
		needle = []rune(strings.ToLower(q))
		folded = []rune(strings.ToLower(text))
	}
	if len(needle) == 0 {
		return nil
	}
	var spans []ui.Span
	matched := func(at int) bool {
		if at+len(needle) > len(folded) {
			return false
		}
		for i, r := range needle {
			if folded[at+i] != r {
				return false
			}
		}
		return true
	}
	for start := 0; start < len(haystack); {
		at := start
		for at < len(folded) && !matched(at) {
			at++
		}
		if at >= len(folded) {
			spans = append(spans, ui.Span{Text: string(haystack[start:])})
			break
		}
		if at > start {
			spans = append(spans, ui.Span{Text: string(haystack[start:at])})
		}
		spans = append(spans, ui.Span{Text: string(haystack[at : at+len(needle)]), Style: s.Of(s.TextColor(s.Hex("#1c1c1e")), s.Background(s.Hex("#ffd60a")), s.Radius(3), s.Padding(0, highlightPad))})
		start = at + len(needle)
	}
	return spans
}
func (a *App) searchRichText(text string, size float32, color s.Color) bool {
	spans := a.findSpans(text)
	if len(spans) == 0 {
		return false
	}
	ui.Spans(spans).Style(s.FontSize(size), s.TextColor(color)).Selectable()
	return true
}
func (a *App) findRowTint(id string) s.Color {
	c := ui.Current()
	if !a.searching.Peek() || a.findID != id {
		return s.Transparent
	}
	alpha := float32(.18)
	if !ui.Untrack(c.Preferences).ReduceMotion && !a.findPulseUntil.IsZero() {
		remaining := time.Until(a.findPulseUntil)
		if remaining > 0 {
			alpha += .22 * float32(remaining) / float32(900*time.Millisecond)
		}
	}
	return s.RGBA(255, 214, 10, alpha)
}
func (a *App) searchOverlay(bar ui.TitleBar) {
	c := ui.Current()
	_, h := windowSize(c)
	ui.Overlay(func() {
		left := float32(0)
		if wide() {
			left = a.sidebarWidth
		}
		back := ui.Box().Style(s.Position(s.Absolute), s.Left(left), s.Right(0), s.Top(a.headerReserve(bar)), s.Bottom(0)).Modal()
		var panel ui.Element
		back.Children(func() {
			ui.Column().Style(s.Position(s.Absolute), s.Top(Space8), s.Left(Space16), s.Right(Space16), s.Align(s.End), s.MaxHeight(min(h-a.headerReserve(bar)-Space16, h*.72))).Children(func() {
				panel = a.searchBar()
			})
		})
		panel.OnPressOutside(func() {
			a.closeFindQuiet()
		})
		back.OverlayShortcut(0, ui.KeyEscape, func() {
			a.closeFind()
		})
	})
}

type resultFind struct {
	key   core.SessionKey
	query string
	event string
}

func (a *App) beginResultFind(k core.SessionKey, query, event string) {
	a.closeFindQuiet()
	a.searching.Set(true)
	a.query.Set(query)
	a.findTarget = &resultFind{key: k, query: query, event: event}
	a.reindexFind()
	if !a.loading.Get() {
		if a.loadErr.Get() != nil && len(a.transcript.Get()) == 0 {
			a.findTarget = nil
			a.findNotice = "search.historyFailed"
		} else {
			a.finishResultFind()
		}
	}
	a.refresh()
}
func (a *App) finishResultFind() {
	t := a.findTarget
	if t == nil {
		return
	}
	a.findTarget = nil
	if !a.searching.Get() || !a.hasSel.Get() || a.selected.Get() != t.key || a.query.Get() != t.query {
		return
	}
	if t.event != "" {
		for i, e := range a.transcript.Get() {
			if e.ID == t.event {
				a.locateHistoryRow(i)
				a.reindexFind()
				if a.findIndex < 0 {
					a.findNotice = "search.exactResult"
				}
				return
			}
		}
	}
	if len(a.findMatches) > 0 {
		a.findIndex = 0
		a.locateHistoryRow(a.findMatches[0])
		if t.event != "" {
			a.findNotice = "search.resultFallback"
		}
		return
	}
	a.findNotice = "search.resultMissing"
}
