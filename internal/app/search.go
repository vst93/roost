package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"strings"
	"time"
)

type paletteHit struct {
	session core.SessionKey
	title   string
	snippet string
	source  string
	event   string
	body    bool
}
type paletteHitKey struct {
	session core.SessionKey
	body    bool
	event   string
}

func (h paletteHit) key() paletteHitKey {
	return paletteHitKey{h.session, h.body, h.event}
}
func (h paletteHit) kindLabel() string {
	if !h.body {
		return S("palette.sessionMatch")
	}
	if h.event == "" {
		return S("palette.noMessageID")
	}
	return fmt.Sprintf(S("palette.messageMatch"), h.event)
}

const searchLimit = 60

type paletteState struct {
	focusReturn  bool
	open         bool
	source       *ui.Signal[core.SourceID]
	metadataOnly *ui.Signal[bool]
	query        *ui.Signal[string]
	hits         []paletteHit // Search has two shapes, and they answer different questions:
	//
	//   - the find bar searches inside the open transcript, which is what a person
	//     wants while reading;
	//   - the palette searches every session of every source, which is what a person
	//     wants when they remember a sentence but not where they read it.
	//
	// The palette is the one a desktop user reaches for first (Cmd+K), so it is a
	// floating panel over the window rather than a page: it never takes the
	// transcript away, and Escape puts everything back.
	// paletteHit is one row of the palette.
	// session is where the hit is, and what choosing the row opens.
	// snippet is the matching text, with the match inside it.
	// source names the connection, which a person needs when two of them
	// serve similar sessions.
	// source-provided history ID, never inferred from snippet text
	// false is an immediate match of session information
	// Rows are distinct by source, session, result kind and the source's message
	// ID. ID-less results are aggregated per session, never keyed by snippet text.
	// paletteState is the palette's own state.
	// searchLimit is how many matches roost asks each source for. It is a request
	// size, not a promise: a source may return fewer, and one that returns exactly
	// this many has probably been cut off.
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	// focusReturn is set when the palette closes from the keyboard, so the
	// button that opened it takes the focus back on the next frame.
	// list keeps the list's place. It is the app's, not the element's: under
	// mygo dev an element's local state is written down as JSON and read back
	// on a restart, which a ListState does not survive.
	// searching is true while a query is in flight, so the panel says so
	// rather than showing an empty list.
	// err is a search that failed, which is not the same as no results.
	// capped is set when a source returned the full request size, which is the
	// only evidence roost has that it was cut off. Without it the list looks
	// complete and the person has no reason to narrow the query.
	// seq guards against a slow answer overwriting a newer one.
	// openPalette shows the palette, focused and empty.
	// Never reuse a request sequence when reopening the palette.
	// Every close gives the focus back to the button that opened the palette:
	// Escape, the backdrop, or an action inside it.
	// closePaletteFocus closes the palette; fromKeyboard also hands the focus back to
	// the button that opened it, so Escape does not strand the keyboard.
	// Local results are published on the UI thread before any remote I/O. A slow
	// source may add results or an error, but cannot hide local navigation.
	// Results belong to the query AND scope which created this monotonically
	// increasing sequence. Keep this completion on the UI thread.
	// Append without changing the local information rows or the
	// keyboard's selected index while the remote request is pending.
	// Stop keeps already loaded results. The old callbacks lose their intent even
	// if a provider finishes after context cancellation.
	// paletteView draws the palette over the window.
	//
	// It is an overlay rather than a layer in the page: that is what makes the
	// keys work wherever the focus is, and what gives the focus back to the
	// transcript when it closes.
	// Escape closes from the keyboard and gives the focus back to the
	// button that opened the palette.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): .Width(min(float32(620), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MaxHeight(min(float32(580), h-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// paletteResults lists the hits, or says why there are none.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// A list that was cut off has to say so above the rows: the alternative is a
	// person reading sixty matches as "these are all of them".
	// Not while stopped: the stop hint already explains that matches may be
	// missing, and two different explanations of incompleteness in one panel read
	// as two different problems.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// Nothing to search at all: that is a data problem, and it says so
	// with its own words and its own way out.
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// A query that matched nothing is a query problem: say the
	// count is zero and offer the two ways to widen it.
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this handler changes a.palette.query.Get(), a.palette.hits, a.palette.list, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// chooseHit opens the session a row names and closes the palette.

	choice           int
	list             *ui.ListElement[paletteHit, paletteHitKey]
	searching        bool
	completed, total int
	stopped          bool
	err              error
	capped           bool
	seq              int
	cancel           context.CancelFunc
}

