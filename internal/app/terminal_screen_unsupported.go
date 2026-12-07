//go:build android || ios || js

package app

import (
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

// terminalScreen is absent where no native terminal exists. `live` stays on the
// type so the shared view can ask whether a stream owns the emulator without a
// build tag of its own; it is never set here.
type terminalScreen struct{ live atomic.Bool }

func loadTerminalRenderer() error { return nil }

func (*App) newTerminalScreen(*termPane) (*terminalScreen, error) { return nil, nil }
func (*terminalScreen) resumeKeyboard()                           {}
func (*terminalScreen) paddingMatches(float32, float32) bool      { return true }
func (*terminalScreen) Close()                                    {}
func (*terminalScreen) draw(*ui.Context, *termPane, Palette, string, float32, bool, bool) bool {
	return false
}
