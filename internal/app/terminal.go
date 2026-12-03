package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// termPane holds a view of an existing herdr pane or a local auxiliary shell.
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
	key      core.SessionKey
	pane     core.Session
	input    *terminalInputDraft
	scroll   ui.ScrollState
	cwd      string
	// err is why it could not start, shown in the pane rather than as a crash.
	err error
}

type terminalInputDraft struct {
	text    string
	sending bool
	err     error
}

type terminalIdentity struct {
	key                      core.SessionKey
	workspace, tab, terminal string
}

func identityOf(s core.Session) terminalIdentity {
	return terminalIdentity{s.Key(), s.Workspace, s.Tab, s.TerminalID}
}

func (a *App) terminalOnly() bool {
	s, ok := a.session()
	if ok {
		return s.TerminalOnly
	}
	return a.originalTerminalVisible() && a.term.pane.TerminalOnly
}

func (a *App) originalTerminalVisible() bool {
	return a.termOpen && a.term != nil && a.term.original
}

func (a *App) hasOriginalTerminal() bool {
	return a.hasSel && a.capsOf(a.selected).Has(core.CapTerminal)
}

// openTerminal toggles between Chat and the selected pane's Terminal view.
func (a *App) openTerminal() {
	s, ok := a.session()
	if !ok {
		return
	}
	if a.originalTerminalVisible() && identityOf(a.term.pane) == identityOf(s) {
		if !a.terminalOnly() {
			a.closeTerminal()
		}
		return
	}
	a.closeTerminal()
	a.closeFind()
	a.turnGlide, a.transcriptScroll = turnGlide{}, ui.ScrollState{}
	a.term = &termPane{original: true, key: s.Key(), pane: s, source: a.sourceOf(s.Source)}
	a.term.input = a.terminalInputs[identityOf(s)]
	delete(a.terminalInputs, identityOf(s))
	if a.term.input == nil {
		a.term.input = &terminalInputDraft{}
	}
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
	if s, ok := a.session(); !ok || identityOf(s) != identityOf(t.pane) {
		t.err = errors.New(S("terminal.targetChanged"))
		a.refresh()
		return
	}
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
			if err == nil && (t.pane.Workspace != "" && t.pane.Workspace != screen.Workspace ||
				t.pane.Tab != "" && t.pane.Tab != screen.Tab ||
				!t.readAt.IsZero() && t.screen.Workspace != screen.Workspace) {
				err = errors.New(S("terminal.targetChanged"))
			}
			if err != nil {
				t.err = err
				return
			}
			if t.scroll.Y >= t.scroll.MaxY-1 {
				t.scroll.Y = math.MaxFloat32
			}
			if t.screen != screen {
				t.copied, t.copyErr = false, nil
			}
			t.screen, t.readAt = screen, time.Now()
		})
	}()
}

// closeTerminal cancels reads and closes only a roost-owned auxiliary shell.
func (a *App) closeTerminal() {
	if a.term != nil && a.term.input != nil && a.term.input.text != "" {
		if a.terminalInputs == nil {
			a.terminalInputs = map[terminalIdentity]*terminalInputDraft{}
		}
		a.terminalInputs[identityOf(a.term.pane)] = a.term.input
	}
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

// The selected pane supplies screen excerpts. Input is a separate, explicit action.
func (a *App) originalTerminalView(c *ui.Context) {
	t := a.term
	online := a.connected(t.key)
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane)
	hasSnapshot := !t.readAt.IsZero()
	ui.Column(c).Grow(1).FillWidth().Padding(Space12).Gap(Space8).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Wrap().Children(func() {
			label := t.pane.WorkspaceLabel
			if t.pane.TabLabel != "" {
				if label != "" {
					label += " / "
				}
				label += t.pane.TabLabel
			}
			if label == "" {
				label = t.source.Name
			}
			ui.Text(c, label).Grow(1).MinWidth(0).FontSize(12).TextColor(a.pal.Text2).MaxLines(1).
				Tooltip(label)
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
			if a.button(c, refreshLabel).FontSize(11).Disabled(t.loading || !online || !current).Clicked() {
				a.readTerminal()
			}
		})
		ui.Scroll(c.Key(identityOf(t.pane))).Grow(1).TrackScroll(&t.scroll).Children(func() {
			ui.Column(c).FillWidth().Gap(Space8).Children(func() {
				if !online {
					ui.Text(c, S("composer.offlineHint")).FontSize(11).TextColor(a.pal.Blocked)
				}
				if !current {
					ui.Text(c, S("terminal.targetChanged")).FontSize(11).TextColor(a.pal.Blocked)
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
					if t.screen.Truncated {
						ui.Text(c, S("terminal.truncated")).FontSize(11).TextColor(a.pal.Working)
					}
					if t.screen.Text == "" {
						ui.Text(c, S("terminal.empty")).FontSize(12).TextColor(a.pal.Text2)
					} else {
						ui.Text(c, t.screen.Text).Font(MonoCode).FontSize(12).FixedLineHeight(18).TextColor(a.pal.Text).Selectable()
					}
				}
			})
		})
		if a.term == t {
			a.terminalInputView(c, t, online && current && hasSnapshot && t.err == nil)
		}
	})
}

func (a *App) terminalInputView(c *ui.Context, t *termPane, ready bool) {
	conn, ok := a.client.Conn(t.key.Source)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return
	}
	if _, ok := conn.Adapter.(adapter.TerminalInput); !ok {
		return
	}
	draft := t.input
	if draft.err != nil {
		ui.Text(c, draft.err.Error()).FontSize(12).TextColor(a.pal.Blocked).Selectable()
	}
	ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
		a.textInput(c.Key(identityOf(t.pane)), &draft.text).Grow(1).MinWidth(0).MinHeight(a.actionSize()).
			Label(S("terminal.input")).Placeholder(S("terminal.input")).Disabled(draft.sending)
		if a.primaryButton(c, S("terminal.submit")).Disabled(!ready || draft.sending || strings.TrimSpace(draft.text) == "").Clicked() {
			a.submitTerminalInput(t)
		}
	})
}

func (a *App) submitTerminalInput(t *termPane) {
	draft := t.input
	if a.term != t || !a.originalTerminalVisible() || draft.sending || t.readAt.IsZero() || t.err != nil || strings.TrimSpace(draft.text) == "" || a.navigationBlocked() {
		return
	}
	if strings.ContainsFunc(draft.text, unicode.IsControl) {
		draft.err = errors.New(S("terminal.singleLine"))
		a.refresh()
		return
	}
	text, cl := draft.text, a.client
	draft.sending, draft.err = true, nil
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.SendTerminalInput(ctx, t.pane, text)
		a.update(func() {
			if a.client != cl {
				return
			}
			draft.sending = false
			if err != nil {
				draft.err = fmt.Errorf("%s %w", S("terminal.inputFailed"), err)
				return
			}
			draft.text = ""
			if a.originalTerminalVisible() && a.term.input == draft {
				a.readTerminal()
			} else if key := identityOf(t.pane); a.terminalInputs[key] == draft {
				delete(a.terminalInputs, key)
			}
		})
	}()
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
