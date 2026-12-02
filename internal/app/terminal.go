package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Original panes are read-only snapshots through their runtime. A local
// auxiliary shell is a separate, explicitly labelled context-menu action.

// termPane is the terminal open beside the transcript, nil when closed.
type termPane struct {
	term     *auxiliaryTerminal
	original bool
	source   core.Source
	screen   adapter.Screen
	readAt   time.Time
	loading  bool
	copied   bool
	copyErr  error
	cancel   context.CancelFunc
	seq      uint64
	// key binds an original screen to the selected source and pane ID.
	key core.SessionKey
	cwd string
	// err is why it could not start, shown in the pane rather than as a crash.
	err error
}

// openTerminal opens only the selected runtime's existing pane. Unsupported
// sources get an explanation, never an automatically created substitute shell.
func (a *App) openTerminal() {
	s, ok := a.session()
	if !ok {
		return
	}
	if a.term != nil && a.term.original && a.term.key == s.Key() {
		a.closeTerminal()
		return
	}
	a.closeTerminal()
	a.term = &termPane{original: true, key: s.Key(), source: a.sourceOf(s.Source)}
	a.termOpen = true
	a.readTerminal()
}

func (a *App) readTerminal() {
	t := a.term
	if t == nil || !t.original || !a.termOpen || t.loading {
		return
	}
	t.seq++
	seq, cl := t.seq, a.client
	t.err = nil
	t.copied, t.copyErr = false, nil
	if !a.connected(t.key) {
		t.err = errors.New(S("composer.offlineHint"))
		a.refresh()
		return
	}
	conn, _ := cl.Conn(t.key.Source)
	if _, ok := conn.Adapter.(adapter.ScreenReader); !ok || !conn.Caps.Has(core.CapTerminal) {
		t.err = errors.New(S("terminal.unsupported"))
		a.refresh()
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	t.cancel = cancel
	t.loading = true
	a.refresh()
	go func() {
		defer cancel()
		screen, err := cl.ReadScreen(ctx, t.key)
		a.update(func() {
			if a.client != cl || a.term != t || t.seq != seq || !a.termOpen {
				return
			}
			t.loading, t.cancel = false, nil
			if err == nil && !t.readAt.IsZero() && t.screen.Workspace != screen.Workspace {
				err = errors.New(S("terminal.targetChanged"))
			}
			if err != nil {
				t.err = err
				return
			}
			t.screen, t.readAt = screen, time.Now()
		})
	}()
}

// closeTerminal cancels reads and closes only a roost-owned auxiliary shell.
func (a *App) closeTerminal() {
	if a.term != nil && a.term.cancel != nil {
		a.term.cancel()
		a.term.seq++
	}
	if a.term != nil && a.term.term != nil {
		a.term.term.Close()
	}
	a.term = nil
	a.termOpen = false
	a.refresh()
}

// terminalOverlay keeps the transcript and composer in place while a tool
// surface is open. The tool is a separate visual layer with its own glass
// material, scroll area, and outside-click dismissal.
func (a *App) terminalOverlay(c *ui.Context) {
	if a.term == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := a.overlayBack(c)
		back.Children(func() {
			a.overlaySurface(c, ui.Column(c).Width(min(float32(760), w-32)).Height(min(float32(720), h-32)).Padding(Space8).Radius(RadiusPanel)).
				Role(ui.RoleDialog).Label(S("terminal.title")).Children(func() {
				a.terminalView(c)
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) || back.PressedOutside() {
			a.closeTerminal()
		}
	})
}

// terminalView draws the pane, or the reason it could not start.
func (a *App) terminalView(c *ui.Context) {
	if a.term == nil {
		return
	}
	if a.term.original {
		a.originalTerminalView(c)
		return
	}
	if a.term.err != nil {
		ui.Column(c).Fill().Center().Gap(Space8).Padding(Space24).Children(func() {
			ui.Text(c, S("terminal.failed")).FontSize(13).Bold().TextColor(a.pal.Text)
			ui.Text(c, a.term.err.Error()).FontSize(12).TextColor(a.pal.Blocked).MaxWidth(480)
			ui.Text(c, S("terminal.hint")).FontSize(12).TextColor(a.pal.Text3).MaxWidth(480)
			if a.button(c, S("action.dismiss")).Clicked() {
				a.closeTerminal()
			}
		})
		return
	}
	t := a.term
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(Space4, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
			a.label(c, S("terminal.title"), a.pal.Text3)
			if t.cwd != "" {
				ui.Text(c, t.cwd).FontSize(11).TextColor(a.pal.Text3)
			}
			ui.Spacer(c)
			if b := iconSquare(c, "close", S("terminal.close"), a.tapSize(24)); b.Clicked() {
				a.closeTerminal()
			}
		})
		if a.term == t {
			auxiliaryTerminalView(c, t.term)
		}
	})
}

