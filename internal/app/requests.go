package app

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

type requestSnapshot struct {
	ask    core.Ask
	stale  bool
	notice string
}
type requestPanel struct {
	query  *ui.Signal[string]
	detail *requestSnapshot
}

func copyRequest(a core.Ask) core.Ask {
	a.Options = slices.Clone(a.Options)
	a.Questions = slices.Clone(a.Questions)
	for i := range a.Questions {
		a.Questions[i].Options = slices.Clone(a.Questions[i].Options)
		a.Questions[i].OptionLabels = slices.Clone(a.Questions[i].OptionLabels)
	}
	return a
}
func requestKind(a core.Ask) string {
	switch a.Kind {
	case core.AskApproval:
		return "requests.approval"
	case core.AskClarify:
		return "requests.clarify"
	case core.AskSecret:
		return "requests.secret"
	default:
		return "requests.other"
	}
}
func requestSession(a core.Ask) core.SessionKey {
	return core.SessionKey{Source: a.Source, ID: a.Session}
}

// Only requests already received by this client. Never fetch, inspect an answer
// holder, persist request content, or treat offline/unloaded sources as complete.
func (a *App) pendingRequests(query string) []core.Ask {
	query = strings.ToLower(strings.TrimSpace(query))
	var out []core.Ask
	for _, ask := range a.client.Asks() {
		k := requestSession(ask)
		hay := localSessionLabel(k) + " " + a.sourceName(k.Source) + " " + a.titleForKey(k) + " " + ask.ID + " " + S(requestKind(ask)) + " " + view.AskTitle(ask) + " " + ask.Body + " " + ask.Question
		for _, q := range ask.Questions {
			hay += " " + q.Question
		}
		if query == "" || strings.Contains(strings.ToLower(hay), query) {
			out = append(out, copyRequest(ask))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if !x.At.Equal(y.At) {
			return x.At.Before(y.At)
		}
		if x.Source != y.Source {
			return x.Source < y.Source
		}
		if x.Session != y.Session {
			return x.Session < y.Session
		}
		return x.ID < y.ID
	})
	return out
}
func (a *App) openRequests() {
	if a.screen != ScreenChat || a.navigationBlocked() {
		return
	}
	a.requestReveal = nil
	a.requestPanel = &requestPanel{query: ui.NewSignal("")}
	a.findTarget = nil
	a.refresh()
}
func (a *App) dismissRequestLayer() {
	if a.requestPanel == nil {
		return
	}
	if a.requestPanel.detail != nil {
		a.requestPanel.detail = nil
	} else {
		a.requestPanel = nil
	}
	a.refresh()
}
func (a *App) currentRequest(d *requestSnapshot) bool {
	if d == nil || d.stale {
		return false
	}
	for _, ask := range a.client.Asks() {
		if ask.Key() == d.ask.Key() {
			if reflect.DeepEqual(ask, d.ask) {
				return true
			}
			break
		}
	}
	d.stale = true
	return false
}
func (a *App) inspectRequest(p *requestPanel, ask core.Ask) {
	if p == nil || a.requestPanel != p {
		return
	}
	d := &requestSnapshot{ask: copyRequest(ask)}
	p.detail = d
	a.currentRequest(d)
	a.refresh()
}
func (a *App) openRequestConversation(p *requestPanel, d *requestSnapshot) {
	if p == nil || a.requestPanel != p || d == nil || p.detail != d || !a.currentRequest(d) {
		return
	}
	k := requestSession(d.ask)
	if _, ok := a.client.Session(k); !ok {
		d.notice = "requests.unlisted"
		return
	}
	if !a.persistDraft() {
		d.notice = "drafts.switchFailed"
		return
	}
	a.open(k)
	if !a.hasSel || a.selected != k {
		a.requestPanel = p
		d.notice = "drafts.switchFailed"
		return
	}
	a.requestPanel = nil
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.termOpen = false
	// The next frame may reveal this exact, already-received request. It never
	// waits for a transcript, focuses an input, or authorizes an answer.
	ask := copyRequest(d.ask)
	a.requestReveal = &ask
	a.refresh()
}
func (a *App) requestsView() {
	c := ui.Current()
	p := a.requestPanel
	if p == nil {
		return
	}
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := windowSize(c)
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			// TODO(mygo 1.0): .Width(min(float32(640), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(min(float32(650), h-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(650), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("requests.title")).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("requests.title")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
					// TODO(mygo 1.0): this handler changes a.requestPanel, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					a.button(S("settings.done")).OnClick(func() {
						a.requestPanel = nil
					})
				})
				if p.detail != nil {
					a.requestDetailView(p, p.detail)
					return
				}
				a.panelSearch(ui.Row().Key("request-filter").Style(s.NoShrink(true)), p.query, S("requests.filter"), S("requests.filter")).AutoFocus()
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(S("requests.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
				items := a.pendingRequests(p.query.Get())
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf(S("requests.shown"), len(items), len(a.client.Asks())).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				ui.ScrollView().Key("request-inventory").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(items) == 0 {
							// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(S("requests.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
						}
						// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						for _, ask := range items {
							ui.Column().Key(ask.Key()).Style(s.Gap(Space8), s.Padding(Space12)).Children(func() {
								// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(a.titleForKey(requestSession(ask))).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1))
								// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(localSessionLabel(requestSession(ask))+" · "+ask.ID).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
								// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(S(requestKind(ask))+" · "+view.AskTitle(ask)).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(2))
								ui.Row().Style(s.Justify(s.End)).Children(func() {
									a.button(S("requests.review")).Label(fmt.Sprintf(S("requests.reviewLabel"), localSessionLabel(requestSession(ask)), ask.ID)).Style(s.FontSize(11)).OnClick(func() {
										a.inspectRequest(p, ask)
									})
								})
							})
						}
					})
				})
			})
		})
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		close := func() {
			a.dismissRequestLayer()
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
func (a *App) requestDetailView(p *requestPanel, d *requestSnapshot) {
	current := a.currentRequest(d)
	ask := d.ask
	k := requestSession(ask)
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(localSessionLabel(k)+" · "+ask.ID).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.MaxLines(2))
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(S(requestKind(ask))+" · "+a.sourceName(k.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
	ui.ScrollView().Key(struct {
		Key  core.AskKey
		Part string
	}{ask.Key(), "request-body"}).Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
			// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(view.AskTitle(ask)).Style(s.FontSize(13), s.TextColor(a.pal.Text)).Selectable()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ask.Body != "" && ask.Body != ask.Title {
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(ask.Body).Style(s.FontSize(12), s.TextColor(a.pal.Text2)).Selectable()
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ask.Question != "" && ask.Question != ask.Title && ask.Question != ask.Body {
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(ask.Question).Style(s.FontSize(12), s.TextColor(a.pal.Text2)).Selectable()
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, q := range ask.Questions {
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(q.Question).Style(s.FontSize(12), s.TextColor(a.pal.Text2)).Selectable()
				for _, opt := range q.Options {
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("• "+opt).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
				}
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, opt := range ask.Options {
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("• "+opt.Label).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
			}
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !current {
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("requests.changed")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
	}
	_, listed := a.client.Session(k)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !listed {
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("requests.unlisted")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
	} else if !a.connected(k) {
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("requests.offline")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.notice != "" {
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S(d.notice)).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
	}
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(S("requests.openHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
		// TODO(mygo 1.0): this handler changes p.detail, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		a.button(S("requests.back")).OnClick(func() {
			p.detail = nil
		})
		a.button(S("requests.open")).Disabled(!current || !listed).OnClick(func() {
			a.openRequestConversation(p, d)
		})
	})
}
