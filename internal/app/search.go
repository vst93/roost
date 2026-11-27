package app

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// Search has two shapes, and they answer different questions:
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
type paletteHit struct {
	// session is where the hit is, and what choosing the row opens.
	session core.SessionKey
	title   string
	// snippet is the matching text, with the match inside it.
	snippet string
	// source names the connection, which a person needs when two of them
	// serve similar sessions.
	source string
}

// paletteState is the palette's own state.
type paletteState struct {
	open   bool
	query  string
	hits   []paletteHit
	choice int
	// list keeps the list's place. It is the app's, not the element's: under
	// mygo dev an element's local state is written down as JSON and read back
	// on a restart, which a ListState does not survive.
	list ui.ListState
	// searching is true while a query is in flight, so the panel says so
	// rather than showing an empty list.
	searching bool
	// err is a search that failed, which is not the same as no results.
	err error
	// seq guards against a slow answer overwriting a newer one.
	seq int
}

// openPalette shows the palette, focused and empty.
func (a *App) openPalette() {
	a.palette.open = true
	a.palette.query = ""
	a.palette.hits = nil
	a.palette.choice = 0
	a.palette.err = nil
	a.refresh()
}

// closePalette hides it and forgets the query.
func (a *App) closePalette() {
	a.palette = paletteState{}
	a.refresh()
}

// searchAll looks for text in every source, and fills the palette.
//
// Sessions whose title matches come first: a person searching "upload" more
// often means the session about uploads than a sentence that mentions it.
func (a *App) searchAll(query string) {
	query = strings.TrimSpace(query)
	if query == "" {
		a.palette.hits = nil
		a.palette.searching = false
		a.refresh()
		return
	}
	a.palette.seq++
	seq := a.palette.seq
	a.palette.searching = true
	a.refresh()

	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()

		var hits []paletteHit
		// Titles first, from the list already in memory: instant, and right
		// far more often than not.
		lower := strings.ToLower(query)
		for _, s := range a.client.Sessions() {
			if strings.Contains(strings.ToLower(s.Title), lower) {
				hits = append(hits, paletteHit{
					session: s.Key(),
					title:   view.Title(s),
					snippet: s.Cwd,
					source:  a.sourceName(s.Source),
				})
			}
		}

		// Then the sources' own search, when they have one. A session that
		// matched by title has already been listed, and a session that matched
		// in several messages is one place to go, not five: the panel is a list
		// of sessions to open, so each one appears once, with its best snippet.
		found, err := a.client.Search(ctx, "", query, 60)
		seen := map[core.SessionKey]bool{}
		for _, h := range hits {
			seen[h.session] = true
		}
		for _, f := range found {
			src, id := splitHit(f.Session)
			k := core.SessionKey{Source: src, ID: id}
			if seen[k] {
				continue
			}
			s, ok := a.client.Session(k)
			if !ok {
				continue
			}
			seen[k] = true
			hits = append(hits, paletteHit{
				session: k,
				title:   view.Title(s),
				snippet: f.Snippet,
				source:  a.sourceName(src),
			})
		}

		a.mu.Lock()
		if a.palette.seq != seq {
			a.mu.Unlock()
			return
		}
		a.palette.searching = false
		a.palette.err = err
		a.palette.hits = hits
		if a.palette.choice >= len(hits) {
			a.palette.choice = 0
		}
		a.mu.Unlock()
		a.refresh()
	}()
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

