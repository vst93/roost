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

type mobileUxFixture struct {
	mobileTerminalFixture
	mu    sync.Mutex
	ptr   []adapter.PointerEvent
	reads int
}

func (f *mobileUxFixture) SendTerminalPointer(_ context.Context, _ core.Session, ev adapter.PointerEvent) error {
	f.mu.Lock()
	f.ptr = append(f.ptr, ev)
	f.mu.Unlock()
	return nil
}

func (f *mobileUxFixture) ReadScreen(ctx context.Context, pane string) (adapter.Screen, error) {
	f.mu.Lock()
	f.reads++
	f.mu.Unlock()
	return f.mobileTerminalFixture.ReadScreen(ctx, pane)
}

func (f *mobileUxFixture) pointerEvents() []adapter.PointerEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]adapter.PointerEvent(nil), f.ptr...)
}

func attachMobileUxFixture(t *testing.T, a *App) *mobileUxFixture {
	t.Helper()
	f := &mobileUxFixture{mobileTerminalFixture: mobileTerminalFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 16)}}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "herdr", client.StateConnected)
	return f
}

func openPhoneTerminalApp(t *testing.T) (*App, *ui.Tester, *mobileUxFixture) {
	t.Helper()
	a := newTestNoSource(t)
	a.platform = "ios"
	f := attachMobileUxFixture(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	waitMobileCondition(t, a, "mobile terminal", func() bool { return a.term != nil && a.term.mobile != nil })
	return a, tt, f
}

func TestPhoneTerminalToolbarSendsKeysAndRemembersCollapse(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	for _, label := range []string{"Esc", "Tab", "Ctrl+C", S("terminal.keys")} {
		if _, ok := tt.AccessNamed(label); !ok {
			t.Fatalf("terminal key toolbar has no %q control: %v", label, tt.Texts())
		}
	}
	if err := tt.Click("Esc"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitMobileCondition(t, a, "Esc sent", func() bool { return strings.Contains(f.sentText(), "\x1b") })
	before := f.sentText()
	if err := tt.Click("Ctrl+C"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitMobileCondition(t, a, "Ctrl+C sent", func() bool { return strings.Contains(f.sentText(), "\x03") && f.sentText() != before })

	if err := tt.Click(S("terminal.keys")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessNamed("Esc"); ok {
		t.Fatal("collapsing the terminal key toolbar left its keys on screen")
	}
	if a.terminalKeysCollapsed == nil || !a.terminalKeysCollapsed.Peek() {
		t.Fatal("collapsed state was not remembered in the app")
	}
	if !a.settings.Get().TerminalKeysCollapsed {
		t.Fatal("collapsed state was not persisted to settings")
	}
	// It stays collapsed across the chat/terminal switch.
	a.returnToChat()
	tt.Frame()
	a.openTerminal()
	tt.Frame()
	if _, ok := tt.AccessNamed("Esc"); ok {
		t.Fatal("the toolbar expanded again after switching back")
	}
	if err := tt.Click(S("terminal.keys")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessNamed("Esc"); !ok {
		t.Fatal("expanding the toolbar did not show its keys again")
	}
}

func TestPhoneTerminalDoubleTapTogglesKeyboard(t *testing.T) {
	_, tt, _ := openPhoneTerminalApp(t)
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("terminal grid missing")
	}
	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}

	// A single tap never raises the keyboard.
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); st.Active {
		t.Fatal("a single tap raised the keyboard")
	}
	tt.Advance(500 * time.Millisecond)
	// From hidden: a double tap leaves the keyboard open.
	tt.ClickAt(at)
	tt.Frame()
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); !st.Active {
		t.Fatal("a double tap from hidden did not leave the keyboard open")
	}
	// A single tap with the keyboard open does not dismiss it.
	tt.Advance(500 * time.Millisecond)
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); !st.Active {
		t.Fatal("a single tap dismissed the keyboard")
	}
	tt.Advance(500 * time.Millisecond)
	// From visible: a double tap dismisses it.
	tt.ClickAt(at)
	tt.Frame()
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); st.Active {
		t.Fatal("a double tap did not dismiss the keyboard")
	}
}

func TestPhoneTerminalTouchDragScrollsThePane(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	grid, _ := tt.AccessNamed(S("terminal.grid"))
	c := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2 - 120}
	tt.FingerDown(c)
	tt.FingerMove(ui.Point{X: c.X, Y: c.Y - 60})
	tt.Frame()
	tt.FingerMove(ui.Point{X: c.X, Y: c.Y - 120})
	tt.Frame()
	tt.FingerUp(ui.Point{X: c.X, Y: c.Y - 120})
	tt.Frame()
	deadline := time.Now().Add(2 * time.Second)
	for len(f.pointerEvents()) == 0 && time.Now().Before(deadline) {
		a.drainPending()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	events := f.pointerEvents()
	if len(events) == 0 {
		t.Fatal("a vertical touch drag sent no scroll to the terminal")
	}
	sawDown := false
	for _, ev := range events {
		if ev.Kind == adapter.PointerScrollDown && ev.Lines >= 1 {
			sawDown = true
		}
	}
	if !sawDown {
		t.Fatalf("dragging up did not scroll toward newer output: %+v", events)
	}
}

