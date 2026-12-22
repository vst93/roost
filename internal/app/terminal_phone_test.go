package app

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// phoneTerminalFixture is a herdr-like runtime with a resizable terminal and
// an optional live frame sink, used to exercise the phone's ANSI renderer.
type phoneTerminalFixture struct {
	workspaceFixture
	mu      sync.Mutex
	resizes []phoneResizeTarget
	sink    func([]byte)
	screen  adapter.Screen
}

func (f *phoneTerminalFixture) ResizeTerminal(_ context.Context, _ core.Session, cols, rows, cw, ch int) error {
	f.mu.Lock()
	f.resizes = append(f.resizes, phoneResizeTarget{cols: cols, rows: rows, cellW: cw, cellH: ch})
	f.mu.Unlock()
	return nil
}
func (f *phoneTerminalFixture) ReleaseTerminal(core.Session) {}
func (f *phoneTerminalFixture) SetTerminalOutput(_ core.Session, onFrame func([]byte), _ func(error)) {
	f.mu.Lock()
	f.sink = onFrame
	f.mu.Unlock()
}
func (f *phoneTerminalFixture) SendTerminalKeys(context.Context, core.Session, string, ...string) error {
	return nil
}
func (f *phoneTerminalFixture) CloseSession(context.Context, core.Session) error { return nil }
func (f *phoneTerminalFixture) CreateTerminal(context.Context, core.Session) (string, error) {
	return "w1:p1", nil
}
func (f *phoneTerminalFixture) SplitPane(context.Context, core.Session, adapter.SplitDirection) (string, error) {
	return "w1:p1", nil
}
func (f *phoneTerminalFixture) ReadScreen(context.Context, string) (adapter.Screen, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	screen := f.screen
	screen.Target, screen.Workspace, screen.Tab = "w1:p1", "w1", "w1:t1"
	if screen.Text == "" {
		screen.Text = strings.ReplaceAll(snapshotEscape.ReplaceAllString(screen.ANSI, ""), "\r", "")
	}
	return screen, nil
}
func (f *phoneTerminalFixture) resizeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.resizes)
}
func (f *phoneTerminalFixture) lastResize() phoneResizeTarget {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.resizes) == 0 {
		return phoneResizeTarget{}
	}
	return f.resizes[len(f.resizes)-1]
}
func (f *phoneTerminalFixture) frames() func([]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sink
}

func phoneTerminalApp(t *testing.T, f *phoneTerminalFixture) *App {
	t.Helper()
	a := newTestNoSource(t)
	a.platform = "ios"
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "herdr", "connected")
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	return a
}

