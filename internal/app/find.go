package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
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
	panel := ui.Column(c).Width(a.proseWidth(c)).AlignSelf(ui.Center).
		Padding(Space12).Gap(Space8).Radius(RadiusPanel).
		Material(a.pal.chrome())
	panel.Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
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
			ui.Column(c).Absolute().Top(Space8).Left(0).Right(0).
				AlignItems(ui.Center).MaxHeight(min(h-a.headerReserve(bar)-Space16, h*.72)).Children(func() {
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
