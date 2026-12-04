//go:build android || ios || js

package app

import "github.com/egoist/mygo/ui"

type terminalScreen struct{}

func loadTerminalRenderer() error { return nil }

func (*App) newTerminalScreen(*termPane) (*terminalScreen, error) { return nil, nil }
func (*terminalScreen) resumeKeyboard()                           {}
func (*terminalScreen) paddingMatches(float32, float32) bool      { return true }
func (*terminalScreen) Close()                                    {}
func (*terminalScreen) draw(*ui.Context, *termPane, Palette, string, float32, bool, bool) bool {
	return false
}