// The phone terminal parses styled ANSI into real cells, lays them out for the
// phone's width, and reports the resulting cols/rows to the runtime; resizing
// the viewport, font size or width cap reflows the grid and resizes again.
func TestPhoneTerminalRendersANSICellsAndAdaptsToWidth(t *testing.T) {
	text := "\x1b[36m$ git status\x1b[0m\n\x1b[31mOn branch main\x1b[0m\n" + strings.Repeat("0123456789", 12)
	f := &phoneTerminalFixture{
		workspaceFixture: workspaceFixture{sent: make(chan string, 4)},
		screen:           adapter.Screen{Text: text, ANSI: text},
	}
	a := phoneTerminalApp(t, f)
	defer a.Close()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > 0 })
	tt.Frame()
	ph := a.term.phone
	if ph == nil {
		t.Fatal("phone terminal renderer was not created")
	}
	ph.mu.Lock()
	firstCols, firstRows := ph.cols, ph.rows
	firstResize := f.resizeCount()
	cellDollar := ph.cells[0][0]
	cellOn := ph.cells[1][0]
	plain := ph.plain
	ph.mu.Unlock()
	if firstCols < 24 || firstRows < 8 {
		t.Fatalf("phone grid is %dx%d, want a real adaptive screen", firstCols, firstRows)
	}
	if cellDollar.text != "$" || cellDollar.fg.kind != phoneColorIndexed || cellDollar.fg.index != 6 {
		t.Fatalf("snapshot ANSI did not parse into a cyan cell: %+v", cellDollar)
	}
	if cellOn.text != "O" || cellOn.fg.kind != phoneColorIndexed || cellOn.fg.index != 1 {
		t.Fatalf("snapshot red cell missing: %+v", cellOn)
	}
	if !strings.Contains(plain, "$ git status") || !strings.Contains(plain, "On branch main") {
		t.Fatalf("visible phone terminal lost its snapshot text: %q", plain)
	}
	if got := strings.ReplaceAll(plain, "\n", ""); !strings.Contains(got, strings.Repeat("0123456789", 12)) {
		t.Fatalf("long snapshot line did not wrap in the grid: %q", plain)
	}
	gridNode, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || gridNode.Bounds.W <= 100 || gridNode.Bounds.H <= 100 {
		t.Fatalf("phone terminal grid is not on screen: %+v (%v)", gridNode.Bounds, ok)
	}
	// Tapping the grid raises the terminal line editor's keyboard.
	tt.ClickAt(ui.Point{X: gridNode.Bounds.X + gridNode.Bounds.W/2, Y: gridNode.Bounds.Y + gridNode.Bounds.H/2})
	tt.Frame()
	if !tt.Focused(S("terminal.input")) {
		t.Fatal("tapping the terminal grid did not focus its line editor")
	}
	if got := f.lastResize(); got.cols != firstCols || got.rows != firstRows || got.cellW <= 0 || got.cellH <= 0 {
		t.Fatalf("first resize = %+v, want %dx%d with real cell size", got, firstCols, firstRows)
	}

	// Narrowing the viewport shrinks the column count and sends a new size.
	tt.Resize(320, 844)
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > firstResize })
	tt.Frame()
	ph.mu.Lock()
	narrowCols := ph.cols
	ph.mu.Unlock()
	if narrowCols >= firstCols {
		t.Fatalf("narrowing the phone kept %d columns (was %d)", narrowCols, firstCols)
	}
	if got := f.lastResize(); got.cols != narrowCols {
		t.Fatalf("narrow resize = %+v, want cols %d", got, narrowCols)
	}

	// A width cap narrows the grid even on a wide phone, and clearing it
	// returns to fitting the viewport.
	beforeCap := f.resizeCount()
	a.setSettings(func(st *store.Settings) { st.TerminalWidth = 32 })
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > beforeCap })
	tt.Frame()
	ph.mu.Lock()
	cappedCols := ph.cols
	ph.mu.Unlock()
	if cappedCols > 32 || cappedCols == narrowCols && narrowCols > 32 {
		t.Fatalf("width cap left %d columns, want <= 32", cappedCols)
	}
	if got := f.lastResize(); got.cols != cappedCols {
		t.Fatalf("capped resize = %+v, want cols %d", got, cappedCols)
	}
	beforeCap = f.resizeCount()
	a.setSettings(func(st *store.Settings) { st.TerminalWidth = 0 })
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > beforeCap })
	tt.Frame()
	ph.mu.Lock()
	restoredCols := ph.cols
	ph.mu.Unlock()
	if restoredCols <= cappedCols {
		t.Fatalf("clearing width cap left %d columns, want > %d", restoredCols, cappedCols)
	}

	// A larger font shrinks the column count and resizes the runtime again.
	beforeFont := f.resizeCount()
	a.setSettings(func(st *store.Settings) { st.TerminalFontSize = 16 })
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > beforeFont })
	tt.Frame()
	ph.mu.Lock()
	fontCols := ph.cols
	fontSize := ph.fontSize
	ph.mu.Unlock()
	if fontSize != 16 || fontCols >= restoredCols {
		t.Fatalf("font size 16 left %d columns at %gpx, want fewer than %d", fontCols, fontSize, restoredCols)
	}
	if got := f.lastResize(); got.cols != fontCols || got.cellW <= 0 {
		t.Fatalf("font resize = %+v, want cols %d", got, fontCols)
	}
}

