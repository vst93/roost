package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func (a *App) openFind() {
	if !a.hasSel {
		return
	}
	a.searching = true
	a.reindexFind()
	a.refresh()
}

func (a *App) closeFind() {
	a.searching = false
	a.query = ""
	a.findMatches = nil
	a.findID = ""
	a.findIndex = -1
	// Closing never scrolls or resumes following over a historical match.
	a.refresh()
}

// Count matching messages, not raw occurrences inside Markdown. Snapshot
// refreshes preserve the selected event by ID, but never navigate implicitly.
func (a *App) reindexFind() {
	a.findMatches = nil
	a.findIndex = -1
	q := strings.ToLower(strings.TrimSpace(a.query))
	if q == "" {
		a.findID = ""
		return
	}
	for i, e := range a.transcript {
		if strings.Contains(strings.ToLower(e.Text), q) || strings.Contains(strings.ToLower(e.Title), q) {
			if e.ID == a.findID {
				a.findIndex = len(a.findMatches)
			}
			a.findMatches = append(a.findMatches, i)
		}
	}
	if a.findIndex < 0 {
		a.findID = ""
	}
}

func (a *App) jumpToMatch() { a.stepFind(1) }

func (a *App) stepFind(direction int) {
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
	i := a.findMatches[a.findIndex]
	e := a.transcript[i]
	a.findID = e.ID
	if e.Kind == core.EventTool || e.Kind == core.EventThinking {
		if a.folded == nil {
			a.folded = map[string]bool{}
		}
		a.folded[e.ID] = true
	}
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(i, ui.Start)
	a.refresh()
}

func (a *App) searchBar(c *ui.Context) {
	ui.Row(c).Padding(8, 18).Gap(6).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
		in := ui.TextInput(c, &a.query).Placeholder(S("search.placeholder")).Grow(1).AutoFocus().Label(S("search.label"))
		if in.Changed() {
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
			ui.Text(c, label).FontSize(11).TextColor(a.pal.Text3)
		}
		if ui.Button(c, "↑").Width(28).Label(S("search.previous")).Disabled(n == 0).Clicked() {
			a.stepFind(-1)
		}
		if ui.Button(c, "↓").Width(28).Label(S("search.next")).Disabled(n == 0).Clicked() {
			a.stepFind(1)
		}
		if ui.Button(c, "✕").Width(28).Label(S("action.dismiss")).Clicked() {
			a.closeFind()
		}
	})
}
