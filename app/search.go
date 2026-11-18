package main

// The search field is the client's half of docs/M22-S1.md: the hub has answered
// GET /api/v1/search since that milestone, and `roostd search` is the CLI's
// half. What was missing is the window — and on the web build, where a hub is
// the only channel, the missing window was the whole feature (docs/M3-H1.md §3.1).
//
// Three things shape it:
//
//   - the query goes to the agent's own index, never to roost's own scan of the
//     transcript: the hub refuses to fake one (M22-S1 §1.2), and a client that
//     filtered the loaded transcript would answer a different question and call
//     the difference a result;
//   - the field exists only over a source that says it can search (Searcher,
//     source.go). Over a hub the interface is the hub's, not the agent's, so the
//     agent's own bit decides: `search:false` in /api/v1/agents disables the field
//     with the reason under it before anyone types (M91-S8); the 501 a press can
//     still earn lands in the same state. A control that cannot work is worse
//     than one that says why;
//   - a hit is a way into a session: pressing one selects that session and is a
//     read, nothing more. The results stay on screen, so a person can walk the
//     hits with the transcript beside them.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

const (
	// searchPlaceholder is the field's word and, for text-driven automation, its
	// name (uitest.Type finds a field by its placeholder). It is not the
	// composer's placeholder: two fields with one word would make a typed click a
	// coin toss.
	searchPlaceholder = "Search the agent's index…"
	// searchClearLabel takes the sidebar back to the session list. It is a
	// different word from Refresh: two controls, two jobs.
	searchClearLabel = "Clear search"
	// searchOffText is the 501 fact (the adapter behind the channel has no
	// index). It says what is true and stays away from "failed", which would
	// invite a retry that cannot help.
	searchOffText = "This channel has no search index."
	// searchNoHitsText is an empty result list, which is a fact: the index
	// answered and matched nothing.
	searchNoHitsText = "No matches."
	// searchLimit is what the field asks for: more than one screen of results,
	// so a person can keep walking, and less than a dump.
	searchLimit = 30
)

// searchRow is one row of the results list: the hit plus the session title when
// the list already knows that session. An unknown id keeps "" and the row shows
// the id — the id is a fact, a made-up title is not.
type searchRow struct {
	Hit   proto.SearchHit
	Title string
}

// key is the list's recycling key: one message is one row.
func (r searchRow) key() string {
	return fmt.Sprintf("%s#%d", r.Hit.SessionID, r.Hit.MessageID)
}

// sameSearchRows is the equality a []searchRow signal needs: re-publishing an
// identical list would rebuild every row for nothing.
func sameSearchRows(a, b []searchRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key() != b[i].key() || a[i].Hit.Snippet != b[i].Hit.Snippet ||
			a[i].Title != b[i].Title {
			return false
		}
	}
	return true
}

// runSearch asks the source's index for the field's text, off the main thread.
//
// An empty query is Clear: a field with nothing in it says nothing, and asking
// the hub for "" would be a 400 the window then has to explain.
func (s *state) runSearch() {
	q := strings.TrimSpace(s.searchQuery.Get())
	if q == "" {
		s.clearSearch()
		return
	}
	src, ok := s.source().(Searcher)
	if !ok {
		// Nothing to ask. This is the same fact the 501 reports, reached without
		// a round trip (a fake, or an adapter with no index).
		s.searchOff.Set(true)
		return
	}
	s.searchErr.Set("")
	s.searchRan.Set(true)
	s.searching.Set(true)
	s.searchRows.Set(nil)
	s.searchGen++
	gen := s.searchGen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		hits, err := src.Search(ctx, q, searchLimit)
		ui.Post(func() {
			// Another search, a Clear, or another endpoint: this answer belongs to
			// a question that is no longer the one on screen.
			if s.searchGen != gen {
				return
			}
			s.searching.Set(false)
			if err != nil {
				if errors.Is(err, errUnsupported) {
					// The channel has no index. Say so once; the sidebar's own list
					// is still the list.
					log.Printf("roost: search: no index on this channel")
					s.searchOff.Set(true)
					s.searchRan.Set(false)
					s.searchRows.Set(nil)
					return
				}
				s.searchErr.Set(err.Error())
				return
			}
			s.searchErr.Set("")
			s.searchRows.Set(s.rowsFor(hits))
		})
	}()
}

// rowsFor pairs each hit with the title of its session when the sidebar's list
// already knows it: the result list then reads like the list it came from.
func (s *state) rowsFor(hits []proto.SearchHit) []searchRow {
	known := make(map[string]string, len(s.sessions.Get()))
	for _, sess := range s.sessions.Get() {
		known[sess.ID] = rui.SessionTitle(sess)
	}
	out := make([]searchRow, 0, len(hits))
	for _, hit := range hits {
		out = append(out, searchRow{Hit: hit, Title: known[hit.SessionID]})
	}
	return out
}

// clearSearch takes the sidebar back to the session list and forgets the query:
// no stale hits over another session, no query the field no longer shows.
func (s *state) clearSearch() {
	s.searchGen++
	s.searchQuery.Set("")
	s.searchRows.Set(nil)
	s.searching.Set(false)
	s.searchErr.Set("")
	s.searchRan.Set(false)
	// searchOff is an adapter property, not a query's: it is cleared only when
	// the source changes (setSource), so a Clear does not re-offer a field that
	// cannot work.
}

