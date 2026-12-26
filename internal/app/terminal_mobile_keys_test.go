package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The dock's keys are grouped by what they do and each group is a board of its
// own: the arrows share one page with the Ctrl arrows, Home and End, never
// split across pages by an unrelated flat list.
func TestPhoneTerminalKeyGroupsKeepRelatedKeysTogether(t *testing.T) {
	_, cols, pages := mobileTerminalKeyLayout(390, 0, 0)
	boards := mobileTerminalKeyBoards(cols)
	if pages != len(boards) {
		t.Fatalf("pages = %d, want one per board %d", pages, len(boards))
	}
	pageOf := func(label string) int {
		for i, b := range boards {
			for _, k := range b.keys {
				if k.label == label {
					return i
				}
			}
		}
		return -1
	}
	left, up, down, right := pageOf(S("terminal.keyLeft")), pageOf(S("terminal.keyUp")), pageOf(S("terminal.keyDown")), pageOf(S("terminal.keyRight"))
	if left < 0 || left != up || left != down || left != right {
		t.Fatalf("arrows are split across pages %d/%d/%d/%d", left, up, down, right)
	}
	home, end := pageOf("Home"), pageOf("End")
	if home != left || end != left {
		t.Errorf("Home/End (pages %d/%d) are on a different page from the arrows (%d)", home, end, left)
	}
	// Every key of every table is on exactly one board.
	seen := map[string]bool{}
	for _, b := range boards {
		for _, k := range b.keys {
			if seen[k.label] {
				t.Errorf("key %q appears on two boards", k.label)
			}
			seen[k.label] = true
		}
	}
	for _, k := range mobileTerminalKeysAll() {
		if !seen[k.label] {
			t.Errorf("key %q is missing from the boards", k.label)
		}
	}
}

// At 390 wide the key dock's rows stretch edge to edge: the outer column
// keeps its 8pt padding and the panel 4pt, and the keys divide the rest. The
// hide key rides in the header row, so it is reachable from every board.
func TestPhoneTerminalKeyDockFillsRowsAndPagesByWidth(t *testing.T) {
	_, tt, _ := openPhoneTerminalApp(t)
	pageW, cols, pages := mobileTerminalKeyLayout(390, 0, 0)
	if cols < 7 {
		t.Fatalf("390 wide dock fits %d keys per row, want at least 7 (pageW %g)", cols, pageW)
	}
	if want := len(mobileTerminalKeyBoards(cols)); pages != want {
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

// The hide key stays visible on the last board too: it lives in the dock's
// header, not on the first page only.
func TestPhoneTerminalKeyDockHideKeyOnEveryBoard(t *testing.T) {
	_, tt, _ := openPhoneTerminalApp(t)
	pageW, _, pages := mobileTerminalKeyLayout(390, 0, 0)
	if pages < 2 {
		t.Fatalf("fixture needs at least two boards, got %d", pages)
	}
	first, ok := tt.AccessNamed(S("terminal.keys"))
	if !ok {
		t.Fatalf("dock has no hide key: %v", tt.Texts())
	}
	for i := 1; i < pages; i++ {
		at := ui.Point{X: 200, Y: first.Bounds.Y + first.Bounds.H/2}
		tt.FingerDown(at)
		tt.FingerMove(ui.Point{X: at.X - pageW*.7, Y: at.Y})
		tt.Frame()
		tt.FingerMove(ui.Point{X: at.X - pageW, Y: at.Y})
		tt.Frame()
		tt.FingerUp(ui.Point{X: at.X - pageW, Y: at.Y})
		for j := 0; j < 200 && tt.Animating(); j++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		hide, ok := tt.AccessNamed(S("terminal.keys"))
		if !ok {
			t.Fatalf("board %d has no hide key", i)
		}
		if hide.Bounds.X < 0 || hide.Bounds.X+hide.Bounds.W > 390 {
			t.Errorf("board %d hide key is off screen: %+v", i, hide.Bounds)
		}
	}
	// Pressing it there collapses the dock from that board.
	if err := tt.Click(S("terminal.keys")); err != nil {
		t.Fatalf("click hide key on last board: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessNamed("Esc"); ok {
		t.Fatal("hiding the dock from the last board left its keys on screen")
	}
}

// The dock's keys reach the emulator: the extra Tab/Alt/Ctrl chords and the
// function keys all send their sequences.
func TestPhoneTerminalKeyDockSendsNewKeys(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	_, cols, _ := mobileTerminalKeyLayout(390, 0, 0)
	boards := mobileTerminalKeyBoards(cols)

	slot := func(label string) (page int, ok bool) {
		for p, b := range boards {
			for _, k := range b.keys {
				if k.label == label {
					return p, true
				}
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
	// The dock no longer carries every Ctrl/F-key chord: a modifier key armed
	// in the header pairs with the soft keyboard's own letter, and a long press
	// locks it for a run of keys.
	if _, ok := tt.AccessNamed("F1"); ok {
		t.Error("the phone key dock still pages function keys")
	}
	if err := tt.Click("Ctrl"); err != nil {
		t.Fatalf("modifier key Ctrl missing: %v", err)
	}
	tt.Frame()
	before := f.sentText()
	a.term.mobile.InsertText("c", false, 0, 0)
	waitMobileCondition(t, a, "sticky Ctrl+C", func() bool { return strings.Contains(f.sentText()[len(before):], "\x03") })
	// One-shot: the next plain character is not a control code.
	before = f.sentText()
	a.term.mobile.InsertText("c", false, 0, 0)
	waitMobileCondition(t, a, "plain c after one-shot Ctrl", func() bool { return strings.HasSuffix(f.sentText(), "c") })
	if strings.Contains(f.sentText()[len(before):], "\x03") {
		t.Fatal("one-shot Ctrl stayed armed after one key")
	}
	// Long press locks the modifier on until tapped off again.
	if b, ok := tt.AccessNamed("Alt"); ok {
		p := ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2}
		tt.FingerDown(p)
		tt.Advance(600 * time.Millisecond)
		tt.FingerUp(p)
		tt.Frame()
		if !a.term.mobile.stickyLockedOn(ui.Alt) {
			t.Fatal("a long press did not lock the modifier")
		}
		before = f.sentText()
		a.term.mobile.InsertText("b", false, 0, 0)
		a.term.mobile.InsertText("b", false, 0, 0)
		waitMobileCondition(t, a, "locked Alt sends each key", func() bool {
			return strings.Contains(f.sentText(), "\x1bb\x1bb") || strings.Count(f.sentText()[len(before):], "\x1b") >= 2
		})
		tt.Click("Alt")
		tt.Frame()
		if a.term.mobile.stickyActive(ui.Alt) {
			t.Fatal("tapping a locked modifier did not release it")
		}
	}
}
