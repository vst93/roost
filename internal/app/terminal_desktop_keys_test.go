//go:build !android && !ios && !js

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// openAgentTerminalForKeys opens an agent conversation and flips to its
// terminal page, the terminal an agent page's header switch shows.
func openAgentTerminalForKeys(t *testing.T) (*App, *ui.Tester, *mobileUxFixture) {
	t.Helper()
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &mobileUxFixture{mobileTerminalFixture: mobileTerminalFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 16)}}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "herdr", client.StateConnected)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tab.terminal")); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, a)
	tt.Frame()
	if err := tt.Click(S("terminal.grid")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.term == nil || a.term.native == nil || !a.term.native.grid.Focused() {
		t.Fatalf("terminal grid is not focused: %+v", a.term)
	}
	return a, tt, f
}

// waitSentBytes waits for the pane's raw input to grow past before and
// returns what was added.
func waitSentBytes(t *testing.T, f *mobileUxFixture, before int) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := f.sentText(); len(got) > before {
			return got[before:]
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no terminal input arrived after %d bytes", before)
	return ""
}

// Terminal editing chords belong to the terminal program, not to roost's app
// shortcuts: Ctrl+W, Ctrl+K, Ctrl+R and the rest delete words, kill lines and
// search history, and Alt+Left jumps by a word instead of leaving the
// terminal.
func TestDesktopTerminalEditingKeysReachThePane(t *testing.T) {
	a, tt, f := openAgentTerminalForKeys(t)
	selected := a.selected.Get()
	for _, tc := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{"Ctrl+W", ui.Ctrl, ui.KeyW, "\x17"},
		{"Ctrl+K", ui.Ctrl, ui.KeyK, "\x0b"},
		{"Ctrl+U", ui.Ctrl, ui.KeyU, "\x15"},
		{"Ctrl+A", ui.Ctrl, ui.KeyA, "\x01"},
		{"Ctrl+E", ui.Ctrl, ui.KeyE, "\x05"},
		{"Ctrl+F", ui.Ctrl, ui.KeyF, "\x06"},
		{"Ctrl+N", ui.Ctrl, ui.KeyN, "\x0e"},
		{"Ctrl+R", ui.Ctrl, ui.KeyR, "\x12"},
		{"Ctrl+Backspace", ui.Ctrl, ui.KeyBackspace, "\x08"},
		{"Alt+Backspace", ui.Alt, ui.KeyBackspace, "\x1b\x7f"},
		{"Ctrl+Delete", ui.Ctrl, ui.KeyDelete, "\x1b[3;5~"},
		{"Shift+Delete", ui.Shift, ui.KeyDelete, "\x1b[3;2~"},
		{"Alt+Delete", ui.Alt, ui.KeyDelete, "\x1b[3;3~"},
		{"Ctrl+Left", ui.Ctrl, ui.KeyLeft, "\x1b[1;5D"},
		{"Ctrl+Right", ui.Ctrl, ui.KeyRight, "\x1b[1;5C"},
		{"Alt+Left", ui.Alt, ui.KeyLeft, "\x1b[1;3D"},
		{"Alt+Right", ui.Alt, ui.KeyRight, "\x1b[1;3C"},
		{"Ctrl+Home", ui.Ctrl, ui.KeyHome, "\x1b[1;5H"},
		{"Ctrl+End", ui.Ctrl, ui.KeyEnd, "\x1b[1;5F"},
		{"Ctrl+Shift+Left", ui.Ctrl | ui.Shift, ui.KeyLeft, "\x1b[1;6D"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(f.sentText())
			tt.Key(tc.mods, tc.key)
			tt.Frame()
			if got := waitSentBytes(t, f, before); got != tc.want {
				t.Fatalf("%s sent %q, want %q", tc.name, got, tc.want)
			}
			if !a.termOpen.Get() || a.term == nil || a.selected.Get() != selected || a.confirm.open {
				t.Fatalf("%s ran an app command instead of reaching the terminal (termOpen=%v confirm=%v)", tc.name, a.termOpen.Get(), a.confirm.open)
			}
		})
	}
}