// searchField is the sidebar's field: plain, one line, Enter asks the index.
// Pressing Clear next to it goes back to the sessions.
func searchField(s *state) ui.Node {
	return ui.Show(s.searchable, func() ui.Node {
		return ui.Column(ui.Style{Gap: space1},
			ui.Row(ui.Style{Gap: space1, Align: ui.AlignCenter},
				ui.TextField(ui.TextFieldProps{
					Value:       s.searchQuery,
					Placeholder: ui.Val(searchPlaceholder),
					ReturnKey:   ui.ReturnSearch,
					Plain:       true,
					OnSubmit:    func() { s.runSearch() },
					Disabled:    s.searchOff,
					Style: ui.Style{
						Grow:  1,
						Lines: 1,
						Font:  fontUI,
						Color: theme.Text,
					},
				}),
				ui.Show(s.searchRan, func() ui.Node {
					return ghostButtonTouch(ui.Val(searchClearLabel), func() { s.clearSearch() }, nil)
				}),
			),
			// The 501 fact: the field is still there and inert, and this line says
			// why. It is not an error to retry.
			ui.Show(s.searchOff, func() ui.Node {
				return ui.Text(ui.Val(searchOffText),
					ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 2})
			}),
		)
	})
}

// searchResults is the sidebar's list while a query is on screen: hits, newest
// first as the index reports them, each row a way into its session.
//
// Grow: 1 is not decoration (M98-S15). The sidebar is a column, and this branch
// replaces the session list that carried `Grow: 1`; without it the column takes
// its natural height (the few lines above), the inner list is left with no
// height to draw in, and a real browser shows the field, "Clear search" and
// **nothing under them** — while the headless uitest still reads the rows out of
// the tree, because there is no layout engine there to collapse them.
func searchResults(s *state, env signal.Accessor[ui.Environment]) ui.Node {
	rows := signal.Func(func() []searchRow { return s.searchRows.Get() })
	return ui.Column(ui.Style{Gap: space1, Grow: 1},
		ui.Show(s.searching, func() ui.Node {
			return ui.Text(ui.Val("Searching…"),
				ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1, Padding: ui.Symmetric(0, space1)})
		}),
		ui.Show(signal.Func(func() bool { return s.searchErr.Get() != "" }), func() ui.Node {
			return ui.Text(s.searchErr,
				ui.Style{Font: fontMeta, Color: theme.Blocked, Lines: 4, Padding: ui.Symmetric(0, space1)})
		}),
		ui.Show(signal.Func(func() bool {
			searching := s.searching.Get()
			err := s.searchErr.Get()
			hits := len(s.searchRows.Get())
			return !searching && err == "" && hits == 0
		}), func() ui.Node {
			return ui.Text(ui.Val(searchNoHitsText),
				ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1, Padding: ui.Symmetric(0, space1)})
		}),
		ui.List(ui.ListProps{
			Appearance: ui.ListBare,
			Style:      ui.Style{Grow: 1},
		}, rows, searchRowKey, searchRowView(s, env)),
	)
}

func searchRowKey(r searchRow) string { return r.key() }

// searchRowView is one hit: the snippet in body text over the session it came
// from, in metadata gray. The fill under the pointer is the session row's, and
// the selected session's hit keeps the selected fill, so the row a person just
// pressed stays visibly theirs.
func searchRowView(s *state, env signal.Accessor[ui.Environment]) func(item signal.Accessor[searchRow], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[searchRow], _ signal.Accessor[int]) ui.Node {
		selected := signal.Func(func() bool {
			return s.selected.Get() == item.Get().Hit.SessionID
		})
		fill := hoverFill()
		return ui.View(ui.ViewProps{
			OnPress: func() { s.pickSession(item.Get().Hit.SessionID, env) },
			Style: ui.StyleFunc(func() ui.Style {
				st := ui.Style{
					Padding:      ui.Symmetric(space2, space3),
					Gap:          lineGap,
					CornerRadius: radiusRow,
					Hovered:      fill,
				}
				if selected.Get() {
					st.Background = theme.Selected
				}
				return st
			}),
		},
			ui.Text(signal.Func(func() string { return hitSnippet(item.Get()) }),
				ui.Style{Font: fontUI, Color: theme.Text, Lines: 2}),
			ui.Text(signal.Func(func() string { return hitMeta(item.Get(), time.Now()) }),
				ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1}),
		)
	}
}

// hitSnippet is the row's first line: the index's own excerpt, whitespace
// folded to single spaces so a hit that spans lines still reads as one line.
func hitSnippet(r searchRow) string {
	return strings.Join(strings.Fields(r.Hit.Snippet), " ")
}

// hitMeta is the row's second line: whose session this hit is in, what role said
// it, where it came from, and when — each part only when the backend said it.
// Nothing is guessed: an unknown session shows its id, and a hit without a
// source shows no source.
func hitMeta(r searchRow, now time.Time) string {
	parts := make([]string, 0, 4)
	if r.Title != "" {
		parts = append(parts, r.Title)
	} else if r.Hit.SessionID != "" {
		parts = append(parts, r.Hit.SessionID)
	}
	if r.Hit.Role != "" {
		parts = append(parts, r.Hit.Role)
	}
	if r.Hit.Source != "" {
		parts = append(parts, r.Hit.Source)
	}
	if !r.Hit.Timestamp.IsZero() {
		parts = append(parts, rui.RelativeTime(r.Hit.Timestamp, now))
	}
	return strings.Join(parts, " · ")
}