// paletteView draws the palette over the window.
//
// It is an overlay rather than a layer in the page: that is what makes the
// keys work wherever the focus is, and what gives the focus back to the
// transcript when it closes.
func (a *App) paletteView(c *ui.Context) {
	if !a.palette.open {
		return
	}
	ui.Overlay(c, func() {
		// The backdrop dims what is behind the panel, and a press on it closes
		// the panel, as every desktop palette does.
		back := ui.Row(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Justify(ui.Center).AlignItems(ui.Start).Padding(96, 0, 0, 0).
			Background(ui.RGBA(0, 0, 0, 0.55))
		back.Children(func() {
			a.palettePanel(c, back)
		})
	})
}

func (a *App) palettePanel(c *ui.Context, back ui.Element) {
	ui.Column(c).Width(620).MaxHeight(520).Padding(0).Radius(14).
		Background(a.pal.Elevated).Border(1, a.pal.Hairline).
		Shadow(0, 20, 50, 0, ui.RGBA(0, 0, 0, 0.45)).
		Role(ui.RoleDialog).Label(S("palette.title")).
		Children(func() {
				ui.Row(c).Padding(10, 14).Gap(10).AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
						in := ui.TextInput(c, &a.palette.query).Placeholder(S("palette.placeholder")).
							Grow(1).AutoFocus()
						if in.Changed() {
							a.searchAll(a.palette.query)
						}
						in.OnTextKey(func(k ui.TextKey) bool {
							switch k.Key {
							case ui.KeyEscape:
								a.closePalette()
								return true
							case ui.KeyDown:
								if a.palette.choice < len(a.palette.hits)-1 {
									a.palette.choice++
									a.refresh()
								}
								return true
							case ui.KeyUp:
								if a.palette.choice > 0 {
									a.palette.choice--
									a.refresh()
								}
								return true
							case ui.KeyEnter:
								a.chooseHit(a.palette.choice)
								return true
							}
							return false
						})
						if ui.Button(c, "esc").Label(S("action.dismiss")).Width(38).Clicked() {
							a.closePalette()
						}
					})
			a.paletteResults(c)
		})
	if back.OverlayShortcut(0, ui.KeyEscape) || back.PressedOutside() {
		a.closePalette()
	}
}

// paletteResults lists the hits, or says why there are none.
func (a *App) paletteResults(c *ui.Context) {
	switch {
	case a.palette.searching:
		ui.Row(c).Padding(16, 16).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, S("palette.searching")).FontSize(12).TextColor(a.pal.Text3)
		})
		return
	case a.palette.err != nil:
		ui.Column(c).Padding(14, 16).Gap(4).Children(func() {
			ui.Text(c, S("palette.failed")).FontSize(12).Bold().TextColor(a.pal.Blocked)
			ui.Text(c, a.palette.err.Error()).FontSize(11.5).TextColor(a.pal.Text3).MaxWidth(560)
		})
		return
	case len(a.palette.hits) == 0:
		msg := S("palette.none")
		if strings.TrimSpace(a.palette.query) == "" {
			msg = S("palette.hint")
		}
		ui.Text(c, msg).FontSize(12).TextColor(a.pal.Text3).Padding(16, 16)
		return
	}
	hits := a.palette.hits
	ui.List(c, &a.palette.list, len(hits), func(i int) {
		a.paletteRow(c, hits[i], i)
	}).MaxHeight(400).Padding(6, 6).Gap(2)
}

func (a *App) paletteRow(c *ui.Context, h paletteHit, i int) {
	chosen := i == a.palette.choice
	bg := a.pal.Elevated
	if chosen {
		bg = a.pal.Selected
	}
	row := ui.Column(c).Padding(8, 10).Radius(8).Gap(2).Background(bg)
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, h.title).FontSize(13).TextColor(a.pal.Text)
			ui.Spacer(c)
			ui.Text(c, h.source).FontSize(10.5).TextColor(a.pal.Text3)
		})
		if strings.TrimSpace(h.snippet) != "" {
			ui.Text(c, oneLine(h.snippet, 120)).FontSize(11.5).TextColor(a.pal.Text2)
		} else if strings.TrimSpace(a.palette.query) != "" {
			ui.Text(c, S("palette.openSession")).FontSize(11).TextColor(a.pal.Text3)
		}
	})
	if row.Clicked() {
		a.palette.choice = i
		a.chooseHit(i)
	}
}

// chooseHit opens the session a row names and closes the palette.
func (a *App) chooseHit(i int) {
	if i < 0 || i >= len(a.palette.hits) {
		return
	}
	h := a.palette.hits[i]
	a.closePalette()
	a.open(h.session)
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

var _ = sort.SliceStable
