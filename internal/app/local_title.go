package app

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

type localTitlePanel struct {
	key                    core.SessionKey
	text, original, notice string
	stale                  bool
}

func (a *App) sessionTitle(s core.Session) string {
	return view.TitleWithLocal(s, a.local.Get(s.Key()).Title)
}
func (a *App) titleForKey(k core.SessionKey) string {
	if s, ok := a.client.Session(k); ok {
		return a.sessionTitle(s)
	}
	if title := a.local.Get(k).Title; title != "" {
		return title
	}
	return k.ID
}
func (a *App) openLocalTitle(k core.SessionKey) {
	if a.screen != ScreenChat || k.Source == "" || k.ID == "" || a.shortcutHelpBlocked() {
		return
	}
	if _, ok := a.client.Session(k); !ok {
		return
	}
	a.shortcutPanel = nil
	current := a.local.Get(k).Title
	a.titlePanel = &localTitlePanel{key: k, text: current, original: current}
	a.refresh()
}
func (a *App) closeLocalTitle() { a.titlePanel = nil; a.refresh() }
func (a *App) saveLocalTitle(p *localTitlePanel) {
	if p == nil || a.titlePanel != p {
		return
	}
	if p.stale {
		p.notice = "localTitle.changed"
		return
	}
	if err := a.local.SetTitle(p.key, p.original, p.text); err != nil {
		p.notice = "localTitle.saveFailed"
		switch {
		case errors.Is(err, store.ErrLocalTitle):
			p.notice = "localTitle.invalid"
		case errors.Is(err, store.ErrLocalTitleChanged):
			p.notice = "localTitle.changed"
			p.stale = true
		}
		return
	}
	a.closeLocalTitle()
}
func (a *App) localTitleView(c *ui.Context) {
	p := a.titlePanel
	if p == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Modal().Background(ui.RGBA(0, 0, 0, .55))
		back.Children(func() {
			a.overlaySurface(c, ui.Column(c).Width(min(float32(560), w-32)).MaxHeight(h-32).Padding(16).Gap(Space12).Radius(RadiusPanel)).Border(1, a.pal.Hairline).Role(ui.RoleDialog).Label(S("localTitle.title")).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("localTitle.title")).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, S("settings.cancel")).Clicked() {
						a.closeLocalTitle()
					}
				})
				ui.Text(c, localSessionLabel(p.key)+" · "+a.sourceName(p.key.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
				if s, ok := a.client.Session(p.key); ok {
					ui.Text(c, fmt.Sprintf(S("localTitle.runtime"), view.Title(s))).FontSize(12).TextColor(a.pal.Text2).MaxLines(2)
				}
				ui.Text(c, S("localTitle.hint")).FontSize(12).TextColor(a.pal.Text3)
				ui.TextInput(c.Key(struct {
					Name   string
					Target core.SessionKey
				}{"local-title", p.key}), &p.text).Label(S("localTitle.field")).Placeholder(S("localTitle.field")).AutoFocus().FillWidth()
				if p.notice != "" {
					ui.Text(c, S(p.notice)).FontSize(12).TextColor(a.pal.Blocked)
				}
				if a.local.Err() != nil {
					ui.Text(c, S("localTitle.unreadable")).FontSize(12).TextColor(a.pal.Blocked)
				}
				ui.Row(c).Gap(Space8).Wrap().Children(func() {
					if ui.Button(c, S("localTitle.reset")).Disabled(a.local.Err() != nil).Clicked() {
						p.text = ""
						p.notice = ""
					}
					ui.Spacer(c)
					if ui.PrimaryButton(c, S("settings.save")).Disabled(a.local.Err() != nil).Clicked() {
						a.saveLocalTitle(p)
					}
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) {
			a.closeLocalTitle()
		}
	})
}
