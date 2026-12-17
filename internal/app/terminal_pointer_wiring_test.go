//go:build !android && !ios && !js

package app

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// pointerFixture is a herdr-shaped pane that takes pointer events, and that can
// say whether its program takes the mouse.
type pointerFixture struct {
	terminalKeyboardFixture
	mu     sync.Mutex
	events []adapter.PointerEvent
	// mouse is what the fixture reports to the terminal, and the sink it
	// reports it through.
	mouse     bool
	mouseSink func(bool)
}

func (f *pointerFixture) SendTerminalPointer(_ context.Context, _ core.Session, ev adapter.PointerEvent) error {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
	return nil
}

func (f *pointerFixture) SetTerminalMouse(_ core.Session, onMouse func(bool)) {
	f.mu.Lock()
	f.mouseSink = onMouse
	mouse := f.mouse
	f.mu.Unlock()
	if onMouse != nil {
		onMouse(mouse)
	}
}

// setMouse has the pane's program take the mouse or let it go, the way Herdr's
// MouseCapture message does.
func (f *pointerFixture) setMouse(on bool) {
	f.mu.Lock()
	f.mouse = on
	sink := f.mouseSink
	f.mu.Unlock()
	if sink != nil {
		sink(on)
	}
}

func (f *pointerFixture) sentEvents() []adapter.PointerEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]adapter.PointerEvent(nil), f.events...)
}

// A click on a full-screen program's pane must reach the program.
//
// The pane's terminal lives in Herdr, and Herdr sends this client rendered rows,
// so the local emulator never sees the program's mouse modes in the output. It
// used to wait for them there, which never came: the click became a text
// selection and the program got nothing. Herdr's MouseCapture is the answer, and
// it is what tells the emulator to encode a report instead.
func TestTerminalMouseCaptureMakesClicksReports(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &pointerFixture{terminalKeyboardFixture: terminalKeyboardFixture{workspaceFixture{sent: make(chan string, 8)}}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)

	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	screen := a.term.native
	if screen == nil {
		t.Fatal("no native terminal")
	}

	// A shell prompt: no program takes the mouse, so a click selects.
	if screen.mouseTracking {
		t.Fatal("the emulator was told the mouse is taken before any program asked")
	}

	// The pane's program takes the mouse.
	f.setMouse(true)
	a.drainPending()
	tt.Frame()
	if !screen.mouseTracking {
		t.Fatal("MouseCapture did not reach the emulator; a click would still select")
	}

	// The emulator now encodes a click as a report. Feeding that report is what
	// a real click does, and it must become a structured event, not bytes on a
	// shell prompt.
	screen.conn.writeRaw([]byte("\x1b[<0;10;5M"))
	screen.conn.writeRaw([]byte("\x1b[<0;10;5m"))
	waitForEvents(t, f, 2)
	events := f.sentEvents()
	if events[0].Kind != adapter.PointerDown || events[0].Button != adapter.PointerLeft {
		t.Fatalf("press = %+v", events[0])
	}
	if events[0].Column != 9 || events[0].Row != 4 {
		t.Fatalf("press cell = %d,%d, want 9,4 (SGR counts from one)", events[0].Column, events[0].Row)
	}
	if events[1].Kind != adapter.PointerUp || events[1].Button != adapter.PointerLeft {
		t.Fatalf("release = %+v, want a left release", events[1])
	}

	// The wheel is a scroll, not a button report: Herdr routes it for the pane.
	screen.conn.writeRaw([]byte("\x1b[<64;3;4M"))
	waitForEvents(t, f, 3)
	if got := f.sentEvents()[2]; got.Kind != adapter.PointerScrollUp {
		t.Fatalf("wheel = %+v, want a scroll up", got)
	}

	// The program lets go of the mouse: clicks select again, and no more
	// reports are sent.
	f.setMouse(false)
	a.drainPending()
	tt.Frame()
	if screen.mouseTracking {
		t.Fatal("the emulator still reports the mouse after the program let it go")
	}

	// At a shell prompt the history lives in herdr, not in the local grid.
	grid := screen.grid.Bounds()
	point := ui.Point{X: grid.X + grid.W/2, Y: grid.Y + grid.H/2}
	for i, dy := range []float32{-60, 60, -60} {
		tt.Wheel(point, 0, dy, true, 0)
		waitForEvents(t, f, 4+i)
		got := f.sentEvents()[3+i]
		want := adapter.PointerScrollUp
		if dy > 0 {
			want = adapter.PointerScrollDown
		}
		if got.Kind != want || got.Lines < 1 {
			t.Fatalf("wheel %g at shell: got %+v", dy, got)
		}
	}
}

// A key and a click travel the same queue. A key must still reach the runtime as
// bytes, unchanged: the pointer path must not swallow it.
func TestTerminalKeysStillTravelAsBytesBesidePointerReports(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &pointerFixture{terminalKeyboardFixture: terminalKeyboardFixture{workspaceFixture{sent: make(chan string, 8)}}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	screen := a.term.native
	if screen == nil {
		t.Fatal("no native terminal")
	}

	events, rest := parsePointerReports([]byte("\x1b[<0;2;3M\x1b[A"))
	if len(events) != 1 || string(rest) != "\x1b[A" {
		t.Fatalf("a key beside a report was not separated: events=%+v rest=%q", events, rest)
	}
	if strings.Contains(string(rest), "<0;") {
		t.Fatal("the report leaked into the bytes for the program")
	}
}

func waitForEvents(t *testing.T, f *pointerFixture, n int) {
	t.Helper()
	deadline := 0
	for len(f.sentEvents()) < n {
		waitTickOf(nil)
		if deadline++; deadline > 2000 {
			t.Fatalf("only %d of %d pointer events arrived", len(f.sentEvents()), n)
		}
	}
}
