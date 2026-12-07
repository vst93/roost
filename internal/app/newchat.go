package app

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// A new session is the one write that is not a reply, so it is asked for
// explicitly: a small panel, a source to start it on, a directory, and
// optionally the first thing to say. It is offered only where a source says it
// can create one, which is why the entry is drawn from the capability set and
// not from the kind.

type newChatState struct {
	open  bool
	title string
	cwd   string
	text  string
	// src is the connection to start it on, chosen when there is more than
	// one that can.
	src core.SourceID
	// sources is what the panel offers, read when it opens so it does not
	// change under the pointer.
	sources []core.Source
	// err is a failure, shown in the panel rather than as a toast: the person
	// is looking at it.
	err error
	// busy is true while the runtime is starting the session.
	busy bool
}

// openNewChat shows the panel, on the source of the open session when that one
// can create, else the first that can.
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
	if a.hasSel {
		for _, s := range sources {
			if s.ID == a.selected.Source {
				chosen = s.ID
			}
		}
	}
	cwd := ""
	if s, ok := a.session(); ok && a.sessionInventoryKind(s) != inventoryHerdr {
		cwd = s.Cwd
	}
	a.newChat = newChatState{open: true, sources: sources, src: chosen, cwd: cwd}
	a.refresh()
}

func (a *App) closeNewChat() {
	a.newChat = newChatState{}
	a.refresh()
}

// startNewChat asks the chosen source for a session, and opens it when it is
// there.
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
		s, err := cl.Create(ctx, st.src, adapter.CreateOptions{
			Title: strings.TrimSpace(st.title),
			Cwd:   strings.TrimSpace(st.cwd),
			Text:  strings.TrimSpace(st.text),
		})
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
				a.composer = s.UnsentPrompt
				a.saveDraft()
				a.toastErr(S("new.firstUnsent"))
			}
		})
		if err == nil {
			_ = cl.Refresh(ctx, s.Source)
		}
	}()
}

// newChatView draws the panel.
func (a *App) newChatView(c *ui.Context) {
	if !a.newChat.open {
		return
	}
	ui.Overlay(c, func() {
		back := a.overlayBack(c)
		back.Children(func() {
			a.newChatPanel(c, back)
		})
	})
}

func (a *App) newChatPanel(c *ui.Context, back ui.Element) {
	w, _ := c.Size()
	panel := a.overlaySurface(c, ui.Column(c).Width(min(560, w-2*Space16)).Padding(Space24, Space24).Radius(RadiusPanel).Gap(Space12)).
		Role(ui.RoleDialog).Label(S("new.title"))
	panel.Children(func() {
		ui.Text(c, S("new.title")).FontSize(15).Bold().TextColor(a.pal.Text)

		if len(a.newChat.sources) > 1 {
			ui.Column(c).Gap(Space4).Children(func() {
				a.label(c, S("new.source"), a.pal.Text3)
				idx := 0
				names := make([]string, len(a.newChat.sources))
				for i, s := range a.newChat.sources {
					names[i] = view.SourceLabel(s)
					if s.ID == a.newChat.src {
						idx = i
					}
				}
				if a.glassSegmented(c, &idx, names...).Changed() && idx < len(a.newChat.sources) {
					a.newChat.src = a.newChat.sources[idx].ID
				}
			})
		}

		ui.Column(c).Gap(Space4).Children(func() {
			a.label(c, S("new.cwd"), a.pal.Text3)
			a.dialogInput(c, &a.newChat.cwd).Placeholder(S("new.cwdHint")).Grow(1)
		})
		ui.Column(c).Gap(Space4).Children(func() {
			a.label(c, S("new.first"), a.pal.Text3)
			in := a.textArea(c, &a.newChat.text).Lines(2, 5).MaxHeight(120)
			in.Placeholder(S("new.firstHint"))
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
					a.newChat.text = k.Text()
					a.startNewChat()
					return true
				}
				return false
			})
		})

		if a.newChat.err != nil {
			ui.Text(c, a.newChat.err.Error()).FontSize(12).TextColor(a.pal.Blocked)
		}
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			if a.newChat.busy {
				ui.Spinner(c)
			}
			ui.Spacer(c)
			if a.button(c, S("settings.cancel")).Clicked() {
				a.closeNewChat()
			}
			if a.primaryButton(c, S("new.start")).Disabled(a.newChat.busy).Clicked() {
				a.startNewChat()
			}
		})
	})
	if back.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
		a.closeNewChat()
	}
}
