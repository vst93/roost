package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type mobileTerminalFixture struct {
	workspaceFixture
	mu        sync.Mutex
	frames    func([]byte)
	resizes   []mobileResizeTarget
	sentBytes []byte
}

func (f *mobileTerminalFixture) SetTerminalOutput(_ core.Session, onFrame func([]byte), _ func(error)) {
	f.mu.Lock()
	f.frames = onFrame
	f.mu.Unlock()
}

func (f *mobileTerminalFixture) SendTerminalBytes(_ context.Context, _ core.Session, data []byte) error {
	f.mu.Lock()
	f.sentBytes = append(f.sentBytes, data...)
	f.mu.Unlock()
	return nil
}

func (f *mobileTerminalFixture) ResizeTerminal(_ context.Context, _ core.Session, cols, rows, cellW, cellH int) error {
	f.mu.Lock()
	f.resizes = append(f.resizes, mobileResizeTarget{cols: cols, rows: rows, cellW: cellW, cellH: cellH})
	f.mu.Unlock()
	return nil
}

func (f *mobileTerminalFixture) ReleaseTerminal(core.Session) {}

func (f *mobileTerminalFixture) emit(frame []byte) {
	f.mu.Lock()
	fn := f.frames
	f.mu.Unlock()
	if fn != nil {
		fn(frame)
	}
}

func (f *mobileTerminalFixture) resizeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.resizes)
}

func (f *mobileTerminalFixture) lastResize() mobileResizeTarget {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.resizes) == 0 {
		return mobileResizeTarget{}
	}
	return f.resizes[len(f.resizes)-1]
}

func (f *mobileTerminalFixture) sentText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.sentBytes)
}

func waitMobileCondition(t *testing.T, a *App, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		waitTickOf(a)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The phone terminal is a real VT emulator painted as a full cell grid: live
// frames update it, its layout resizes the remote pane, and focus routes the
// keyboard straight to raw terminal input.
func TestPhoneTerminalRendersLiveFramesAndResizesPane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	a.platform = "android"
	f := &mobileTerminalFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 8)}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	waitMobileCondition(t, a, "mobile terminal", func() bool { return a.term != nil && a.term.mobile != nil })
	if _, ok := tt.AccessNamed(S("terminal.input")); ok {
		t.Fatal("phone terminal has a line-input box")
	}
	if _, ok := tt.AccessNamed(S("terminal.submit")); ok {
		t.Fatal("phone terminal has a send button")
	}
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || grid.Bounds.W <= 0 || grid.Bounds.H <= 0 {
		t.Fatalf("phone terminal grid missing: %+v", grid)
	}

	f.emit([]byte("\x1b[H\x1b[2J\x1b[32mhello-mobile\x1b[0m\r\n$ "))
	waitMobileCondition(t, a, "live frame text", func() bool {
		return strings.Contains(a.term.mobile.screenText(), "hello-mobile")
	})
	waitMobileCondition(t, a, "initial resize", func() bool { return f.resizeCount() > 0 })
	first := f.lastResize()
	if first.cols <= 0 || first.rows <= 0 || first.cellW <= 0 || first.cellH <= 0 {
		t.Fatalf("terminal resize reported %+v", first)
	}
	tt.Resize(390, 540)
	tt.Frame()
	tt.Frame()
	waitMobileCondition(t, a, "resize after height change", func() bool {
		return f.resizeCount() > 0 && f.lastResize() != first
	})
	if next := f.lastResize(); next.rows >= first.rows {
		t.Fatalf("shorter window did not reduce rows: %+v -> %+v", first, next)
	}

	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); st.Active {
		t.Fatal("a single tap raised the terminal keyboard")
	}
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); !st.Active {
		t.Fatal("double tapping the terminal did not focus it for the keyboard")
	}
	tt.Type("ls -la")
	waitMobileCondition(t, a, "raw typed text", func() bool {
		return strings.Contains(f.sentText(), "ls -la")
	})
	tt.Key(0, ui.KeyEnter)
	waitMobileCondition(t, a, "raw Enter", func() bool {
		return strings.HasSuffix(f.sentText(), "\r")
	})
	tt.Key(0, ui.KeyBackspace)
	waitMobileCondition(t, a, "raw Backspace", func() bool {
		return strings.HasSuffix(f.sentText(), "\x7f")
	})
}

type blockingTerminalFixture struct {
	terminalKeyboardFixture
	gate chan struct{}
}

func (f *blockingTerminalFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	select {
	case <-f.gate:
	case <-ctx.Done():
		return adapter.Screen{}, ctx.Err()
	}
	return f.terminalKeyboardFixture.ReadScreen(ctx, pane)
}

// A desktop terminal shows the terminal page while its renderer loads, never
// the single-line input fallback beside it.
func TestDesktopTerminalLoadingHasNoLineInput(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := &blockingTerminalFixture{
		terminalKeyboardFixture: terminalKeyboardFixture{workspaceFixture{sent: make(chan string, 8)}},
		gate:                    make(chan struct{}),
	}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessNamed(S("terminal.input")); ok {
		t.Fatal("desktop terminal showed the line-input box while loading")
	}
	if _, ok := tt.AccessNamed(S("terminal.submit")); ok {
		t.Fatal("desktop terminal showed the send button while loading")
	}
	close(f.gate)
	waitTerminal(t, a)
	tt.Frame()
	if _, ok := tt.AccessNamed(S("terminal.input")); ok {
		t.Fatal("desktop terminal showed the line-input box after loading")
	}
	if _, ok := tt.AccessNamed(S("terminal.submit")); ok {
		t.Fatal("desktop terminal showed the send button after loading")
	}
}
