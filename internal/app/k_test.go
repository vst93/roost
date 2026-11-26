package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPaletteOpensWithShortcut(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !a.palette.open {
		t.Fatalf("palette did not open")
	}
}
