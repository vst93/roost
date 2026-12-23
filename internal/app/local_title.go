package app

import (
	"errors"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

type localTitlePanel struct {
	key              core.SessionKey
	text             *ui.Signal[string]
	original, notice string
	stale            bool
}

func (a *App) sessionTitle(s core.Session) string {
	return view.TitleWithLocal(s, a.local.Get(s.Key()).Title)
}
func (a *App) titleForKey(k core.SessionKey) string {
	if s, ok := a.client.Session(k); ok {
		return a.sessionTitle(s)
	}
	if name, ok := a.roomTitle(k); ok {
		return name
	}
	if title := a.local.Get(k).Title; title != "" {
		return title
	}
	return k.ID
}
func (a *App) openLocalTitle(k core.SessionKey) {
	if a.screen.Get() != ScreenChat || k.Source == "" || k.ID == "" || a.shortcutHelpBlocked() {
		return
	}
	if _, ok := a.client.Session(k); !ok {
		return
	}
	a.paneLabelPanel = nil
	a.shortcutPanel = nil
	current := a.local.Get(k).Title
	a.titlePanel = &localTitlePanel{key: k, text: ui.NewSignal(current), original: current}
	a.refresh()
}
func (a *App) closeLocalTitle() {
	a.titlePanel = nil
	a.refresh()
}
func (a *App) saveLocalTitle(p *localTitlePanel) {
	if p == nil || a.titlePanel != p {
		return
	}
	if p.stale {
		p.notice = "localTitle.changed"
		a.refresh()
		return
	}
	if err := a.local.SetTitle(p.key, p.original, p.text.Get()); err != nil {
		p.notice = "localTitle.saveFailed"
		switch {
		case errors.Is(err, store.ErrLocalTitle):
			p.notice = "localTitle.invalid"
		case errors.Is(err, store.ErrLocalTitleChanged):
			p.notice = "localTitle.changed"
			p.stale = true
		}
		a.refresh()
		return
	}
	a.closeLocalTitle()
}

type localTitleViewKey struct {
	p          *localTitlePanel
	notice     string
	localErr   bool
	runtime    string
	hasRuntime bool
}

func (a *App) localTitleView() {
	ui.DynamicOn(func() localTitleViewKey {
		a.rev.Get()
		p := a.titlePanel
		if p == nil {
			return localTitleViewKey{}
		}
		k := localTitleViewKey{p: p, notice: p.notice, localErr: a.local.Err() != nil}
		if s, ok := a.client.Session(p.key); ok {
			k.runtime = view.Title(s)
			k.hasRuntime = true
		}
		return k
	}, func(k localTitleViewKey) {
		p := k.p
		if p == nil {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(style.Width(min(float32(560), w-32)), style.MaxHeight(h-32), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("localTitle.title")).Children(func() {
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
						ui.Text(S("localTitle.title")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
						a.button(S("settings.cancel")).OnClick(func() {
							a.closeLocalTitle()
						})
					})
					ui.Text(localSessionLabel(p.key)+" · "+a.sourceName(p.key.Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(2))
					if k.hasRuntime {
						ui.Textf(S("localTitle.runtime"), k.runtime).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.MaxLines(2))
					}
					ui.Text(S("localTitle.hint")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
					in := a.dialogInput(p.text)
					in.Placeholder(S("localTitle.field"))
					in.Label(S("localTitle.field")).AutoFocus()
					in.Element = in.Element.Style(style.Width(style.Fill))
					if k.notice != "" {
						ui.Text(S(k.notice)).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
					}
					if k.localErr {
						ui.Text(S("localTitle.unreadable")).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
					}
					ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
						a.button(S("localTitle.reset")).Disabled(k.localErr).OnClick(func() {
							p.text.Set("")
							p.notice = ""
							a.refresh()
						})
						ui.Spacer()
						a.primaryButton(S("settings.save")).Disabled(k.localErr).OnClick(func() {
							a.saveLocalTitle(p)
						})
					})
				})
			})
			close := func() {
				a.closeLocalTitle()
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
