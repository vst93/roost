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

// paneLabelPanel edits herdr's own label for one pane. It is a runtime rename,
// separate from localTitlePanel which only changes what this window shows.
type paneLabelPanel struct {
	key              core.SessionKey
	text             *ui.Signal[string]
	original, notice string
	busy             bool
}

func (a *App) paneRenamer(source core.SourceID) adapter.PaneRenamer {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected || conn.Adapter == nil {
		return nil
	}
	renamer, _ := conn.Adapter.(adapter.PaneRenamer)
	return renamer
}

func (a *App) openPaneLabel(k core.SessionKey) {
	if a.screen.Get() != ScreenChat || k.Source == "" || k.ID == "" || a.shortcutHelpBlocked() {
		return
	}
	s, ok := a.client.Session(k)
	if !ok || a.paneRenamer(k.Source) == nil {
		return
	}
	a.titlePanel = nil
	a.shortcutPanel = nil
	// The editor edits the runtime's manual label, not the display title: a
	// local title override is a separate roost-only name.
	current := s.PaneLabel
	a.paneLabelPanel = &paneLabelPanel{key: k, text: ui.NewSignal(current), original: current}
	a.refresh()
}

func (a *App) closePaneLabel() {
	if a.paneLabelPanel != nil && a.paneLabelPanel.busy {
		return
	}
	a.paneLabelPanel = nil
	a.refresh()
}

func (a *App) savePaneLabel(p *paneLabelPanel) {
	if p == nil || a.paneLabelPanel != p || p.busy {
		return
	}
	s, ok := a.client.Session(p.key)
	if !ok {
		p.notice = "paneLabel.unavailable"
		a.refresh()
		return
	}
	conn, ok := a.client.Conn(p.key.Source)
	if !ok || conn.State != client.StateConnected || conn.Adapter == nil {
		p.notice = "paneLabel.unavailable"
		a.refresh()
		return
	}
	if _, ok := conn.Adapter.(adapter.PaneRenamer); !ok {
		p.notice = "paneLabel.unsupported"
		a.refresh()
		return
	}
	label, err := store.NormalizeLocalTitle(p.text.Get())
	if err != nil {
		p.notice = "paneLabel.invalid"
		a.refresh()
		return
	}
	if label == p.original {
		a.paneLabelPanel = nil
		a.refresh()
		return
	}
	p.busy = true
	p.notice = ""
	a.refresh()
	var pointer *string
	if label != "" {
		value := label
		pointer = &value
	}
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := cl.RenamePane(ctx, s, pointer)
		a.update(func() {
			if a.client != cl {
				return
			}
			if err != nil {
				if a.paneLabelPanel == p {
					p.busy = false
					p.notice = fmt.Sprintf(S("paneLabel.saveFailed"), err)
					a.refresh()
				}
				return
			}
			if a.paneLabelPanel == p {
				a.paneLabelPanel = nil
			}
			// Show the new runtime label at once; a fresh list still reconciles
			// the row's other fields in the background.
			if cur, ok := cl.Session(p.key); ok {
				applyPaneLabel(cl, cur, label)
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

// applyPaneLabel folds a successful herdr pane.rename into the client's snapshot
// so the row updates before the next list round trip. Title follows herdr's
// fallback order: the manual label first, then the terminal title, then the
// directory name.
func applyPaneLabel(cl *client.Client, s core.Session, label string) {
	s.PaneLabel = label
	if label != "" {
		s.Title = label
	} else {
		s.Title = firstNonEmptyString(s.TerminalTitleStripped, s.TerminalTitle, herdrDirName(s.Cwd))
	}
	cl.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s})
}

type paneLabelViewKey struct {
	p       *paneLabelPanel
	notice  string
	busy    bool
	runtime string
	hasRun  bool
}

func (a *App) paneLabelView() {
	ui.DynamicOn(func() paneLabelViewKey {
		a.rev.Get()
		p := a.paneLabelPanel
		if p == nil {
			return paneLabelViewKey{}
		}
		k := paneLabelViewKey{p: p, notice: p.notice, busy: p.busy}
		if s, ok := a.client.Session(p.key); ok {
			k.runtime = view.Title(s)
			k.hasRun = true
		}
		return k
	}, func(k paneLabelViewKey) {
		p := k.p
		if p == nil {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(style.Width(min(float32(560), w-32)), style.MaxHeight(h-32), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("paneLabel.title")).Children(func() {
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
						ui.Text(S("paneLabel.title")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
						a.button(S("settings.cancel")).Disabled(k.busy).OnClick(func() {
							a.closePaneLabel()
						})
					})
					ui.Text(localSessionLabel(p.key)+" · "+a.sourceName(p.key.Source)).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(2))
					if k.hasRun {
						ui.Textf(S("paneLabel.runtime"), k.runtime).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.MaxLines(2))
					}
					ui.Text(S("paneLabel.hint")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
					in := a.dialogInput(p.text)
					in.Placeholder(S("paneLabel.field"))
					in.Label(S("paneLabel.field")).AutoFocus()
					in.Element = in.Element.Style(style.Width(style.Fill))
					if k.notice != "" {
						ui.Text(S(k.notice)).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
					}
					ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
						a.button(S("paneLabel.reset")).Disabled(k.busy).OnClick(func() {
							p.text.Set("")
							p.notice = ""
							a.refresh()
						})
						ui.Spacer()
						label := S("settings.save")
						if k.busy {
							label = S("paneLabel.saving")
						}
						a.primaryButton(label).Disabled(k.busy).OnClick(func() {
							a.savePaneLabel(p)
						})
					})
				})
			})
			close := func() {
				if a.paneLabelPanel != nil && a.paneLabelPanel.busy {
					return
				}
				a.paneLabelPanel = nil
				a.refresh()
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
