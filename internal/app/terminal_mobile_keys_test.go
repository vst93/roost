package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// At 390 wide the key dock's rows stretch edge to edge: the outer column
// keeps its 8pt padding and the panel 4pt, and the keys divide the rest.
func TestPhoneTerminalKeyDockFillsRowsAndPagesByWidth(t *testing.T) {
	_, tt, _ := openPhoneTerminalApp(t)
	pageW, cols, pages := mobileTerminalKeyLayout(390, 0, 0)
	if cols < 7 {
		t.Fatalf("390 wide dock fits %d keys per row, want at least 7 (pageW %g)", cols, pageW)
	}
	if want := mobileTerminalKeyPageCount(len(mobileTerminalKeysAll), cols); pages != want {
		t.Fatalf("pages = %d, want %d", pages, want)
	}
	first, ok := tt.AccessNamed("Esc")
	if !ok {
		t.Fatal("first key page has no Esc key")
	}
	var row []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Bounds.H > 0 && n.Bounds.Y == first.Bounds.Y {
			row = append(row, n)
		}
	}
	if len(row) != cols {
		t.Fatalf("first row has %d buttons, want %d", len(row), cols)
	}
	left, right := row[0].Bounds, row[len(row)-1].Bounds
	if left.X < 8+4-2 {
		t.Errorf("first key starts at x=%g, want it at the outer 8+4 padding", left.X)
	}
	if edge := right.X + right.W; edge < 390-8-4-2 || edge > 390-8-4+2 {
		t.Errorf("last key ends at x=%g, want it at 390-8-4=%d", edge, 390-12)
	}
	for i := 1; i < len(row); i++ {
		gap := row[i].Bounds.X - (row[i-1].Bounds.X + row[i-1].Bounds.W)
		if gap < Space4-2 || gap > Space4+2 {
			t.Errorf("gap %d between keys is %g, want %g", i, gap, Space4)
		}
	}

	// A narrow phone fits fewer keys and still stays inside the panel.
	_, narrowCols, _ := mobileTerminalKeyLayout(320, 0, 0)
	if narrowCols >= cols {
		t.Fatalf("320 wide dock still fits %d keys per row", narrowCols)
	}
	tt.Resize(320, 844)
	tt.Frame()
	for _, name := range []string{"Esc", "Ctrl+C", S("terminal.keys")} {
		info, ok := tt.AccessNamed(name)
		if !ok {
			continue
		}
		if info.Bounds.X < 0 || info.Bounds.X+info.Bounds.W > 320 {
			t.Errorf("%s at %+v overflows a 320 wide phone", name, info.Bounds)
		}
	}
}

// The dock's newer keys reach the emulator: the extra Tab/Alt/Ctrl chords and
// the function keys all send their sequences.
func TestPhoneTerminalKeyDockSendsNewKeys(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	_, cols, pages := mobileTerminalKeyLayout(390, 0, 0)

	// index of a label in the flat key table, and which board it lands on.
	slot := func(label string) (page int, ok bool) {
		idx := -1
		for i, k := range mobileTerminalKeysAll {
			if k.label == label {
				idx = i
			}
		}
		if idx < 0 {
			return 0, false
		}
		cursor := 0
		for p := 0; p < pages; p++ {
			for row := 0; row < 2; row++ {
				n := cols
				if p == 0 && row == 0 {
					n = cols - 1
				}
				if idx >= cursor && idx < cursor+n {
					return p, true
				}
				cursor += n
			}
		}
		return 0, false
	}
	rowY := float32(790)
	if esc, ok := tt.AccessNamed("Esc"); ok && esc.Bounds.H > 0 {
		rowY = esc.Bounds.Y
	}
	swipe := func() {
		t.Helper()
		at := ui.Point{X: 200, Y: rowY}
		tt.FingerDown(at)
		tt.FingerMove(ui.Point{X: at.X - 120, Y: rowY})
		tt.Frame()
		tt.FingerMove(ui.Point{X: at.X - 260, Y: rowY})
		tt.Frame()
		tt.FingerUp(ui.Point{X: at.X - 260, Y: rowY})
		for j := 0; j < 200 && tt.Animating(); j++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}
	cur := 0
	press := func(label, want string) {
		t.Helper()
		page, ok := slot(label)
		if !ok {
			t.Fatalf("%s is not in the key table", label)
		}
		for cur < page {
			swipe()
			cur++
		}
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s on board %d: %v", label, page, err)
		}
		tt.Frame()
		if want != "" {
			waitMobileCondition(t, a, label+" sent", func() bool { return strings.Contains(f.sentText(), want) })
		}
	}

	press("S-Tab", "\x1b[Z")
	press("C-←", "\x1b[1;5D")
	before := f.sentText()
	press("F1", "")
	if f.sentText() == before {
		t.Fatal("F1 sent nothing to the terminal")
	}
	if got := f.sentText()[len(before):]; !strings.Contains(got, "\x1b") {
		t.Fatalf("F1 sent %q, want an escape sequence", got)
	}
}
