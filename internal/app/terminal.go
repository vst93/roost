package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Original panes are read-only snapshots through their runtime. A local
// auxiliary shell is a separate, explicitly labelled context-menu action.

// termPane is the terminal open beside the transcript, nil when closed.
type termPane struct {
	term     *terminal.Terminal
	original bool
	source   core.Source
	screen   adapter.Screen
	readAt   time.Time
	loading  bool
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
		ui.Column(c).Fill().Center().Gap(8).Padding(20).Children(func() {
			ui.Text(c, S("terminal.failed")).FontSize(13).Bold().TextColor(a.pal.Text)
			ui.Text(c, a.term.err.Error()).FontSize(12).TextColor(a.pal.Blocked).MaxWidth(480)
			ui.Text(c, S("terminal.hint")).FontSize(11.5).TextColor(a.pal.Text3).MaxWidth(480)
			if ui.Button(c, S("action.dismiss")).Clicked() {
				a.closeTerminal()
			}
		})
		return
	}
	t := a.term
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(4, 10).Gap(8).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(a.pal.Hairline).Children(func() {
			ui.Text(c, S("terminal.title")).FontSize(11).Bold().TextColor(a.pal.Text3)
			if t.cwd != "" {
				ui.Text(c, t.cwd).FontSize(11).TextColor(a.pal.Text3)
			}
			ui.Spacer(c)
			if ui.Button(c, "✕").Label(S("terminal.close")).Width(24).Clicked() {
				a.closeTerminal()
			}
		})
		if a.term == t {
			terminal.View(c, t.term).Grow(1).AutoFocus()
		}
	})
}

// A snapshot is labelled with its time and target, even when cached after a
// failure. This view has no key handler, PTY or automatic focus of herdr.
func (a *App) originalTerminalView(c *ui.Context) {
	t := a.term
	online := a.connected(t.key)
	_, exists := a.client.Session(t.key)
	ui.Column(c).Fill().Padding(12).Gap(8).Children(func() {
		ui.Row(c).Gap(6).Wrap().Children(func() {
			ui.Text(c, S("terminal.original")).FontSize(12).Bold().TextColor(a.pal.Text).Grow(1)
			if ui.Button(c, S("header.refresh")).Disabled(t.loading || !online || !exists).Clicked() {
				a.readTerminal()
			}
			if ui.Button(c, S("terminal.back")).Clicked() {
				a.closeTerminal()
			}
		})
		ui.Text(c, t.source.Name+" · "+string(t.key.Source)+" · "+t.key.ID).FontSize(11).TextColor(a.pal.Text2).Selectable()
		if t.screen.Workspace != "" {
			ui.Text(c, "Workspace · "+t.screen.Workspace).FontSize(11).TextColor(a.pal.Text2).Selectable()
		} else if !t.readAt.IsZero() {
			ui.Text(c, S("terminal.noWorkspace")).FontSize(10.5).TextColor(a.pal.Text3)
		}
		ui.Text(c, S("terminal.snapshotHint")).FontSize(11).TextColor(a.pal.Text3)
		if !online {
			ui.Text(c, S("composer.offlineHint")).FontSize(11).TextColor(a.pal.Blocked)
		}
		if !exists {
			ui.Text(c, S("terminal.gone")).FontSize(11).TextColor(a.pal.Blocked)
		}
		if t.loading {
			ui.Text(c, S("terminal.loading")).FontSize(11).TextColor(a.pal.Text3)
		}
		if t.err != nil {
			ui.Text(c, t.err.Error()).FontSize(12).TextColor(a.pal.Blocked).Selectable()
		}
		if !t.readAt.IsZero() {
			ui.Text(c, fmt.Sprintf(S("terminal.readAt"), t.readAt.Format("15:04:05"))).FontSize(10.5).TextColor(a.pal.Text3)
			if t.screen.Truncated {
				ui.Text(c, S("terminal.truncated")).FontSize(11).TextColor(a.pal.Text3)
			}
			if t.screen.Text == "" {
				ui.Text(c, S("terminal.empty")).FontSize(12).TextColor(a.pal.Text2)
			}
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Text(c, t.screen.Text).Font("monospace").FontSize(12).TextColor(a.pal.Text).Selectable()
			})
		}
	})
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
	a.closeTerminal()
	if dir != "" && !dirExists(dir) {
		a.term = &termPane{err: fmt.Errorf("%s: %s", S("terminal.localDirMissing"), dir)}
		a.termOpen = true
		a.refresh()
		return
	}
	opts := terminal.Options{}
	if dir != "" && dirExists(dir) {
		opts.Dir = dir
	}
	t, err := terminal.New(opts)
	if err != nil {
		a.term = &termPane{err: err}
		a.termOpen = true
		a.refresh()
		return
	}
	a.term = &termPane{term: t, cwd: opts.Dir}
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
