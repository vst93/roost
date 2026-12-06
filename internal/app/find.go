package app

import (
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/vst93/roost/internal/core"
)

func (a *App) openFind() {
	if !a.hasSel || a.termOpen {
		return
	}
	a.searching = true
	a.reindexFind()
	a.refresh()
}

func (a *App) closeFind() {
	a.findTarget = nil
	a.findNotice = ""
	a.searching = false
	a.query = ""
	a.findMatches = nil
	a.findID = ""
	a.findIndex = -1
	a.findOptions = findOptions{}
	a.findMarkdownCache = nil
	// Closing never scrolls or resumes following over a historical match.
	a.refresh()
}

// Count matching history entries, not raw occurrences inside Markdown. Snapshot
// refreshes preserve the selected event by ID, but never navigate implicitly.
func (a *App) reindexFind() {
	a.findMatches = nil
	a.findIndex = -1
	q := strings.TrimSpace(a.query)
	if !a.findOptions.matchCase {
		q = strings.ToLower(q)
	}
	if q == "" {
		a.findID = ""
		return
	}
	present := false
	for i, e := range a.transcript {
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

func (a *App) jumpToMatch() { a.stepFind(1) }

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
	e := a.transcript[i]
	a.findID = e.ID
	a.findPulseUntil = time.Now().Add(900 * time.Millisecond)
	if e.Kind == core.EventTool || e.Kind == core.EventThinking {
		if a.folded == nil {
			a.folded = map[string]bool{}
		}
		a.folded[e.ID] = true
	}
	a.following = false
	a.turnJump, a.turnGlide = turnJumpState{}, turnGlide{}
	a.list.FollowEnd = false
	a.list.ScrollTo(i, ui.Start)
	a.refresh()
}

func (a *App) searchBar(c *ui.Context) ui.Element {
	w, _ := c.Size()
	if wide(c) {
		w -= a.sidebarWidth
	}
	width := min(float32(460), max(0, w-2*Space16))
	height := float32(120)
	if a.phone() {
		height = 156
	}
	if _, h := c.Size(); h > 0 {
		height = min(height, max(80, h-a.headerReserve(c.TitleBar())-Space24))
	}
	panel := ui.Column(c).Width(width).Height(height).AlignSelf(ui.End).
		Padding(Space12).Gap(Space8).Radius(RadiusPanel).
		Border(1, a.pal.glassRim()).Material(a.pal.chrome())
	panel.Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Radius(RadiusCard).
			Material(a.pal.controlGlass()).Padding(Space4, Space8).Children(func() {
			in := a.textInput(c.Key("conversation-find-query"), &a.query).Placeholder(S("search.placeholder")).Grow(1).AutoFocus().Label(S("search.label"))
			if in.Changed() {
				a.findTarget = nil
				a.findNotice = ""
				a.findID = ""
				a.reindexFind()
			}
			in.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closeFind()
					return true
				case ui.KeyEnter:
					if a.query != k.Text() {
						a.query = k.Text()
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
			n := len(a.findMatches)
			if strings.TrimSpace(a.query) != "" {
				label := S("search.none")
				if n > 0 {
					label = fmt.Sprintf(S("search.messages"), n)
				}
				if a.findIndex >= 0 {
					label = fmt.Sprintf(S("search.count"), a.findIndex+1, n)
				}
				if a.findTarget != nil {
					label = S("search.locating")
				}
				ui.Text(c, label).FontSize(11).TextColor(a.pal.Text3)
			}
			if b := iconSquare(c, "arrow-up", S("search.previous"), a.tapSize(28)); b.Disabled(n == 0).Clicked() {
				a.stepFind(-1)
			}
			if b := iconSquare(c, "arrow-down", S("search.next"), a.tapSize(28)); b.Disabled(n == 0).Clicked() {
				a.stepFind(1)
			}
			if b := iconSquare(c, "close", S("action.dismiss"), a.tapSize(28)); b.Clicked() {
				a.closeFind()
			}
		})
		a.findOptionsView(c)
		if a.findNotice != "" {
			ui.Text(c, S(a.findNotice)).FontSize(11).TextColor(a.pal.Text3)
		}
	})
	return panel
}

