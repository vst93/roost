package app

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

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
	query  string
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
	a.requestPanel = &requestPanel{}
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
func (a *App) requestsView(c *ui.Context) {
	p := a.requestPanel
	if p == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := a.overlayBack(c)
		var panel ui.Element
		back.Children(func() {
			panel = a.overlaySurface(c, ui.Column(c).Width(min(float32(640), w-32)).Height(min(float32(650), h-32)).Padding(Space16).Gap(Space12).Radius(RadiusPanel)).Role(ui.RoleDialog).Label(S("requests.title")).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("requests.title")).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if a.button(c, S("settings.done")).Clicked() {
						a.requestPanel = nil
					}
				})
				if p.detail != nil {
					a.requestDetailView(c, p, p.detail)
					return
				}
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Radius(RadiusCard).Material(a.pal.controlGlass()).Padding(Space4, Space8).Children(func() {
					ui.Icon(c, icon("search")).Size(15, 15).TextColor(a.pal.AccentText)
					a.dialogInput(c.Key("request-filter"), &p.query).Label(S("requests.filter")).Placeholder(S("requests.filter")).AutoFocus().FillWidth()
				})
				ui.Text(c, S("requests.hint")).FontSize(11).TextColor(a.pal.Text3).Padding(0, Space4)
				items := a.pendingRequests(p.query)
				ui.Text(c, fmt.Sprintf(S("requests.shown"), len(items), len(a.client.Asks()))).FontSize(11).TextColor(a.pal.Text2)
				ui.Scroll(c.Key("request-inventory")).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Gap(Space12).FillWidth().Children(func() {
						if len(items) == 0 {
							ui.Text(c, S("requests.empty")).FontSize(12).TextColor(a.pal.Text3)
						}
						for _, ask := range items {
							ui.Column(c.Key(ask.Key())).Gap(Space8).Padding(Space12).Radius(RadiusCard).Material(a.pal.controlGlass()).Children(func() {
								ui.Text(c, a.titleForKey(requestSession(ask))).FontSize(13).TextColor(a.pal.Text).MaxLines(1)
								ui.Text(c, localSessionLabel(requestSession(ask))+" · "+ask.ID).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
								ui.Text(c, S(requestKind(ask))+" · "+view.AskTitle(ask)).FontSize(12).TextColor(a.pal.Text2).MaxLines(2)
								ui.Row(c).Justify(ui.End).Children(func() {
									if a.button(c, S("requests.review")).Label(fmt.Sprintf(S("requests.reviewLabel"), localSessionLabel(requestSession(ask)), ask.ID)).FontSize(11).Clicked() {
										a.inspectRequest(p, ask)
									}
								})
							})
						}
					})
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			a.dismissRequestLayer()
		}
	})
}
func (a *App) requestDetailView(c *ui.Context, p *requestPanel, d *requestSnapshot) {
	current := a.currentRequest(d)
	ask := d.ask
	k := requestSession(ask)
	ui.Text(c, localSessionLabel(k)+" · "+ask.ID).FontSize(12).Bold().TextColor(a.pal.Text).MaxLines(2)
	ui.Text(c, S(requestKind(ask))+" · "+a.sourceName(k.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
	ui.Scroll(c.Key(struct {
		Key  core.AskKey
		Part string
	}{ask.Key(), "request-body"})).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Gap(Space8).FillWidth().Children(func() {
			ui.Text(c, view.AskTitle(ask)).FontSize(13).TextColor(a.pal.Text).Selectable()
			if ask.Body != "" && ask.Body != ask.Title {
				ui.Text(c, ask.Body).FontSize(12).TextColor(a.pal.Text2).Selectable()
			}
			if ask.Question != "" && ask.Question != ask.Title && ask.Question != ask.Body {
				ui.Text(c, ask.Question).FontSize(12).TextColor(a.pal.Text2).Selectable()
			}
			for _, q := range ask.Questions {
				ui.Text(c, q.Question).FontSize(12).TextColor(a.pal.Text2).Selectable()
				for _, opt := range q.Options {
					ui.Text(c, "• "+opt).FontSize(12).TextColor(a.pal.Text2)
				}
			}
			for _, opt := range ask.Options {
				ui.Text(c, "• "+opt.Label).FontSize(12).TextColor(a.pal.Text2)
			}
		})
	})
	if !current {
		ui.Text(c, S("requests.changed")).FontSize(11).TextColor(a.pal.Blocked)
	}
	_, listed := a.client.Session(k)
	if !listed {
		ui.Text(c, S("requests.unlisted")).FontSize(11).TextColor(a.pal.Text2)
	} else if !a.connected(k) {
		ui.Text(c, S("requests.offline")).FontSize(11).TextColor(a.pal.Text2)
	}
	if d.notice != "" {
		ui.Text(c, S(d.notice)).FontSize(11).TextColor(a.pal.Blocked)
	}
	ui.Text(c, S("requests.openHint")).FontSize(11).TextColor(a.pal.Text3)
	ui.Row(c).Gap(Space8).Wrap().Children(func() {
		if a.button(c, S("requests.back")).Clicked() {
			p.detail = nil
		}
		if a.button(c, S("requests.open")).Disabled(!current || !listed).Clicked() {
			a.openRequestConversation(p, d)
		}
	})
}
