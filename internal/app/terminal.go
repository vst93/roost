package app

import (
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
)

// The other half of "the terminal is still there": a real terminal in a pane
// beside the chat, so a person can go back to what the agent is actually doing
// without leaving the window.
//
// It runs the user's own login shell, in the session's directory, and roost
// starts nothing else. That is the whole point of the feature: the agent's
// process was started by the person, and roost's terminal is a terminal, not a
// wrapper around one.

// termPane is the terminal open beside the transcript, nil when closed.
type termPane struct {
	term *terminal.Terminal
	// key identifies which session's directory it opened in, so switching
	// sessions does not silently change the shell's working directory.
	key core.SessionKey
	cwd string
	// err is why it could not start, shown in the pane rather than as a crash.
	err error
}

// openTerminal shows a shell in the open session's directory.
func (a *App) openTerminal() {
	if a.term != nil {
		a.termOpen = !a.termOpen
		a.refresh()
		return
	}
	s, ok := a.session()
	if !ok {
		return
	}
	opts := terminal.Options{}
	if dir := s.Cwd; dir != "" && dirExists(dir) {
		opts.Dir = dir
	}
	t, err := terminal.New(opts)
	if err != nil {
		a.term = &termPane{err: err}
		a.termOpen = true
		a.refresh()
		return
	}
	a.term = &termPane{term: t, key: s.Key(), cwd: opts.Dir}
	a.termOpen = true
	a.refresh()
}

// closeTerminal ends the shell and forgets it.
func (a *App) closeTerminal() {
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
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(4, 10).Gap(8).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(a.pal.Hairline).Children(func() {
				ui.Text(c, S("terminal.title")).FontSize(11).Bold().TextColor(a.pal.Text3)
				if a.term.cwd != "" {
					ui.Text(c, a.term.cwd).FontSize(11).TextColor(a.pal.Text3)
				}
				ui.Spacer(c)
				if ui.Button(c, "✕").Label(S("terminal.close")).Width(24).Clicked() {
					a.closeTerminal()
				}
			})
		terminal.View(c, a.term.term).Grow(1).AutoFocus()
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
	if a.term != nil && a.term.term != nil {
		a.term.term.Close()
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
