package app

import (
	"context"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"strings"
	"time"
)

type newChatState struct {
	open    bool
	title   string
	cwd     *ui.Signal[string]
	text    *ui.Signal[string]
	src     core.SourceID
	sources []core. // A new session is the one write that is not a reply, so it is asked for
		// explicitly: a small panel, a source to start it on, a directory, and
		// optionally the first thing to say. It is offered only where a source says it
		// can create one, which is why the entry is drawn from the capability set and
		// not from the kind.
		// src is the connection to start it on, chosen when there is more than
		// one that can.
		// sources is what the panel offers, read when it opens so it does not
		// change under the pointer.
		// err is a failure, shown in the panel rather than as a toast: the person
		// is looking at it.
		// busy is true while the runtime is starting the session.
		// openNewChat shows the panel, on the source of the open session when that one
		// can create, else the first that can.
		// startNewChat asks the chosen source for a session, and opens it when it is
		// there.
		// newChatView draws the panel.
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): .Width(min(560, w-2*Space16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		Source
	err  error
	busy bool
}

func (a *App) openNewChat() {
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return
	}
	sources := a.client.Creatable()
	if len(sources) == 0 {
		a.toastErr(S("new.none"))
		return
	}
	chosen := sources[0].ID
	if a.hasSel.Get() {
		for _, s := range sources {
			if s.ID == a.selected.Get().Source {
				chosen = s.ID
			}
		}
	}
	cwd := ""
	if s, ok := a.session(); ok && a.sessionInventoryKind(s) != inventoryHerdr {
		cwd = s.Cwd
	}
	a.newChat = newChatState{open: true, sources: sources, src: chosen, cwd: ui.NewSignal(cwd), text: ui.NewSignal("")}
	a.refresh()
}
func (a *App) closeNewChat() {
	a.newChat = newChatState{cwd: ui.NewSignal(""), text: ui.NewSignal("")}
	a.refresh()
}
func (a *App) startNewChat() {
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return
	}
	st := a.newChat
	if st.busy {
		return
	}
	a.newChat.busy = true
	a.newChat.err = nil
	cl := a.client
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		s, err := cl.Create(ctx, st.src, adapter.CreateOptions{Title: strings.TrimSpace(st.title), Cwd: strings.TrimSpace(st.cwd.Get()), Text: strings.TrimSpace(st.text.Get())})
		a.update(func() {
			if a.client != cl {
				return
			}
			a.newChat.busy = false
			if err != nil {
				a.newChat.err = err
				return
			}
			a.closeNewChat()
			a.open(core.SessionKey{Source: s.Source, ID: s.ID})
			if s.UnsentPrompt != "" {
				a.composer.Set(s.UnsentPrompt)
				a.saveDraft()
				a.toastErr(S("new.firstUnsent"))
			}
		})
		if err == nil {
			_ = cl.Refresh(ctx, s.Source)
		}
	}()
}
func (a *App) newChatView() {
	if !a.newChat.open {
		return
	}
	ui.Overlay(func() {
		back := a.overlayBack()
		back.Children(func() {
			a.newChatPanel(back)
		})
	})
}
func (a *App) newChatPanel(back ui.Element) {
	c := ui.Current()
	w, _ := windowSize(c)
	panel := a.overlaySurface(ui.Column().Style(style.Width(min(560, w-2*Space16)), style.Padding(Space24, Space24), style.Radius(RadiusPanel), style.Gap(Space12))).Role(ui.RoleDialog).Label(S("new.title"))
	panel.Children(func() {
		ui.Text(S("new.title")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
		if len(a.newChat.sources) > 1 {
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				a.label(S("new.source"), a.pal.Text3)
				idx := 0
				names := make([]string, len(a.newChat.sources))
				for i, s := range a.newChat.sources {
					names[i] = view.SourceLabel(s)
					if s.ID == a.newChat.src {
						idx = i
					}
				}
				sig := ui.NewSignal(idx)
				a.glassSegmented(sig, func(v int) {
					if v >= 0 && v < len(a.newChat.sources) {
						a.newChat.src = a.newChat.sources[v].ID
					}
				}, names...)
			})
		}
		ui.Column().Style(style.Gap(Space4)).Children(func() {
			a.label(S("new.cwd"), a.pal.Text3)
			a.dialogInput(a.newChat.cwd).Placeholder(S("new.cwdHint")).Style(style.Grow(1))
		})
		ui.Column().Style(style.Gap(Space4)).Children(func() {
			a.label(S("new.first"), a.pal.Text3)
			in := a.textArea(a.newChat.text)
			in.Lines(2, 5).Placeholder(S("new.firstHint"))
			in.Element = in.Element.Style(style.MaxHeight(120))
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
					a.newChat.text.Set(k.Text())
					a.startNewChat()
					return true
				}
				return false
			})
		})
		if a.newChat.err != nil {
			ui.Text(a.newChat.err.Error()).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
		}
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			if a.newChat.busy {
				ui.Spinner()
			}
			ui.Spacer()
			a.button(S("settings.cancel")).OnClick(func() {
				a.closeNewChat()
			})
			a.primaryButton(S("new.start")).Disabled(a.newChat.busy).OnClick(func() {
				a.startNewChat()
			})
		})
	})
	close := func() {
		a.closeNewChat()
	}
	back.OverlayShortcut(0, ui.KeyEscape, close)
	panel.OnPressOutside(close)
}
