//go:build android || ios || js

package app

import (
	"errors"

	"github.com/egoist/mygo/ui"
)

// Phones and browsers cannot create a local auxiliary shell. This type keeps
// shared pane cleanup independent of the desktop terminal's native library.
type auxiliaryTerminal struct{}

func (*auxiliaryTerminal) Close() error { return nil }

func newAuxiliaryTerminal(string) (*auxiliaryTerminal, error) {
	return nil, errors.New("local auxiliary shell is unavailable on this platform")
}

func auxiliaryTerminalView(*ui.Context, *auxiliaryTerminal) {}
