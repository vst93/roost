//go:build !android && !ios && !js

package app

import (
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// Keep the desktop-only native terminal dependency out of mobile packages.
// Original runtime snapshots do not depend on this auxiliary shell.
type auxiliaryTerminal = terminal.Terminal

func newAuxiliaryTerminal(dir string) (*auxiliaryTerminal, error) {
	return terminal.New(terminal.Options{Dir: dir})
}

func auxiliaryTerminalView(c *ui.Context, t *auxiliaryTerminal) {
	terminal.View(c, t).Grow(1).AutoFocus()
}
