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
	key                    core.SessionKey
	text                    *ui.Signal[string]
	original, notice         string
	stale                  bool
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
	if a.screen != ScreenChat || k.Source == "" || k.ID == "" || a.shortcutHelpBlocked() {
		return
	}
	if _, ok := a.client.Session(k); !ok {
		return
	}
	a.shortcutPanel = nil
	current := a.local.Get(k).Title
	a.titlePanel = &localTitlePanel{key: k, text: ui.NewSignal(current), original: current}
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
	if err := a.local.SetTitle(p.key, p.original, p.text.Get()); err != nil {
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
func (a *App) localTitleView() {
	c := ui.Current()
	p := a.titlePanel
	if p == nil {
		return
	}
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := windowSize(c)
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			// TODO(mygo 1.0): .Width(min(float32(560), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .MaxHeight(h - 32) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel = a.overlaySurface(ui.Column().Style(style.Width(min(float32(560), w-32)), style.MaxHeight(h-32), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("localTitle.title")).Children(func() {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("localTitle.title")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
					a.button(S("settings.cancel")).OnClick(func() {
						a.closeLocalTitle()
					})
				})
				// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(localSessionLabel(p.key)+" · "+a.sourceName(p.key.Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(2))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s, ok := a.client.Session(p.key); ok {
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf(S("localTitle.runtime"), view.Title(s)).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.MaxLines(2))
				}
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(S("localTitle.hint")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
				// TODO(mygo 1.0): dialogInput no longer takes a context: give the key to the element it makes with .Key
				in := a.dialogInput(p.text)
				in.Placeholder(S("localTitle.field"))
				in.Label(S("localTitle.field")).AutoFocus()
				in.Element = in.Element.Style(style.Width(style.Fill))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p.notice != "" {
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S(p.notice)).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.local.Err() != nil {
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("localTitle.unreadable")).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
				}
				ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
					// TODO(mygo 1.0): this handler changes p.text.Get(), p.notice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					a.button(S("localTitle.reset")).Disabled(a.local.Err() != nil).OnClick(func() {
						p.text.Set("")
						p.notice = ""
					})
					ui.Spacer()
					a.primaryButton(S("settings.save")).Disabled(a.local.Err() != nil).OnClick(func() {
						a.saveLocalTitle(p)
					})
				})
			})
		})
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		close := func() {
			a.closeLocalTitle()
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