// A snapshot is labelled with its time and target, even when cached after a
// failure. This view has no key handler, PTY or automatic focus of herdr.
func (a *App) originalTerminalView(c *ui.Context) {
	t := a.term
	online := a.connected(t.key)
	_, exists := a.client.Session(t.key)
	hasSnapshot := !t.readAt.IsZero()
	ui.Column(c).Grow(1).FillWidth().Padding(Space12).Gap(Space8).Children(func() {
		// The title never competes with buttons for a few remaining pixels.
		// Actions stay outside the scroll area, even with long error details.
		ui.Text(c, S("terminal.original")).FontSize(12).Bold().TextColor(a.pal.Text)
		ui.Row(c).Gap(Space8).Wrap().Children(func() {
			copyLabel := S("terminal.copy")
			if t.copied {
				copyLabel = S("toast.copied")
			}
			if a.button(c, copyLabel).FontSize(11).Label(S("terminal.copy")).Disabled(!hasSnapshot).Clicked() {
				t.copyErr = mygo.Clipboard.Write(transfer.TextData(snapshotText(t)), mygo.ClipboardOptions{})
				t.copied = t.copyErr == nil
			}
			refreshLabel := S("header.refresh")
			if t.err != nil {
				refreshLabel = S("action.retry")
			}
			if a.button(c, refreshLabel).FontSize(11).Disabled(t.loading || !online || !exists).Clicked() {
				a.readTerminal()
			}
			if a.button(c, S("terminal.back")).FontSize(11).Clicked() {
				a.closeTerminal()
			}
		})
		ui.Scroll(c.Key("original-terminal-body")).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(Space8).Children(func() {
				ui.Text(c, fmt.Sprintf(S("terminal.source"), t.source.Name+" · "+string(t.key.Source))).FontSize(11).TextColor(a.pal.Text2).Selectable()
				ui.Text(c, fmt.Sprintf(S("terminal.target"), t.key.ID)).FontSize(11).TextColor(a.pal.Text2).Selectable()
				if t.screen.Workspace != "" {
					ui.Text(c, fmt.Sprintf(S("terminal.workspace"), t.screen.Workspace)).FontSize(11).TextColor(a.pal.Text2).Selectable()
				} else if hasSnapshot {
					ui.Text(c, S("terminal.noWorkspace")).FontSize(11).TextColor(a.pal.Text3)
				}
				ui.Text(c, S("terminal.snapshotHint")).FontSize(11).TextColor(a.pal.Text3)
				if !online {
					ui.Text(c, S("composer.offlineHint")).FontSize(11).TextColor(a.pal.Blocked)
				}
				if !exists {
					ui.Text(c, S("terminal.gone")).FontSize(11).TextColor(a.pal.Blocked)
				}
				if t.loading {
					label := S("terminal.loading")
					if hasSnapshot {
						label = S("terminal.refreshing")
					}
					ui.Text(c, label).FontSize(11).TextColor(a.pal.Text2)
				} else if t.err != nil {
					label := S("terminal.readFailed")
					if hasSnapshot {
						label = S("terminal.refreshFailed")
					}
					ui.Text(c, label).FontSize(11).TextColor(a.pal.Blocked)
				} else if hasSnapshot && (!online || !exists) {
					ui.Text(c, S("terminal.cached")).FontSize(11).TextColor(a.pal.Text2)
				}
				if t.err != nil {
					ui.Text(c, t.err.Error()).FontSize(11).TextColor(a.pal.Blocked).Selectable()
				}
				if t.copyErr != nil {
					ui.Text(c, S("terminal.copyFailed")+" "+t.copyErr.Error()).FontSize(11).TextColor(a.pal.Blocked).Selectable()
				}
				if hasSnapshot {
					ui.Text(c, fmt.Sprintf(S("terminal.readAt"), t.readAt.Format("2006-01-02 15:04:05 -07:00"))).FontSize(11).TextColor(a.pal.Text2)
					if t.screen.Truncated {
						ui.Text(c, S("terminal.truncated")).FontSize(11).TextColor(a.pal.Working)
					}
					if t.screen.Text == "" {
						ui.Text(c, S("terminal.empty")).FontSize(12).TextColor(a.pal.Text2)
					} else {
						ui.Text(c, t.screen.Text).Font("monospace").FontSize(12).TextColor(a.pal.Text).Selectable()
					}
				}
			})
		})
	})
}

// Copy the entire returned text, not just visible lines, with the successful
// read's identity/time and truncation warning. No promise of full scrollback.
func snapshotText(t *termPane) string {
	lines := []string{S("terminal.original"),
		fmt.Sprintf(S("terminal.source"), t.source.Name+" · "+string(t.key.Source)),
		fmt.Sprintf(S("terminal.target"), t.key.ID)}
	if t.screen.Workspace != "" {
		lines = append(lines, fmt.Sprintf(S("terminal.workspace"), t.screen.Workspace))
	} else {
		lines = append(lines, S("terminal.noWorkspace"))
	}
	lines = append(lines, fmt.Sprintf(S("terminal.readAt"), t.readAt.Format(time.RFC3339)))
	if t.screen.Truncated {
		lines = append(lines, S("terminal.truncated"))
	}
	return strings.Join(lines, "\n") + "\n\n" + t.screen.Text
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// terminalAvailable reports whether the feature can work here: a phone has no
// shell to give, so the entry is not drawn there rather than failing on a
// click.
func terminalAvailable() bool {
	switch runtime.GOOS {
	case "ios", "android", "js":
		return false
	}
	return true
}

// openTerminalIn shows a shell in a directory, whether or not a session is
// open: a row's menu uses it to go to that session's project.
func (a *App) openTerminalIn(dir string) {
	if !terminalAvailable() {
		return
	}
	a.closeTerminal()
	if dir != "" && !dirExists(dir) {
		a.term = &termPane{err: fmt.Errorf("%s: %s", S("terminal.localDirMissing"), dir)}
		a.termOpen = true
		a.refresh()
		return
	}
	t, err := newAuxiliaryTerminal(dir)
	if err != nil {
		a.term = &termPane{err: err}
		a.termOpen = true
		a.refresh()
		return
	}
	a.term = &termPane{term: t, cwd: dir}
	a.termOpen = true
	a.refresh()
}

// copyText puts text on the system clipboard, and says so: a copy that shows
// nothing leaves a person unsure it happened.
func (a *App) copyText(text string) {
	if text == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
	a.toast(S("toast.copied"))
}
