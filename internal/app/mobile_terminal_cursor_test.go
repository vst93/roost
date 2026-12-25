package app

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// cursorCellDiff returns how many pixels inside the terminal cursor cell differ
// from the same offsets inside a blank cell at the far corner of the grid. Any
// cursor shape (block, bar, underline) and any translucent colour shows up as a
// nonzero count.
func cursorCellDiff(tt *ui.Tester, grid ui.AccessInfo, m *mobileTerminal) int {
	img := tt.Image()
	m.mu.Lock()
	col, row, cols, rows := m.cursorCol, m.cursorRow, m.cols, m.rows
	cellW, cellH := m.metrics.cellW, m.metrics.cellH
	padX, padY := m.padX, m.padY
	m.mu.Unlock()
	cx := int(grid.Bounds.X + padX + float32(col)*cellW)
	cy := int(grid.Bounds.Y + padY + float32(row)*cellH)
	bx := int(grid.Bounds.X + padX + float32(cols-1)*cellW)
	by := int(grid.Bounds.Y + padY + float32(rows-1)*cellH)
	w, h := int(cellW), int(cellH)
	diff := 0
	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			if img.RGBAAt(cx+dx, cy+dy) != img.RGBAAt(bx+dx, by+dy) {
				diff++
			}
		}
	}
	return diff
}

// cursorCellPixels returns the raw pixels of the cursor cell, for comparing the
// same cell with and without the cursor drawn.
func cursorCellPixels(tt *ui.Tester, grid ui.AccessInfo, m *mobileTerminal) []byte {
	img := tt.Image()
	m.mu.Lock()
	col, row := m.cursorCol, m.cursorRow
	cellW, cellH := m.metrics.cellW, m.metrics.cellH
	padX, padY := m.padX, m.padY
	m.mu.Unlock()
	cx := int(grid.Bounds.X + padX + float32(col)*cellW)
	cy := int(grid.Bounds.Y + padY + float32(row)*cellH)
	w, h := int(cellW), int(cellH)
	out := make([]byte, 0, w*h*4)
	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			c := img.RGBAAt(cx+dx, cy+dy)
			out = append(out, c.R, c.G, c.B, c.A)
		}
	}
	return out
}

func openPhoneCursorFixture(t *testing.T) (*App, *ui.Tester, *mobileUxFixture, *mobileTerminal, ui.AccessInfo) {
	t.Helper()
	a, tt, f := openPhoneTerminalApp(t)
	f.emit([]byte("\x1b[H\x1b[2Jhello\r\n$ "))
	waitMobileCondition(t, a, "live frame text", func() bool {
		return strings.Contains(a.term.mobile.screenText(), "hello")
	})
	tt.Frame()
	tt.Frame()
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("phone terminal grid missing")
	}
	return a, tt, f, a.term.mobile, grid
}

