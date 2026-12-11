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
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(o.scope.Peek().String()).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon("chevron-down")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3))
			})
		})
		sel.Popup(func(panel ui.Element) {
			// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			panel.Style(style.Padding(Space4), style.Radius(RadiusControl), style.Overflow(style.Clip))
			a.popoverSurface(panel)
			// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
			_, h := windowSize(c)
			// TODO(mygo 1.0): .MaxHeight(min(float32(220), h/2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.ScrollView().Key("find-scope-options").Style(style.MaxHeight(min(float32(220), h/2))).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, label := range findScopeLabels {
					// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
					item := sel.Item(findScope(i)).Label(S(label)).Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.MinHeight(a.tapMin()))
					a.popoverItem(item, false, false)
					item.Children(func() {
						// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S(label)).Style(style.FontSize(12), style.TextColor(a.pal.Text))
					})
				}
			})
		})
		ui.Watch(func() findScope { return o.scope.Get() }, func(v, _ findScope) {
			a.setFindOptions(v, o.matchCase.Peek())
		})
		ui.Checkbox(o.matchCase, S("search.matchCase")).Key("find-match-case").Style(style.FontSize(12), style.MinHeight(a.tapMin()))
		ui.Watch(func() bool { return o.matchCase.Get() }, func(v, _ bool) {
			a.setFindOptions(o.scope.Peek(), v)
		})
	})
}
