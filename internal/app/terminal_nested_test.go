//go:build !android && !ios && !js

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// A nested multiplexer copies through OSC 52, and the runtime it runs inside
// forwards that write to its own foreground client only. A drag over such a
// pane therefore has to be read back, and the reading starts from the cells the
// drag covered.
func TestSelectionDragReportsTheRangeItCovered(t *testing.T) {
	var d selectionDrag
	ev := func(kind adapter.PointerKind, button adapter.PointerButton, col, row int) adapter.PointerEvent {
		return adapter.PointerEvent{Kind: kind, Button: button, Column: col, Row: row}
	}
	if _, _, done := d.track(ev(adapter.PointerDown, adapter.PointerLeft, 3, 1)); done {
		t.Fatal("a press alone ended a drag")
	}
	if _, _, done := d.track(ev(adapter.PointerDrag, adapter.PointerLeft, 7, 2)); done {
		t.Fatal("motion ended a drag")
	}
	anchor, cursor, done := d.track(ev(adapter.PointerUp, adapter.PointerLeft, 9, 2))
	if !done {
		t.Fatal("the release did not end the drag")
	}
	if anchor != (cell{row: 1, col: 3}) || cursor != (cell{row: 2, col: 9}) {
		t.Fatalf("range = %+v..%+v, want row 1 col 3 to row 2 col 9", anchor, cursor)
	}
}

// A click is how a program is used, not how text is copied: a press and its
// release on one cell must not read a selection back.
func TestSelectionDragIgnoresAClick(t *testing.T) {
	var d selectionDrag
	d.track(adapter.PointerEvent{Kind: adapter.PointerDown, Button: adapter.PointerLeft, Column: 4, Row: 4})
	if _, _, done := d.track(adapter.PointerEvent{Kind: adapter.PointerUp, Button: adapter.PointerLeft, Column: 4, Row: 4}); done {
		t.Fatal("a click was reported as a selection")
	}
	// The right button is a context menu, and a drag with it selects nothing.
	d.track(adapter.PointerEvent{Kind: adapter.PointerDown, Button: adapter.PointerRight, Column: 1, Row: 1})
	d.track(adapter.PointerEvent{Kind: adapter.PointerDrag, Button: adapter.PointerRight, Column: 5, Row: 1})
	if _, _, done := d.track(adapter.PointerEvent{Kind: adapter.PointerUp, Button: adapter.PointerRight, Column: 5, Row: 1}); done {
		t.Fatal("a right-button drag was reported as a selection")
	}
}

func TestIsMultiplexerNamesTheProgramsThatOwnTheSelection(t *testing.T) {
	for _, program := range []string{"herdr", "/usr/bin/herdr", "herdr.exe", "tmux", "/opt/homebrew/bin/screen", "zellij"} {
		if !isMultiplexer(program) {
			t.Errorf("%q is not recognised as a multiplexer", program)
		}
	}
	for _, program := range []string{"", "pi", "bash", "herdr-helper", "node"} {
		if isMultiplexer(program) {
			t.Errorf("%q was taken for a multiplexer", program)
		}
	}
}

// nestedTestApp builds an app whose selected pane is an open terminal over a
// runtime that answers the two questions a nested copy asks.
func nestedTestApp(t *testing.T, program, text string) (*App, core.Session, *nestedTerminalSource) {
	t.Helper()
	src := &nestedTerminalSource{program: program, text: text, read: make(chan [4]int, 1)}
	a := newTestWith(t, func(s core.Source) (adapter.Adapter, error) {
		src.World = fake.New()
		src.World.SetSource(s.ID)
		// A pane with a terminal is what the nested copy reads from.
		src.World.Limited = src.World.Caps() | core.CapTerminal
		return src, nil
	})
	waitSessions(t, a)
	s, ok := a.client.Session(a.groups()[0].Rows[0].Session.Key())
	if !ok {
		t.Fatal("no session to copy from")
	}
	a.open(s.Key())
	waitLoad(t, a)
	a.term = &termPane{pane: s, key: s.Key(), native: &terminalScreen{}}
	return a, s, src
}

// nestedTerminalSource is a runtime that answers the two questions a nested
// copy asks, and records what it was asked to read.
type nestedTerminalSource struct {
	*fake.World
	program string
	text    string
	read    chan [4]int
}

func (s *nestedTerminalSource) ForegroundProgram(context.Context, core.Session) (string, error) {
	return s.program, nil
}

func (s *nestedTerminalSource) ReadTerminalSelection(_ context.Context, _ core.Session, anchorRow, anchorCol, cursorRow, cursorCol int) (string, error) {
	if s.read != nil {
		s.read <- [4]int{anchorRow, anchorCol, cursorRow, cursorCol}
	}
	return s.text, nil
}

func TestNestedSelectionIsReadBackAndCopiedOnce(t *testing.T) {
	a, _, src := nestedTestApp(t, "herdr", "nested copy")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.SetClipboard("")
	before := len(a.toasts)
	a.mirrorNestedSelection(a.term, a.client, cell{row: 1, col: 2}, cell{row: 1, col: 6})
	var got [4]int
	select {
	case got = <-src.read:
	case <-time.After(2 * time.Second):
		t.Fatal("the nested selection was never read")
	}
	waitForApp(t, a, func() bool { return len(a.toasts) == before+1 })
	tt.Frame()
	select {
	case extra := <-src.read:
		t.Fatalf("read the selection again: %v", extra)
	default:
	}
	if got != [4]int{1, 2, 1, 6} {
		t.Errorf("read range = %v, want the cells the drag covered", got)
	}
	if !strings.Contains(tt.Clipboard(), "nested copy") {
		t.Errorf("clipboard = %q, want the nested selection", tt.Clipboard())
	}
	if len(a.toasts) != before+1 {
		t.Errorf("toasts = %d, want one more than before the copy", len(a.toasts))
	}
}

// A pane that is not a multiplexer is not read back: its copy arrives on its
// own, and reading every drag would copy text the person did not copy.
func TestNestedSelectionSkipsAnOrdinaryProgram(t *testing.T) {
	a, _, src := nestedTestApp(t, "pi", "should not be copied")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.SetClipboard("")
	a.mirrorNestedSelection(a.term, a.client, cell{row: 1, col: 2}, cell{row: 1, col: 6})
	tt.Advance(200 * time.Millisecond)
	select {
	case got := <-src.read:
		t.Errorf("read the selection of a pane running %q: %v", src.program, got)
	default:
	}
	if tt.Clipboard() != "" {
		t.Errorf("clipboard = %q, want it untouched", tt.Clipboard())
	}
}