func TestPhoneTerminalCursorDrawsWithoutGridFocus(t *testing.T) {
	a, tt, f, m, grid := openPhoneCursorFixture(t)
	m.mu.Lock()
	focused, ready := m.focused, m.ready
	m.mu.Unlock()
	if focused {
		t.Fatal("phone grid took focus before any tap")
	}
	if !ready {
		t.Fatal("pane never became ready")
	}
	if d := cursorCellDiff(tt, grid, m); d == 0 {
		m.mu.Lock()
		cols, rows, shape := m.cols, m.rows, m.cursorStyle
		m.mu.Unlock()
		t.Fatalf("unfocused cursor cell matches a blank cell (col=%d row=%d cols=%d rows=%d shape=%q focused=%v ready=%v)", m.cursorCol, m.cursorRow, cols, rows, shape, focused, ready)
	}

	// A weak link that drops the pane's ready flag still shows the cursor.
	m.setReady(false)
	tt.Frame()
	if !m.live.Load() {
		t.Fatal("fixture lost its live stream")
	}
	if cursorCellDiff(tt, grid, m) == 0 {
		t.Fatal("cursor vanished when ready dropped on a live stream")
	}

	// The program hiding the cursor hides it here too.
	f.emit([]byte("\x1b[?25l"))
	waitMobileCondition(t, a, "cursor hidden", func() bool { return m.emu.CursorHidden() })
	m.scheduleRepaint()
	tt.Frame()
	tt.Frame()
	if d := cursorCellDiff(tt, grid, m); d != 0 {
		tt.Frame()
		t.Logf("after extra frame diff=%d", cursorCellDiff(tt, grid, m))
		{
			im := tt.Image()
			for dy := 0; dy < 6; dy++ {
				row := ""
				for dx := 0; dx < 8; dx++ {
					c := im.RGBAAt(32+dx, 127+dy)
					row += fmt.Sprintf("%02x%02x%02x ", c.R, c.G, c.B)
				}
				t.Logf("dy=%d %s", dy, row)
			}
		}
		img := tt.Image()
		m.mu.Lock()
		cw, ch := m.metrics.cellW, m.metrics.cellH
		px, py := m.padX, m.padY
		cols, rows := m.cols, m.rows
		m.mu.Unlock()
		cx := int(grid.Bounds.X + px + float32(m.cursorCol)*cw)
		cy := int(grid.Bounds.Y + py + float32(m.cursorRow)*ch)
		bx := int(grid.Bounds.X + px + float32(cols-1)*cw)
		by := int(grid.Bounds.Y + py + float32(rows-1)*ch)
		var pts [][2]int
		for dy := 0; dy < int(ch); dy++ {
			for dx := 0; dx < int(cw); dx++ {
				a1, b1 := img.RGBAAt(cx+dx, cy+dy), img.RGBAAt(bx+dx, by+dy)
				if a1 != b1 {
					pts = append(pts, [2]int{dx, dy})
				}
			}
		}
		t.Fatalf("cursor painted %d pixels while the program hid it (hidden=%v col=%d row=%d cell=%d,%d w=%.0f h=%.0f pts=%v a0=%v b0=%v)", d, m.emu.CursorHidden(), m.cursorCol, m.cursorRow, cx, cy, cw, ch, pts[:min(len(pts), 6)], img.RGBAAt(cx, cy), img.RGBAAt(bx, by))
	}
	f.emit([]byte("\x1b[?25h"))
	waitMobileCondition(t, a, "cursor shown", func() bool { return !m.emu.CursorHidden() })
	m.scheduleRepaint()
	tt.Frame()
	tt.Frame()

	// Scrolling away from the bottom hides the cursor. The cell under the
	// cursor holds scrollback text by then, so compare it with the same cell
	// painted while the program hides its cursor.
	m.mu.Lock()
	m.scrollOffset = 1
	m.mu.Unlock()
	m.scheduleRepaint()
	tt.Frame()
	scrolled := cursorCellPixels(tt, grid, m)
	f.emit([]byte("\x1b[?25l"))
	waitMobileCondition(t, a, "cursor hidden in scrollback", func() bool { return m.emu.CursorHidden() })
	m.scheduleRepaint()
	tt.Frame()
	if hidden := cursorCellPixels(tt, grid, m); !bytes.Equal(scrolled, hidden) {
		t.Fatal("cursor painted while scrolled into scrollback")
	}
	f.emit([]byte("\x1b[?25h"))
	waitMobileCondition(t, a, "cursor shown again", func() bool { return !m.emu.CursorHidden() })
	m.mu.Lock()
	m.scrollOffset = 0
	m.mu.Unlock()
	m.scheduleRepaint()
	tt.Frame()
	if cursorCellDiff(tt, grid, m) == 0 {
		t.Fatal("cursor did not return after scrolling back to the bottom")
	}
}

// Refocusing the grid brings back the blinking cursor: while unfocused the
// cursor is steady, once focused and ready it blinks off and back on, which
// only happens if the paint asks for the next repaint.
func TestPhoneTerminalCursorBlinkOnlyWhenFocusedAndReady(t *testing.T) {
	a, tt, _, m, grid := openPhoneCursorFixture(t)
	m.setReady(false)
	tt.Frame()
	tt.Advance(530 * time.Millisecond)
	tt.Frame()
	if cursorCellDiff(tt, grid, m) == 0 {
		t.Fatal("unfocused cursor blinked away or vanished")
	}

	m.setReady(true)
	at := ui.Point{X: grid.Bounds.X + 40, Y: grid.Bounds.Y + 40}
	tt.ClickAt(at)
	tt.ClickAt(at)
	tt.Frame()
	waitMobileCondition(t, a, "grid focus", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.focused
	})
	// Blinking follows the clock: across two periods the cursor must show up
	// both painted and absent.
	period := 530 * time.Millisecond
	sawOn, sawOff := false, false
	for i := 0; i < 12 && !(sawOn && sawOff); i++ {
		tt.Advance(period / 4)
		m.scheduleRepaint()
		tt.Frame()
		if cursorCellDiff(tt, grid, m) == 0 {
			sawOff = true
		} else {
			sawOn = true
		}
	}
	if !sawOn {
		t.Fatal("focused ready cursor never painted")
	}
	if !sawOff {
		t.Fatal("focused ready cursor did not blink off")
	}
}
