package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// The phone terminal's quick display sheet changes font size and padding live,
// so the grid updates without leaving the page.
func TestPhoneTerminalDisplaySheetTweaksFontAndPadding(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	openPhoneTerminalDisplay(t, tt)
	fontSlider, ok := tt.AccessByRole(ui.RoleSlider, S("terminal.fontSize"))
	if !ok {
		t.Fatalf("font size slider missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: fontSlider.Bounds.X + fontSlider.Bounds.W - 3, Y: fontSlider.Bounds.Y + fontSlider.Bounds.H/2})
	tt.Frame()
	if got := a.settings.Get().TerminalFontSize; got != mobileTermMaxFont {
		t.Fatalf("font size setting = %g, want %d", got, mobileTermMaxFont)
	}
	padSlider, ok := tt.AccessByRole(ui.RoleSlider, S("terminal.padding"))
	if !ok {
		t.Fatalf("padding slider missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: padSlider.Bounds.X + padSlider.Bounds.W - 3, Y: padSlider.Bounds.Y + padSlider.Bounds.H/2})
	tt.Frame()
	if st := a.settings.Get(); st.TerminalPaddingX != 24 || st.TerminalPaddingY != 20 {
		t.Fatalf("padding setting = %g×%g, want 24×20", st.TerminalPaddingX, st.TerminalPaddingY)
	}
}

// A single tap on the phone grid sends a mouse click to a full-screen program
// (htop, vim) as down+up at the tapped cell, while a drag scroll still only
// scrolls.
func TestPhoneTerminalTapSendsClickToProgram(t *testing.T) {
	_, tt, f := openPhoneTerminalApp(t)
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("terminal grid missing")
	}
	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}
	tt.ClickAt(at)
	tt.Frame()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var down, up bool
		for _, ev := range f.pointerEvents() {
			if ev.Kind == adapter.PointerDown && ev.Column >= 1 && ev.Row >= 1 {
				down = true
			}
			if ev.Kind == adapter.PointerUp {
				up = true
			}
		}
		if down && up {
			return
		}
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("a tap on the phone grid sent no mouse click: %+v", f.pointerEvents())
}

// Holding a finger on the phone grid starts a text selection; dragging extends
// it and lifting copies the selected text when copy-on-select is on.
func TestPhoneTerminalLongPressSelectsAndCopies(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("terminal grid missing")
	}
	if a.term == nil || a.term.mobile == nil {
		t.Fatal("mobile terminal missing")
	}
	// Put known text on the emulator so the selection has something to copy.
	a.term.mobile.emuMu.Lock()
	_, _ = a.term.mobile.emu.Write([]byte("\x1b[H\x1b[2J\x1b[1;1Hhello-select-world\r\nsecond line"))
	a.term.mobile.emuMu.Unlock()
	if !strings.Contains(a.term.mobile.screenText(), "hello-select-world") {
		t.Fatalf("fixture text missing: %q", a.term.mobile.screenText())
	}
	tt.Frame()
	grid, _ = tt.AccessNamed(S("terminal.grid"))

	start := ui.Point{X: grid.Bounds.X + 16 + 2, Y: grid.Bounds.Y + 12 + 4}
	tt.FingerDown(start)
	tt.Advance(longPressDelay + 60*time.Millisecond)
	tt.Frame()
	end := ui.Point{X: grid.Bounds.X + 16 + 120, Y: start.Y}
	tt.FingerMove(end)
	tt.Frame()
	tt.FingerUp(end)
	tt.Frame()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && tt.Clipboard() == "" {
		a.drainPending()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	got := tt.Clipboard()
	if !strings.Contains(got, "hello") {
		t.Fatalf("long-press selection copied %q, want text from the first row", got)
	}
}

// The phone pane switcher no longer lists every pane as a live ScrollView child:
// it is a virtualized list capped to the cards near the viewport.
func TestPhoneStageListIsVirtualized(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachLongStageDeck(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	waitForApp(t, a, func() bool { return len(a.mobileDeckPanes()) >= 8 })
	a.openMobileDeckStage()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	if !tt.Animating() && !tt.HasText("pane w1:p1") {
		t.Fatalf("stage did not draw the first card: %v", tt.Texts())
	}
	cards := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "pane w1:p") {
			cards++
		}
	}
	if cards >= 8 {
		t.Errorf("all %d cards were mounted at once: the list is not virtualized", cards)
	}
}

// With copy-on-select off, lifting a long-press selection leaves the text
// selected and shows a floating Copy button instead of writing the clipboard.
func TestPhoneTerminalSelectionOffersCopyWhenAutoCopyIsOff(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	if a.term == nil || a.term.mobile == nil {
		t.Fatal("mobile terminal missing")
	}
	a.setSettings(func(st *store.Settings) { st.TerminalCopyOnSelect = false })
	a.term.mobile.emuMu.Lock()
	_, _ = a.term.mobile.emu.Write([]byte("\x1b[H\x1b[2J\x1b[1;1Hcopy-me-please"))
	a.term.mobile.emuMu.Unlock()
	tt.Frame()
	grid, _ := tt.AccessNamed(S("terminal.grid"))
	start := ui.Point{X: grid.Bounds.X + 16 + 2, Y: grid.Bounds.Y + 12 + 4}
	tt.FingerDown(start)
	tt.Advance(longPressDelay + 60*time.Millisecond)
	tt.Frame()
	end := ui.Point{X: grid.Bounds.X + 16 + 120, Y: start.Y}
	tt.FingerMove(end)
	tt.Frame()
	tt.FingerUp(end)
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if tt.Clipboard() != "" {
		t.Fatalf("copy-on-select off still copied %q", tt.Clipboard())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("action.copyText")); !ok {
		t.Fatalf("selection shows no copy button: %v", tt.Texts())
	}
	if err := tt.Click(S("action.copyText")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "copy") {
		t.Fatalf("floating copy button copied %q", got)
	}
}

// Opening the pane switcher or splitting from it must not raise the soft
// keyboard behind the overlay on a phone.
func TestPhoneStageDoesNotRaiseKeyboardOnOpenOrSplit(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	grid, _ := tt.AccessNamed(S("terminal.grid"))
	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}
	// Double tap first so the keyboard really is up and focus is measured.
	tt.ClickAt(at)
	tt.Frame()
	tt.ClickAt(at)
	tt.Frame()
	if !tt.TextInputState().Active {
		t.Fatal("double tap did not focus the terminal")
	}
	if err := tt.Click(S("terminal.panes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.TextInputState().Active {
		t.Fatal("opening the pane switcher left the keyboard up behind it")
	}
	if _, ok := tt.AccessNamed(S("terminal.panes")); ok && a.mobileDeckStageOpen() {
		// Dismissing the switcher must not hand focus back to the grid either.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if tt.TextInputState().Active {
			t.Fatal("closing the pane switcher raised the keyboard")
		}
	}
}