// The phone terminal's key entry sits at the bottom of the page, and opening
// the key panel gives it layout space by lifting the terminal above it
// instead of floating over the grid's last rows.
func TestPhoneTerminalKeyDockPushesTheGridUp(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || grid.Bounds.H <= 0 {
		t.Fatalf("phone terminal grid missing: %+v", grid)
	}
	keys, ok := tt.AccessNamed("Esc")
	if !ok {
		t.Fatal("expanded key dock has no Esc key")
	}
	if keys.Bounds.Y < grid.Bounds.Y+grid.Bounds.H {
		t.Errorf("Esc key at y=%g overlaps the grid ending at %g", keys.Bounds.Y, grid.Bounds.Y+grid.Bounds.H)
	}
	toggle, ok := tt.AccessNamed(S("terminal.keys"))
	if !ok || toggle.Bounds.Y < 600 {
		t.Errorf("terminal key entry is %+v, want it at the bottom of the phone", toggle.Bounds)
	}
	expandedGrid := grid.Bounds
	if err := tt.Click(S("terminal.keys")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	collapsedGrid, _ := tt.AccessNamed(S("terminal.grid"))
	if collapsedGrid.Bounds.Y != expandedGrid.Y {
		t.Errorf("collapsing the key dock moved the terminal top: %g -> %g", expandedGrid.Y, collapsedGrid.Bounds.Y)
	}
	if collapsedGrid.Bounds.H <= expandedGrid.H {
		t.Errorf("collapsing the key dock did not return height to the grid: %g -> %g", expandedGrid.H, collapsedGrid.Bounds.H)
	}
	if _, ok := tt.AccessNamed("Esc"); ok {
		t.Fatal("collapsed key dock still shows its keys")
	}
	if err := tt.Click(S("terminal.keys")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	reopened, _ := tt.AccessNamed(S("terminal.grid"))
	if reopened.Bounds.H >= collapsedGrid.Bounds.H {
		t.Errorf("expanding the key dock did not shrink the grid: %g -> %g", collapsedGrid.Bounds.H, reopened.Bounds.H)
	}
	_ = a
}

// A touch on the terminal is strictly a double-tap gesture for the keyboard:
// single taps never raise it, and a single tap with it open leaves it open.
func TestPhoneTerminalTouchTapIsStrictlyDouble(t *testing.T) {
	_, tt, _ := openPhoneTerminalApp(t)
	grid, _ := tt.AccessNamed(S("terminal.grid"))
	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}
	tap := func() {
		tt.FingerDown(at)
		tt.FingerUp(at)
		tt.Frame()
	}
	tap()
	if st := tt.TextInputState(); st.Active || st.ShowKeyboard != 0 {
		t.Fatalf("a single touch raised the keyboard: %+v", st)
	}
	tt.Advance(500 * time.Millisecond)
	tap()
	tap()
	raised := tt.TextInputState()
	if !raised.Active || raised.ShowKeyboard == 0 {
		t.Fatalf("a double touch did not raise the keyboard: %+v", raised)
	}
	tt.Advance(500 * time.Millisecond)
	tap()
	if st := tt.TextInputState(); !st.Active || st.ShowKeyboard != raised.ShowKeyboard {
		t.Fatalf("a single touch changed the open keyboard: %+v", st)
	}
	tt.Advance(500 * time.Millisecond)
	tap()
	tap()
	if st := tt.TextInputState(); st.Active {
		t.Fatal("a double touch did not dismiss the keyboard")
	}
}

func TestPhoneTerminalModeSwitchKeepsItsGridMounted(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	term := a.term
	if term == nil || term.mobile == nil {
		t.Fatal("terminal missing")
	}
	grid := term.mobile.grid
	reads := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.reads
	}
	beforeReads := reads()

	a.returnToChat()
	tt.Frame()
	tt.Frame()
	if a.term != term || a.termOpen.Get() {
		t.Fatal("switching to chat dropped the phone's terminal pane")
	}
	if !grid.Valid() {
		t.Fatal("the hidden terminal grid was unmounted")
	}
	a.openTerminal()
	tt.Frame()
	tt.Frame()
	if a.term != term || !a.termOpen.Get() {
		t.Fatal("switching back did not restore the same terminal pane")
	}
	if term.mobile.grid != grid || !grid.Valid() {
		t.Fatal("switching back rebuilt the terminal grid")
	}
	if reads() != beforeReads {
		t.Fatalf("mode switch refetched the screen: reads %d -> %d", beforeReads, reads())
	}
}