func (a *App) openPalette() {
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.findTarget = nil
	a.closePalette()
	a.palette.open = true
	a.refresh()
}
func (a *App) closePalette() {
	a.closePaletteFocus(true)
}
func (a *App) closePaletteFocus(fromKeyboard bool) {
	if a.palette.cancel != nil {
		a.palette.cancel()
	}
	a.palette = paletteState{seq: a.palette.seq + 1, focusReturn: fromKeyboard, query: ui.NewSignal(a.palette.query.Peek()), source: ui.NewSignal(a.palette.source.Peek()), metadataOnly: ui.NewSignal(a.palette.metadataOnly.Peek())}
	a.refresh()
}
func (a *App) searchAll(query string) {
	if a.palette.cancel != nil {
		a.palette.cancel()
		a.palette.cancel = nil
	}
	a.palette.seq++
	a.palette.hits = nil
	a.palette.err = nil
	a.palette.choice = 0
	a.palette.searching = false
	a.palette.stopped = false
	a.palette.capped = false
	a.palette.completed, a.palette.total = 0, 0
	if a.palette.list != nil {
		a.palette.list.ScrollTo(0, style.Start)
	}
	query = strings.TrimSpace(query)
	if query == "" {
		a.refresh()
		return
	}
	cl, seq, source := a.client, a.palette.seq, a.palette.source.Get()
	lower := strings.ToLower(query)
	for _, s := range cl.Sessions() {
		if source != "" && s.Source != source {
			continue
		}
		if strings.Contains(strings.ToLower(a.sessionTitle(s)+" "+s.Title+" "+s.Cwd+" "+s.Agent+" "+s.ID+" "+string(s.Source)+" "+a.sourceName(s.Source)), lower) {
			a.palette.hits = append(a.palette.hits, paletteHit{session: s.Key(), title: a.sessionTitle(s), snippet: s.Cwd, source: a.sourceName(s.Source)})
		}
	}
	available, _ := a.paletteCoverage()
	if a.palette.metadataOnly.Get() || available == 0 {
		a.refresh()
		return
	}
	a.palette.searching = true
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	a.palette.cancel = cancel
	a.refresh()
	go func() {
		defer cancel()
		err := cl.SearchProgress(ctx, source, query, searchLimit, func(batch client.SearchUpdate) {
			a.update(func() {
				a.appendPaletteSearch(cl, seq, source, batch)
			})
		})
		a.update(func() {
			a.finishPaletteSearch(cl, seq, source, nil, err)
		})
	}()
}
func (a *App) currentPaletteSearch(cl *client.Client, seq int, source core.SourceID) bool {
	return a.client == cl && a.palette.open && a.palette.seq == seq && a.palette.source.Get() == source && !a.palette.metadataOnly.Get()
}
func (a *App) appendPaletteSearch(cl *client.Client, seq int, source core.SourceID, batch client.SearchUpdate) {
	if !a.currentPaletteSearch(cl, seq, source) {
		return
	}
	a.palette.completed, a.palette.total = batch.Completed, batch.Total
	a.palette.err = errors.Join(a.palette.err, batch.Err)
	if len(batch.Hits) >= searchLimit {
		a.palette.capped = true
	}
	a.mergePaletteHits(cl, source, batch.Hits)
}
func (a *App) finishPaletteSearch(cl *client.Client, seq int, source core.SourceID, found []core.SearchHit, err error) {
	if !a.currentPaletteSearch(cl, seq, source) {
		return
	}
	a.palette.cancel = nil
	a.palette.searching = false
	a.palette.err = errors.Join(a.palette.err, err)
	if len(found) >= searchLimit {
		a.palette.capped = true
	}
	a.mergePaletteHits(cl, source, found)
}
func (a *App) mergePaletteHits(cl *client.Client, source core.SourceID, found []core.SearchHit) {
	seen := map[paletteHitKey]bool{}
	for _, hit := range a.palette.hits {
		seen[hit.key()] = true
	}
	for _, f := range found {
		src, id := splitHit(f.Session)
		k := core.SessionKey{Source: src, ID: id}
		if source != "" && src != source {
			continue
		}
		s, ok := cl.Session(k)
		if !ok {
			continue
		}
		h := paletteHit{session: k, title: a.sessionTitle(s), snippet: f.Snippet, source: a.sourceName(src), event: f.Event, body: true}
		if seen[h.key()] {
			continue
		}
		seen[h.key()] = true
		a.palette.hits = append(a.palette.hits, h)
	}
}
func (a *App) stopPaletteSearch() {
	if a.palette.cancel != nil {
		a.palette.cancel()
		a.palette.cancel = nil
	}
	a.palette.seq++
	a.palette.searching = false
	a.palette.stopped = true
	a.refresh()
}
func splitHit(s string) (core.SourceID, string) {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return core.SourceID(s[:i]), s[i+1:]
		}
	}
	return "", s
}
func (a *App) sourceName(id core.SourceID) string {
	return view.SourceLabel(a.sourceOf(id))
}
func (a *App) paletteView() {
	c := ui.Current()
	if !a.palette.open {
		return
	}
	_ = c
	ui.Overlay(func() {
		back := a.overlayBack()
		back.OverlayShortcut(0, ui.KeyEscape, func() {
			a.closePaletteFocus(true)
		})
		var panel ui.Element
		back.Children(func() {
			// The layer is pushed once, so the panel is made again as the
			// search moves: its own watches now only act on a value that
			// differs from the one the panel was made with, so this does not
			// wake itself.
			ui.Dynamic(func() {
				a.rev.Get()
				panel = a.palettePanel()
			})
		})
		panel.OnPressOutside(func() {
			a.closePaletteFocus(true)
		})
	})
}
func (a *App) palettePanel() ui.Element {
	c := ui.Current()
	w, h := windowSize(c)
	panel := a.overlaySurface(ui.Column().Style(style.Width(min(float32(620), w-32)), style.MaxHeight(min(float32(580), h-32)), style.Padding(0), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("palette.title"))
	panel.Children(func() {
		ui.Row().Style(style.Padding(Space16, Space16, Space8, Space16), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			in := a.panelSearch(ui.Row().Key("palette-query").Style(style.Grow(1)), a.palette.query, S("palette.title"), S("palette.placeholder"))
			// A watch runs once as it is made, with the value it holds: that
			// run must not search, as it would search on every rebuild and
			// every search refreshes, which wakes the build that made it.
			// A watch runs once as it is made, with the value it holds: that
			// first run must not search, or the search it makes would refresh
			// and wake the build that made it. Only a value that differs from
			// the one the panel was made with starts a search.
			last := a.palette.query.Peek()
			ui.Watch(func() string {
				return a.palette.query.Get()
			}, func(v, _ string) {
				if v == last {
					return
				}
				last = v
				a.searchAll(v)
			})
			in.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closePalette()
					return true
				case ui.KeyDown:
					if a.palette.choice < len(a.palette.hits)-1 {
						a.palette.choice++
						a.palette.list.ScrollTo(a.palette.choice, style.Center)
						a.refresh()
					}
					return true
				case ui.KeyUp:
					if a.palette.choice > 0 {
						a.palette.choice--
						a.palette.list.ScrollTo(a.palette.choice, style.Center)
						a.refresh()
					}
					return true
				case ui.KeyEnter:
					a.chooseHit(a.palette.choice)
					return true
				}
				return false
			})
			bareIconSquare("close", S("action.dismiss"), TouchTarget).OnClick(func() {
				a.closePalette()
			})
		})
		a.paletteScopeView()
		a.paletteResults()
	})
	return panel
}
func (a *App) paletteResults() {
	c := ui.Current()
	if a.palette.searching {
		ui.Row().Style(style.Padding(Space8, Space16), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusCard)).Material(a.pal.controlGlass()).Children(func() {
			if !ui.Untrack(c.Preferences).ReduceMotion {
				ui.Spinner()
			}
			label := S("palette.searching")
			if a.palette.total > 0 {
				label = fmt.Sprintf(S("palette.progress"), a.palette.completed, a.palette.total)
			}
			ui.Text(label).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Grow(1))
			a.button(S("palette.stopSearch")).Style(style.FontSize(11)).OnClick(func() {
				a.stopPaletteSearch()
			})
		})
	}
	if a.palette.err != nil || a.palette.stopped {
		ui.Column().Style(style.Padding(Space12, Space16), style.Gap(Space8), style.Radius(RadiusCard)).Material(a.pal.controlGlass()).Children(func() {
			title, hint, color := S("palette.failed"), S("palette.failureHint"), a.pal.Blocked
			if a.palette.stopped {
				title, hint, color = S("palette.stopped"), S("palette.stoppedHint"), a.pal.Text2
			}
			ui.Text(title).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(color))
			ui.Text(hint).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.MaxLines(3)).Selectable()
			a.button(S("action.retry")).OnClick(func() {
				a.searchAll(a.palette.query.Get())
			})
		})
	}
	if a.palette.capped && !a.palette.searching && !a.palette.stopped && len(a.palette.hits) > 0 {
		ui.Column().Style(style.Padding(Space8, Space16), style.Gap(Space4), style.Radius(RadiusCard)).Material(a.pal.controlGlass()).Children(func() {
			ui.Textf(S("palette.capped"), searchLimit).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			ui.Text(S("palette.cappedHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(2))
		})
	}
	if len(a.palette.hits) == 0 {
		if a.palette.searching || a.palette.err != nil || a.palette.stopped {
			return
		}
		ui.Column().Style(style.Padding(Space24, Space16), style.Gap(Space8), style.Radius(RadiusCard)).Material(a.pal.controlGlass()).Children(func() {
			query := strings.TrimSpace(a.palette.query.Peek())
			switch {
			case query == "":
				ui.Text(S("palette.hint")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
			case len(a.client.Sessions()) == 0:
				ui.Text(S("palette.noSessions")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
				a.button(S("palette.addSource")).Style(style.FontSize(11)).OnClick(func() {
					a.closePaletteFocus(true)
					a.openSettings()
				})
			default:
				if available, _ := a.paletteCoverage(); !a.palette.metadataOnly.Peek() && available == 0 {
					ui.Text(S("palette.unavailableScope")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
				} else {
					ui.Text(S("palette.noMatches")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
				}
				a.button(S("palette.clearQuery")).Style(style.FontSize(11)).OnClick(func() {
					a.palette.query.Set("")
					a.palette.hits = nil
					a.palette.list = nil
					a.refresh()
				})
			}
		})
		return
	}
	hits := a.palette.hits
	list := ui.List(hits, func(h paletteHit) paletteHitKey {
		return h.key()
	}, func(h paletteHit, r ui.ListRow) {
		a.paletteRow(h, r.Index())
	})
	list.KeepOffset(true)
	list.Key("palette-results").Style(style.Grow(1), style.Width(style.Fill), style.Padding(Space8, Space8), style.Gap(Space4))
	a.palette.list = list
}
func (a *App) paletteRow(h paletteHit, i int) {
	chosen := i == a.palette.choice
	bg := a.pal.Elevated
	if chosen {
		bg = a.pal.Selected
	}
	identity := h.source + " · " + string(h.session.Source) + " / " + h.session.ID
	kind := h.kindLabel()
	row := ui.Column().Style(style.Padding(Space12, Space12), style.Radius(RadiusCard), style.Gap(Space4), style.Background(bg)).Focusable().Role(ui.RoleButton).Label(h.title + " · " + identity + " · " + kind)
	row.Children(func() {
		ui.Text(h.title).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.MaxLines(1))
		ui.Text(kind+" · "+identity).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(2))
		if strings.TrimSpace(h.snippet) != "" {
			ui.Text(oneLine(h.snippet, 180)).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.MaxLines(2))
		} else if strings.TrimSpace(a.palette.query.Peek()) != "" {
			ui.Text(S("palette.openSession")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
	})
	row.OnClick(func() {
		a.chooseHit(i)
	})
}
func (a *App) chooseHit(i int) {
	if i < 0 || i >= len(a.palette.hits) {
		return
	}
	h := a.palette.hits[i]
	if _, ok := a.client.Session(h.session); !ok {
		a.searchAll(a.palette.query.Get())
		return
	}
	query := strings.TrimSpace(a.palette.query.Get())
	a.closePalette()
	a.screen.Set(ScreenChat)
	if a.term != nil {
		a.closeTerminal()
	}
	a.open(h.session)
	if !a.hasSel.Get() || a.selected.Get() != h.session || a.terminalOnly() {
		return
	}
	a.beginResultFind(h.session, query, h.event)
}
func oneLine(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
