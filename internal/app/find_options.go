package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

type findScope uint8

const (
	findAll findScope = iota
	findUser
	findAssistant
	findTools
)

var findScopeLabels = [...]string{"search.scopeAll", "search.scopeUser", "search.scopeAssistant", "search.scopeTools"}

// SelectBase uses String for its accessible value, not its visible children.
// Announce the localized scope rather than an opaque numeric enum.
func (s findScope) String() string {
	if s > findTools {
		return ""
	}
	return S(findScopeLabels[s])
}

// These are window navigation options, reset when find closes or a global
// result opens. They do not filter the transcript or request additional history.
type findOptions struct {
	scope     findScope
	matchCase bool
}

func (o findOptions) matches(e core.Event, query string) bool {
	if query == "" {
		return false
	}
	switch o.scope {
	case findAll:
	case findUser:
		if e.Kind != core.EventMessage || e.Role != core.RoleUser {
			return false
		}
	case findAssistant:
		if e.Kind != core.EventMessage || e.Role != core.RoleAssistant {
			return false
		}
	case findTools:
		if e.Kind != core.EventTool && e.Kind != core.EventThinking {
			return false
		}
	default:
		return false
	}
	// query was trimmed and, when needed, lowercased once by reindexFind.
	for _, text := range []string{e.Text, e.Title, e.Tool} {
		if !o.matchCase {
			text = strings.ToLower(text)
		}
		if strings.Contains(text, query) {
			return true
		}
	}
	return false
}

func (a *App) setFindOptions(o findOptions) {
	if !a.searching || o.scope > findTools || a.findOptions == o {
		return
	}
	a.findOptions = o
	// New user intent cancels a pending global-result jump. Reindexing never
	// scrolls, unfolds tools, changes the draft, or resumes following.
	a.findTarget = nil
	a.findNotice = ""
	a.findID = ""
	a.reindexFind()
	a.refresh()
}

func (a *App) findOptionsView(c *ui.Context) {
	ui.Row(c).Padding(Space4, Space8, Space4, Space8).Gap(Space8).AlignItems(ui.Center).Radius(RadiusCard).
		Material(a.pal.controlGlass()).Children(func() {
		o := a.findOptions
		sel := ui.SelectBase(c.Key("find-scope"), &o.scope)
		sel.Trigger.Label(S("search.scope")).Grow(1).Padding(Space4, Space8).Radius(RadiusControl).
			MinHeight(a.tapMin()).Material(a.pal.controlGlass()).Children(func() {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, o.scope.String()).FontSize(11).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
				ui.Icon(c, icon("chevron-down")).Size(10, 10).TextColor(a.pal.Text3)
			})
		})
		sel.Popup(func(panel ui.Element) {
			a.popoverSurface(c, panel.Padding(Space4).Radius(RadiusControl).Clip())
			_, h := c.Size()
			ui.Scroll(c.Key("find-scope-options")).MaxHeight(min(float32(220), h/2)).Children(func() {
				for i, label := range findScopeLabels {
					item := sel.Item(findScope(i)).Label(S(label)).Padding(Space8, Space12).Radius(RadiusControl).MinHeight(a.tapMin())
					if item.Highlighted() {
						item.Background(a.pal.Selected)
					}
					item.Children(func() { ui.Text(c, S(label)).FontSize(12).TextColor(a.pal.Text) })
				}
			})
		})
		if sel.Trigger.Changed() {
			a.setFindOptions(o)
		}
		if ui.Checkbox(c.Key("find-match-case"), &o.matchCase, S("search.matchCase")).FontSize(12).MinHeight(a.tapMin()).Changed() {
			a.setFindOptions(o)
		}
	})
}
