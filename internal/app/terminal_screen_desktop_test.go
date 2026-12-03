//go:build !android && !ios && !js

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func TestNativeTerminalRendersAndRoutesFocusedInput(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachKeyboardFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.term.native == nil || !strings.Contains(a.term.native.view.Text(), "On branch main") {
		t.Fatal("snapshot did not render in the native terminal")
	}
	if snap := string(a.term.native.view.Snapshot()); !strings.Contains(snap, "\x1b[38;5;6m") {
		t.Fatalf("native snapshot did not retain the ANSI foreground: %q", snap)
	}
	if _, ok := tt.Access(S("terminal.input")); ok {
		t.Fatal("duplicate line input is visible on the native keyboard path")
	}
	if err := tt.Click(S("terminal.focus")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("first\nsecond")
	tt.Command("paste")
	tt.Frame()
	if a.term.pasteErr == nil || len(f.sent) != 0 {
		t.Fatal("multiline paste should show a recovery hint without sending")
	}
	tt.Type("好")
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	for _, want := range []string{"w1:p1:好:", "w1:p1::up", "w1:p1::Enter", "w1:p1::esc"} {
		select {
		case got := <-f.sent:
			if got != want {
				t.Fatalf("routed %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %q (focused=%v)", want, a.term != nil && a.term.nativeFocused)
		}
	}
	if a.term == nil || !a.termOpen {
		t.Fatal("Escape dismissed the terminal while its keyboard had focus")
	}
	// Refresh replaces the snapshot rather than appending a second copy.
	a.term.screen.Text, a.term.screen.ANSI = "$ done", "\x1b[32m$ done\x1b[0m"
	tt.Frame()
	if text := a.term.native.view.Text(); !strings.Contains(text, "$ done") || strings.Contains(text, "On branch main") {
		t.Fatalf("snapshot update accumulated old rows: %q", text)
	}
}