// Ghostty scrolls the history with Shift+PageUp/Down (Command+PageUp/Down on
// macOS). This pane's history is the runtime's, so the key scrolls the runtime
// the same way the wheel does instead of being swallowed by an empty local
// scrollback.
func TestDesktopTerminalScrollKeysScrollTheRuntime(t *testing.T) {
	a, tt, f := openAgentTerminalForKeys(t)
	rows := a.term.native.rows
	if rows < 2 {
		t.Fatalf("terminal rows = %d", rows)
	}
	page := max(rows-1, 1)
	waitPointer := func(wantKind adapter.PointerKind, wantLines int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			events := f.pointerEvents()
			if len(events) > 0 {
				last := events[len(events)-1]
				if last.Kind == wantKind && last.Lines == wantLines {
					return
				}
				t.Fatalf("pointer event = %+v, want %v with %d lines", last, wantKind, wantLines)
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatalf("no pointer scroll arrived for %v", wantKind)
	}
	tt.Key(ui.Shift, ui.KeyPageUp)
	tt.Frame()
	waitPointer(adapter.PointerScrollUp, page)
	before := len(f.pointerEvents())
	tt.Key(ui.Shift, ui.KeyPageDown)
	tt.Frame()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(f.pointerEvents()) == before {
		time.Sleep(2 * time.Millisecond)
	}
	events := f.pointerEvents()
	if len(events) <= before {
		t.Fatal("Shift+PageDown did not scroll the runtime")
	}
	if last := events[len(events)-1]; last.Kind != adapter.PointerScrollDown || last.Lines != page {
		t.Fatalf("Shift+PageDown scrolled %+v, want down %d lines", last, page)
	}
	if !a.termOpen.Get() {
		t.Fatal("scrolling closed the terminal")
	}
}

// A selection copies through roost's clipboard path and says so once, as the
// phone terminal and the header copy do, and the terminal's own Copy key does
// the same.
func TestDesktopTerminalSelectionCopyUsesRoostClipboardPath(t *testing.T) {
	a, tt, _ := openAgentTerminalForKeys(t)
	grid := a.term.native.grid.Bounds()
	tt.SetClipboard("sentinel")
	beforeToasts := len(a.toasts)
	tt.Drag(ui.Point{X: grid.X + 4, Y: grid.Y + 6}, ui.Point{X: grid.X + 100, Y: grid.Y + 6})
	tt.Frame()
	got := tt.Clipboard()
	if got == "" || got == "sentinel" {
		t.Fatalf("selection copy left %q on the clipboard", got)
	}
	if len(a.toasts) != beforeToasts+1 || a.toasts[len(a.toasts)-1].text != S("toast.copied") {
		t.Fatalf("selection copy toasts = %+v, want one %q", a.toasts, S("toast.copied"))
	}
	if a.term.copyErr != nil {
		t.Fatalf("selection copy error: %v", a.term.copyErr)
	}

	// The terminal's Copy key goes through the same path and reports once.
	beforeToasts = len(a.toasts)
	tt.SetClipboard("sentinel")
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got == "" || got == "sentinel" {
		t.Fatalf("copy key left %q on the clipboard", got)
	}
	if len(a.toasts) != beforeToasts+1 {
		t.Fatalf("copy key produced %d toasts, want one", len(a.toasts)-beforeToasts)
	}
}

// The auxiliary local terminal shares the pane terminal's look, copy path and
// key routing: Ctrl+W belongs to the shell, not to the app's close command,
// and a selection copies and reports like any other terminal.
func TestAuxiliaryTerminalSharesCopyPathAndKeyRouting(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	t.Setenv("SHELL", "/bin/sh")
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	attachKeyboardFixture(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.openTerminalIn(t.TempDir())
	tt.Frame()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a.term != nil && a.term.term != nil && strings.TrimSpace(a.term.term.Text()) != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
	}
	if a.term == nil || a.term.term == nil {
		t.Fatal("auxiliary terminal did not open")
	}
	if strings.TrimSpace(a.term.term.Text()) == "" {
		t.Skip("local shell did not paint a prompt in time")
	}
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || grid.Bounds.W <= 0 || grid.Bounds.H <= 0 {
		t.Fatalf("auxiliary terminal grid missing: %+v", grid)
	}
	// Ctrl+W reaches the shell instead of asking to close the session.
	tt.ClickAt(ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2})
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyW)
	tt.Frame()
	if a.confirm.open {
		t.Fatal("Ctrl+W in the local terminal ran the app's close shortcut")
	}
	if !a.termOpen.Get() || a.term.term == nil {
		t.Fatal("Ctrl+W closed the local terminal")
	}

	// A drag selection copies and reports once.
	tt.SetClipboard("sentinel")
	beforeToasts := len(a.toasts)
	tt.Drag(ui.Point{X: grid.Bounds.X + 2, Y: grid.Bounds.Y + 4}, ui.Point{X: grid.Bounds.X + grid.Bounds.W - 4, Y: grid.Bounds.Y + 4})
	tt.Frame()
	if got := tt.Clipboard(); got == "" || got == "sentinel" {
		t.Fatalf("local terminal selection left %q on the clipboard", got)
	}
	if len(a.toasts) != beforeToasts+1 || a.toasts[len(a.toasts)-1].text != S("toast.copied") {
		t.Fatalf("local terminal copy toasts = %+v, want one %q", a.toasts, S("toast.copied"))
	}
}

// The semantic fallback (a runtime without raw byte input) understands the
// same modified editing chords the raw path sends, on the desktop and the
// phone alike.
func TestSemanticFallbackSendsModifiedEditingKeys(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var gotText string
	var gotKeys []string
	conn := &paneKeyboard{ctx: ctx, stop: cancel, send: func(_ context.Context, text string, keys ...string) error {
		gotText, gotKeys = text, keys
		return nil
	}}
	conn.ready.Store(true)
	for seq, want := range map[string]string{
		"\x1b\x7f":  "alt+backspace",
		"\x1b[3;5~": "ctrl+delete",
		"\x1b[3;2~": "shift+delete",
		"\x1b[1;5D": "ctrl+left",
		"\x1b[1;3D": "alt+left",
	} {
		gotText, gotKeys = "", nil
		if _, err := conn.Write([]byte(seq)); err != nil {
			t.Fatal(err)
		}
		if gotText != "" || len(gotKeys) != 1 || gotKeys[0] != want {
			t.Errorf("desktop %q -> text %q keys %v, want key %q", seq, gotText, gotKeys, want)
		}
	}
	for seq, want := range map[string]string{
		"\x1b\x7f":  "alt+backspace",
		"\x1b[3;5~": "ctrl+delete",
		"\x1b[1;5D": "ctrl+left",
	} {
		events := mobileSemanticEvents([]byte(seq))
		if len(events) != 1 || len(events[0].keys) != 1 || events[0].keys[0] != want {
			t.Errorf("phone %q -> %+v, want key %q", seq, events, want)
		}
	}
}
