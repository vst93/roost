package app

import (
	"strings"

	"github.com/egoist/mygo/style"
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
	scope     *ui.Signal[findScope]
	matchCase *ui.Signal[bool]
}

func newFindOptions() findOptions {
	return findOptions{scope: ui.NewSignal(findAll), matchCase: ui.NewSignal(false)}
}

// resetFindOptions puts the options back to the defaults they open with. The
// signals are kept, not replaced: a control drawn earlier is still bound to
// them, and a fresh pair would leave it reading an option nobody chooses.
func (a *App) resetFindOptions() {
	if a.findOptions.scope == nil {
		a.findOptions = newFindOptions()
		return
	}
	a.findOptions.scope.Set(findAll)
	a.findOptions.matchCase.Set(false)
}

func (o findOptions) matches(e core.Event, query string) bool {
	if query == "" {
		return false
	}
	switch o.scope.Get() {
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
		if !o.matchCase.Get() {
			text = strings.ToLower(text)
		}
		if strings.Contains(text, query) {
			return true
		}
	}
	return false
}

func (a *App) setFindOptions(scope findScope, matchCase bool) {
	if !a.searching.Get() || scope > findTools {
		return
	}
	o := a.findOptions
	o.scope.Set(scope)
	o.matchCase.Set(matchCase)
	// New user intent cancels a pending global-result jump. Reindexing never
	// scrolls, unfolds tools, changes the draft, or resumes following.
	a.findTarget = nil
	a.findNotice = ""
	a.findID = ""
	a.reindexFind()
	a.refresh()
}

func (a *App) findOptionsView() {
	c := ui.Current()
	ui.Row().Style(style.Padding(Space4, Space8, Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusCard)).
		Material(a.pal.controlGlass()).Children(func() {
		o := a.findOptions
		sel := ui.SelectBase(o.scope)
		sel.Trigger.Label(S("search.scope")).Style(style.Grow(1), style.Padding(Space4, Space8), style.Radius(RadiusControl), style.MinHeight(a.tapMin())).Material(a.pal.controlGlass()).Children(func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Text(o.scope.Peek().String()).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
				ui.Icon(icon("chevron-down")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3))
			})
		})
		sel.Popup(func(panel ui.Element) {
			panel.Style(style.Padding(Space4), style.Radius(RadiusControl), style.Overflow(style.Clip))
			a.popoverSurface(panel)
			_, h := windowSize(c)
			ui.ScrollView().Key("find-scope-options").Style(style.MaxHeight(min(float32(220), h/2))).Children(func() {
				for i, label := range findScopeLabels {
					item := sel.Item(findScope(i)).Label(S(label)).Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.MinHeight(a.tapMin()))
					a.popoverItem(item, false, false)
					item.Children(func() {
						ui.Text(S(label)).Style(style.FontSize(12), style.TextColor(a.pal.Text))
					})
				}
			})
		})
		// Both watches run once as they are made, with the value the bar
		// opened with: that run is not a choice, and applying it would drop
		// the match the bar arrived on.
		madeScope := o.scope.Peek()
		ui.Watch(func() findScope { return o.scope.Get() }, func(v, _ findScope) {
			if v == madeScope {
				return
			}
			madeScope = v
			a.setFindOptions(v, o.matchCase.Peek())
		})
		ui.Checkbox(o.matchCase, S("search.matchCase")).Key("find-match-case").Style(style.FontSize(12), style.MinHeight(a.tapMin()))
		madeCase := o.matchCase.Peek()
		ui.Watch(func() bool { return o.matchCase.Get() }, func(v, _ bool) {
			if v == madeCase {
				return
			}
			madeCase = v
			a.setFindOptions(o.scope.Peek(), v)
		})
	})
}
