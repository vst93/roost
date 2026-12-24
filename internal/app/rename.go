package app

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// renamePanel edits the runtime's own name for one session: a herdr pane label
// or a Hermes conversation title. The name lives in the service, so every
// client sees it and roost keeps no local override; a saved history
// conversation has no runtime to rename and offers no editor.
type renamePanel struct {
	key              core.SessionKey
	text             *ui.Signal[string]
	original, notice string
	busy             bool
	// titled is a Hermes conversation: its title cannot be cleared, while a
	// herdr label can.
	titled bool
}

func (a *App) sessionTitle(s core.Session) string {
	return view.Title(s)
}

// titleForKey is the name a header or a request row shows for a session: the
// runtime's own title, a room's name, or the bare id.
func (a *App) titleForKey(k core.SessionKey) string {
	if s, ok := a.client.Session(k); ok {
		return a.sessionTitle(s)
	}
	if name, ok := a.roomTitle(k); ok {
		return name
	}
	return k.ID
}

func (a *App) sessionRenamer(source core.SourceID) adapter.SessionRenamer {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected || conn.Adapter == nil {
		return nil
	}
	renamer, _ := conn.Adapter.(adapter.SessionRenamer)
	return renamer
}

// renameTitled reports whether this source names conversations as Hermes
// titles (which cannot be cleared) rather than herdr pane labels.
func (a *App) renameTitled(source core.SourceID) bool {
	return a.sourceOf(source).Kind == core.KindHermes
}

// renameCurrent is the name the editor starts from: herdr's manual label (empty
// when the pane falls back to its terminal title), or a Hermes title.
func renameCurrent(s core.Session, titled bool) string {
	if titled {
		return s.Title
	}
	return s.PaneLabel
}

func (a *App) openRename(k core.SessionKey) {
	if a.screen.Get() != ScreenChat || k.Source == "" || k.ID == "" || a.shortcutHelpBlocked() {
		return
	}
	s, ok := a.client.Session(k)
	if !ok || a.sessionRenamer(k.Source) == nil {
		return
	}
	a.shortcutPanel = nil
	titled := a.renameTitled(k.Source)
	current := renameCurrent(s, titled)
	a.renamePanel = &renamePanel{key: k, text: ui.NewSignal(current), original: current, titled: titled}
	a.refresh()
}

func (a *App) closeRename() {
	if a.renamePanel != nil && a.renamePanel.busy {
		return
	}
	a.renamePanel = nil
	a.refresh()
}

func (a *App) saveRename(p *renamePanel) {
	if p == nil || a.renamePanel != p || p.busy {
		return
	}
	s, ok := a.client.Session(p.key)
	if !ok {
		p.notice = "rename.unavailable"
		a.refresh()
		return
	}
	conn, ok := a.client.Conn(p.key.Source)
	if !ok || conn.State != client.StateConnected || conn.Adapter == nil {
		p.notice = "rename.unavailable"
		a.refresh()
		return
	}
	if _, ok := conn.Adapter.(adapter.SessionRenamer); !ok {
		p.notice = "rename.unsupported"
		a.refresh()
		return
	}
	title, err := store.NormalizeTitle(p.text.Get())
	if err != nil {
		p.notice = "rename.invalid"
		a.refresh()
		return
	}
	if p.titled && title == "" {
		p.notice = "rename.emptyTitle"
		a.refresh()
		return
	}
	if title == p.original {
		a.renamePanel = nil
		a.refresh()
		return
	}
	p.busy = true
	p.notice = ""
	a.refresh()
	cl := a.client
	titled := p.titled
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := cl.RenameSession(ctx, s, title)
		a.update(func() {
			if a.client != cl {
				return
			}
			if err != nil {
				if a.renamePanel == p {
					p.busy = false
					p.notice = fmt.Sprintf(S("rename.saveFailed"), err)
					a.refresh()
				}
				return
			}
			if a.renamePanel == p {
				a.renamePanel = nil
			}
			// Show the new name at once; a fresh list still reconciles the
			// row's other fields in the background.
			if cur, ok := cl.Session(p.key); ok {
				applyRename(cl, cur, title, titled)
			}
			a.refresh()
			go func() {
				rctx, rcancel := context.WithTimeout(a.ctx, 15*time.Second)
				defer rcancel()
				_ = cl.Refresh(rctx, s.Source)
			}()
		})
	}()
}

// applyRename folds a successful rename into the client's snapshot so the row
// updates before the next list round trip. A Hermes row takes the title as
// given; a herdr row follows herdr's fallback order when the label is cleared:
// the terminal title first, then the directory name.
func applyRename(cl *client.Client, s core.Session, title string, titled bool) {
	if titled {
		s.Title = title
		cl.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s})
		return
	}
	s.PaneLabel = title
	if title != "" {
		s.Title = title
	} else {
		s.Title = firstNonEmptyString(s.TerminalTitleStripped, s.TerminalTitle, herdrDirName(s.Cwd))
	}
	cl.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s})
}

type renameViewKey struct {
	p       *renamePanel
	notice  string
	busy    bool
	runtime string
	titled  bool
	hasRun  bool
}

func (a *App) renameView() {
	ui.DynamicOn(func() renameViewKey {
		a.rev.Get()
		p := a.renamePanel
		if p == nil {
			return renameViewKey{}
		}
		k := renameViewKey{p: p, notice: p.notice, busy: p.busy, titled: p.titled}
		if s, ok := a.client.Session(p.key); ok {
			k.runtime = view.Title(s)
			k.hasRun = true
		}
		return k
	}, func(k renameViewKey) {
		p := k.p
		if p == nil {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(style.Width(min(float32(560), w-32)), style.MaxHeight(h-32), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("rename.title")).Children(func() {
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
						ui.Text(S("rename.title")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
						a.button(S("settings.cancel")).Disabled(k.busy).OnClick(func() {
							a.closeRename()
						})
					})
					ui.Text(localSessionLabel(p.key)+" · "+a.sourceName(p.key.Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(2))
					if k.hasRun {
						ui.Textf(S("rename.runtime"), k.runtime).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.MaxLines(2))
					}
					hint := S("rename.hintLabel")
					if k.titled {
						hint = S("rename.hintTitle")
					}
					ui.Text(hint).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
					in := a.dialogInput(p.text)
					in.Placeholder(S("rename.field"))
					in.Label(S("rename.field")).AutoFocus()
					in.Element = in.Element.Style(style.Width(style.Fill))
					if k.notice != "" {
						ui.Text(S(k.notice)).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
					}
					ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
						if !k.titled {
							a.button(S("rename.reset")).Disabled(k.busy).OnClick(func() {
								p.text.Set("")
								p.notice = ""
								a.refresh()
							})
							ui.Spacer()
						}
						label := S("settings.save")
						if k.busy {
							label = S("rename.saving")
						}
						a.primaryButton(label).Disabled(k.busy).OnClick(func() {
							a.saveRename(p)
						})
					})
				})
			})
			close := func() {
				if a.renamePanel != nil && a.renamePanel.busy {
					return
				}
				a.renamePanel = nil
				a.refresh()
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