// findSpans turns a plain transcript string into runs with the active query
// marked in yellow. Matching is literal and follows the same case rule as the
// result index, so the visible treatment never disagrees with the counter.
type findMarkdownCacheEntry struct {
	source    string
	query     string
	matchCase bool
	marked    string
}

// highlightMarkdown preserves Markdown formatting while marking literal text
// matches. It only edits parsed text nodes, so code fences and inline code stay
// intact. Results are memoized by event while the find surface is open.
func (a *App) highlightMarkdown(id, source string) string {
	query := strings.TrimSpace(a.query)
	if !a.searching || query == "" || source == "" {
		return source
	}
	if a.findMarkdownCache == nil {
		a.findMarkdownCache = make(map[string]findMarkdownCacheEntry)
	}
	if cached, ok := a.findMarkdownCache[id]; ok && cached.source == source && cached.query == query && cached.matchCase == a.findOptions.matchCase {
		return cached.marked
	}
	marked := markMarkdownText(source, query, a.findOptions.matchCase)
	a.findMarkdownCache[id] = findMarkdownCacheEntry{source: source, query: query, matchCase: a.findOptions.matchCase, marked: marked}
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
	sort.Slice(matches, func(i, j int) bool { return matches[i].start < matches[j].start })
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

func (a *App) findSpans(text string) []ui.Span {
	q := strings.TrimSpace(a.query)
	if !a.searching || q == "" || text == "" {
		return nil
	}
	needle, haystack := []rune(q), []rune(text)
	folded := haystack
	if !a.findOptions.matchCase {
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
		spans = append(spans, ui.Span{
			Text: string(haystack[at : at+len(needle)]), Color: ui.Hex("#1c1c1e"),
			Background: ui.Hex("#ffd60a"), Radius: 3, PaddingX: 2,
		})
		start = at + len(needle)
	}
	return spans
}

func (a *App) searchRichText(c *ui.Context, text string, size float32, color ui.Color) bool {
	spans := a.findSpans(text)
	if len(spans) == 0 {
		return false
	}
	ui.RichText(c, spans...).FontSize(size).TextColor(color).Selectable()
	return true
}

func (a *App) findRowTint(c *ui.Context, id string) ui.Color {
	if !a.searching || a.findID != id {
		return ui.Transparent
	}
	alpha := float32(.18)
	if !c.Preferences().ReduceMotion && !a.findPulseUntil.IsZero() {
		remaining := time.Until(a.findPulseUntil)
		if remaining > 0 {
			c.After(16 * time.Millisecond)
			alpha += .22 * float32(remaining) / float32(900*time.Millisecond)
		}
	}
	return ui.RGBA(255, 214, 10, alpha)
}

func (a *App) searchOverlay(c *ui.Context, bar ui.TitleBar) {
	_, h := c.Size()
	ui.Overlay(c, func() {
		// The search layer owns the space below the header. It is modal for
		// pointer routing, but has no scrim: the transcript remains visible
		// underneath while the panel floats above it.
		left := float32(0)
		if wide(c) {
			left = a.sidebarWidth
		}
		back := ui.Box(c).Absolute().Left(left).Right(0).Top(a.headerReserve(bar)).Bottom(0).Modal()
		var panel ui.Element
		back.Children(func() {
			ui.Column(c).Absolute().Top(Space8).Left(Space16).Right(Space16).
				AlignItems(ui.End).MaxHeight(min(h-a.headerReserve(bar)-Space16, h*.72)).Children(func() {
				panel = a.searchBar(c)
			})
		})
		if panel.PressedOutside() || back.OverlayShortcut(0, ui.KeyEscape) {
			a.closeFind()
		}
	})
}

// A result navigation is consumed once, after the first complete history read.
// Ordinary refreshes reindex matches but never repeat a search-result jump.
type resultFind struct {
	key   core.SessionKey
	query string
	event string
}

func (a *App) beginResultFind(k core.SessionKey, query, event string) {
	a.closeFind()
	a.searching = true
	a.query = query
	a.findTarget = &resultFind{key: k, query: query, event: event}
	a.reindexFind()
	if !a.loading {
		if a.loadErr != nil && len(a.transcript) == 0 {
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
	if !a.searching || !a.hasSel || a.selected != t.key || a.query != t.query {
		return
	}
	if t.event != "" {
		for i, e := range a.transcript {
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
