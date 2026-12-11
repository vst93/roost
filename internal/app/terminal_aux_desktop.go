//go:build !android && !ios && !js

package app

import (
	"github.com/egoist/mygo/plugins/terminal"
	style "github.com/egoist/mygo/style"
)

// Keep the desktop-only native terminal dependency out of mobile packages.
// Original runtime snapshots do not depend on this auxiliary shell.
type auxiliaryTerminal = terminal.Terminal

func newAuxiliaryTerminal(dir string) (*auxiliaryTerminal, error) {
	return terminal.New(terminal.Options{Dir: dir})
}

func auxiliaryTerminalView(t *auxiliaryTerminal) {
	terminal.View(t).Style(style.Grow(1)).AutoFocus()
}
