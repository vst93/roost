//go:build !android && !ios && !js

package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The terminal's copy paths must all reach the clipboard the window's paste
// path reads, and none of them may park on a native clipboard loop in a
// windowless run: the header button used to hang there, so a test (and a
// headless render) could never observe a copy.
func TestTerminalCopyPathsReachTheClipboard(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	_ = attachKeyboardFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	screen := a.term.native
	if screen == nil {
		t.Fatal("no native terminal")
	}

	// 1. The header's snapshot copy button.
	done := make(chan error, 1)
	go func() { done <- tt.Click(S("terminal.copy")) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("copy snapshot: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the snapshot copy button blocked instead of copying")
	}
	tt.Frame()
	if got := tt.Clipboard(); got != snapshotText(a.term) {
		t.Fatalf("snapshot copy put %q on the clipboard", got)
	}

	// 2. A program's OSC 52 write in a live frame.
	tt.SetClipboard("")
	screen.feed([]byte("\x1b]52;c;aGVsbG8=\x07"))
	a.drainPending()
	tt.Frame()
	if got := tt.Clipboard(); got != "hello" {
		t.Fatalf("OSC 52 write left %q on the clipboard", got)
	}
	if len(a.toasts) == 0 || a.toasts[len(a.toasts)-1].text != S("toast.copied") {
		t.Fatalf("OSC 52 copy did not say it happened: %+v", a.toasts)
	}

	// 3. A program's write through the runtime's clipboard sink (herdr's
	// ServerMessage::Clipboard), which arrives off the frame.
	tt.SetClipboard("")
	screen.receiveClipboard("second")
	a.drainPending()
	tt.Frame()
	if got := tt.Clipboard(); got != "second" {
		t.Fatalf("runtime clipboard message left %q on the clipboard", got)
	}

	// 4. Copy-on-select still works and reports once.
	tt.SetClipboard("sentinel")
	grid := screen.grid.Bounds()
	tt.Drag(ui.Point{X: grid.X + 4, Y: grid.Y + 6}, ui.Point{X: grid.X + 100, Y: grid.Y + 6})
	tt.Frame()
	if got := tt.Clipboard(); got == "" || got == "sentinel" {
		t.Fatalf("selection copy left %q on the clipboard", got)
	}
}

// A snapshot replay carries the whole screen again on every refresh. An OSC 52
// write inside it is copied once, not on every later frame that redraws the
// same text.
func TestSnapshotOSC52CopiesOnce(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	_ = attachKeyboardFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	screen := a.term.native
	if screen == nil {
		t.Fatal("no native terminal")
	}
	// A snapshot frame whose text carries an OSC 52 write.
	screen.feedSnapshot([]byte("$ copy\r\n\x1b]52;c;aGVsbG8=\x07"))
	a.drainPending()
	tt.Frame()
	if got := tt.Clipboard(); got != "hello" {
		t.Fatalf("snapshot OSC 52 left %q on the clipboard", got)
	}
	before := len(a.toasts)
	// Replaying the same snapshot copies nothing new.
	screen.feedSnapshot([]byte("$ copy\r\n\x1b]52;c;aGVsbG8=\x07"))
	a.drainPending()
	tt.Frame()
	if len(a.toasts) != before {
		t.Fatalf("the same snapshot copied again: %d toasts, was %d", len(a.toasts), before)
	}
	// A different write is a new copy.
	screen.feedSnapshot([]byte("$ copy\r\n\x1b]52;c;d29ybGQ=\x07"))
	a.drainPending()
	tt.Frame()
	if got := tt.Clipboard(); got != "world" {
		t.Fatalf("second snapshot OSC 52 left %q on the clipboard", got)
	}
}