// A pinch on the phone terminal changes the real font size (not a bitmap
// transform), which reflows the grid and asks the runtime to resize. The
// terminal overflow menu offers the same zoom controls.
func TestPhoneTerminalPinchAndMenuResizeTheRealGrid(t *testing.T) {
	f := &phoneTerminalFixture{
		workspaceFixture: workspaceFixture{sent: make(chan string, 4)},
		screen:           adapter.Screen{Text: "$ hi", ANSI: "\x1b[32m$ hi\x1b[0m"},
	}
	a := phoneTerminalApp(t, f)
	defer a.Close()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > 0 })
	tt.Frame()
	ph := a.term.phone
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("phone terminal grid missing")
	}
	ph.mu.Lock()
	beforeCols := ph.cols
	ph.mu.Unlock()
	beforeResize := f.resizeCount()
	tt.Pinch(ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}, 1.3)
	tt.Frame()
	waitForApp(t, a, func() bool {
		return a.settings.Get().TerminalFontSize > 13 && f.resizeCount() > beforeResize
	})
	tt.Frame()
	if got := a.settings.Get().TerminalFontSize; got <= 13 {
		t.Fatalf("pinch did not increase the terminal font: %g", got)
	}
	ph.mu.Lock()
	afterCols := ph.cols
	ph.mu.Unlock()
	if afterCols >= beforeCols {
		t.Fatalf("pinch left %d columns (was %d), want a narrower reflow", afterCols, beforeCols)
	}
	if got := f.lastResize(); got.cols != afterCols || got.cellW <= 0 {
		t.Fatalf("pinch resize = %+v, want cols %d", got, afterCols)
	}

	// The session drawer's overflow offers the same dynamic zoom for the
	// terminal, without putting a 3-dot button in the header.
	beforeResize = f.resizeCount()
	fontBefore := a.settings.Get().TerminalFontSize
	if err := tt.Click(S("header.sidebar")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatal("drawer has no overflow menu for terminal actions")
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
	if !tt.HasText(S("terminal.smallerText")) || !tt.HasText(S("terminal.largerText")) {
		t.Fatalf("terminal overflow has no zoom controls: %v", tt.Texts())
	}
	for _, want := range []string{S("terminal.new"), S("pane.splitRight"), S("pane.splitDown"), S("pane.close")} {
		if !tt.HasText(want) {
			t.Errorf("drawer terminal menu is missing %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click(S("terminal.smallerText")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitForApp(t, a, func() bool {
		return a.settings.Get().TerminalFontSize < fontBefore && f.resizeCount() > beforeResize
	})
	if got := f.lastResize(); got.cols != a.term.phone.cols {
		t.Fatalf("menu zoom resize = %+v, want cols %d", got, a.term.phone.cols)
	}
}

// Live ANSI frames are parsed into cells, including wide glyphs and the cursor
// state, and repaint without replacing the grid element.
func TestPhoneTerminalLiveFramesUpdateCells(t *testing.T) {
	f := &phoneTerminalFixture{
		workspaceFixture: workspaceFixture{sent: make(chan string, 4)},
		screen:           adapter.Screen{Text: "start"},
	}
	a := phoneTerminalApp(t, f)
	defer a.Close()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	waitForApp(t, a, func() bool { return f.resizeCount() > 0 })
	tt.Frame()
	ph := a.term.phone
	sink := f.frames()
	if sink == nil {
		t.Fatal("phone terminal did not attach its live frame sink")
	}
	sink([]byte("\x1b[?2026h\x1b[?25l\x1b[2J\x1b[1;1H\x1b[32m你好\x1b[0m\x1b[2;1H$ ok\x1b[3;2H\x1b[?25h\x1b[?2026l"))
	waitForApp(t, a, func() bool { return ph.live.Load() })
	tt.Frame()
	tt.Frame()
	ph.mu.Lock()
	a0, a1, a2, b0 := ph.cells[0][0], ph.cells[0][1], ph.cells[0][2], ph.cells[1][0]
	curRow, curCol, visible := ph.curRow, ph.curCol, ph.curVisible
	ph.mu.Unlock()
	if a0.text != "你" || !a1.cont || a2.text != "好" {
		t.Fatalf("wide glyph cells wrong: %+v %+v %+v", a0, a1, a2)
	}
	if a0.fg.kind != phoneColorIndexed || a0.fg.index != 2 {
		t.Fatalf("live SGR green did not reach the cell: %+v", a0)
	}
	if b0.text != "$" || curRow != 2 || curCol != 1 || !visible {
		t.Fatalf("live frame cursor/text wrong: b0=%+v cursor=%d,%d visible=%v", b0, curRow, curCol, visible)
	}
}

// The phone terminal settings page exposes the bounded width cap and the real
// font-size slider, and changing the width writes the setting the renderer uses.
func TestPhoneTerminalSettingsExposeWidthAndFontSize(t *testing.T) {
	a := newTestNoSource(t)
	a.platform = "ios"
	a.openSettings()
	a.settingsRoot = false
	a.showPreferences(settingsTerminalPage)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText(S("settings.terminalFontSize")) || !tt.HasText(S("settings.terminalWidth")) {
		t.Fatalf("terminal settings missing width/font controls: %v", tt.Texts())
	}
	if err := tt.Click("40"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.settings.Get().TerminalWidth; got != 40 {
		t.Fatalf("terminal width choice wrote %d, want 40", got)
	}
}
