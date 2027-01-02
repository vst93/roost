package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The dock's keys are grouped by what they do and each group is a board of its
// own: plain arrows share one page with Home/End and PgUp/PgDn (Up above Down,
// Left/Right beside Down), while Ctrl+arrows get a separate page instead of
// mixing into the plain arrow cluster.
func TestPhoneTerminalKeyGroupsKeepRelatedKeysTogether(t *testing.T) {
	boards := mobileTerminalKeyBoards()
	pageOf := func(label string) int {
		for i, b := range boards {
			for _, row := range b.rows {
				for _, k := range row {
					if k.label == label {
						return i
					}
				}
			}
		}
		return -1
	}
	left, up, down, right := pageOf(S("terminal.keyLeft")), pageOf(S("terminal.keyUp")), pageOf(S("terminal.keyDown")), pageOf(S("terminal.keyRight"))
	if left < 0 || left != up || left != down || left != right {
		t.Fatalf("arrows are split across pages %d/%d/%d/%d", left, up, down, right)
	}
	for _, label := range []string{"Home", "End", "PgUp", "PgDn"} {
		if p := pageOf(label); p != left {
			t.Errorf("%s (page %d) is on a different page from the arrows (%d)", label, p, left)
		}
	}
	nav := boards[left]
	col := func(row int, label string) int {
		for i, k := range nav.rows[row] {
			if k.label == label {
				return i
			}
		}
		return -1
	}
	upCol, downCol := col(0, S("terminal.keyUp")), col(1, S("terminal.keyDown"))
	if upCol < 0 || downCol < 0 || upCol != downCol {
		t.Errorf("Up at row 0 col %d is not above Down at row 1 col %d", upCol, downCol)
	}
	if l, r := col(1, S("terminal.keyLeft")), col(1, S("terminal.keyRight")); !(l >= 0 && l < downCol && downCol < r) {
		t.Errorf("Left/Right at %d/%d do not straddle Down at %d", l, r, downCol)
	}
	// Ctrl arrows live on their own board, never mixed into the plain arrows,
	// and keep the same inverted-T order.
	ctrlPage := pageOf("C-↑")
	if ctrlPage < 0 || ctrlPage == left {
		t.Fatalf("Ctrl+Up page = %d, want its own board separate from plain arrows (%d)", ctrlPage, left)
	}
	ctrl := boards[ctrlPage]
	ctrlCol := func(row int, label string) int {
		for i, k := range ctrl.rows[row] {
			if k.label == label {
				return i
			}
		}
		return -1
	}
	cUp, cDown := ctrlCol(0, "C-↑"), ctrlCol(1, "C-↓")
	if cUp < 0 || cUp != cDown {
		t.Errorf("Ctrl+Up at row 0 col %d is not above Ctrl+Down at row 1 col %d", cUp, cDown)
	}
	if l, r := ctrlCol(1, "C-←"), ctrlCol(1, "C-→"); !(l >= 0 && l < cDown && cDown < r) {
		t.Errorf("Ctrl+Left/Right at %d/%d do not straddle Ctrl+Down at %d", l, r, cDown)
	}
	for _, label := range []string{"C-Home", "C-End"} {
		if ctrlCol(0, label) < 0 {
			t.Errorf("%s is missing from the Ctrl navigation board", label)
		}
	}
	// The expansion covers what a soft keyboard cannot type: line-editing
	// chords, punctuation behind symbol layers, and function keys.
	for _, label := range []string{
		"Ctrl+A", "Ctrl+E", "Ctrl+U", "Ctrl+K", "Ctrl+W", "Ctrl+Y",
		"M-B", "M-F", "M-D", "M-Bksp", "Ctrl+O", "Ctrl+X",
		"!", "@", "%", "^", "`", "?",
		"F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12",
	} {
		if pageOf(label) < 0 {
			t.Errorf("%s is missing from the boards", label)
		}
	}
	// Every key of every table is on exactly one board, and each row stays
	// within the six slots a phone row lays out as flat bars.
	seen := map[string]bool{}
	for _, b := range boards {
		for _, row := range b.rows {
			if len(row) > 6 {
				t.Errorf("board row holds %d keys, want at most 6 flat bars", len(row))
			}
			for _, k := range row {
				if seen[k.label] {
					t.Errorf("key %q appears on two boards", k.label)
				}
				seen[k.label] = true
			}
		}
	}
	for _, k := range mobileTerminalKeysAll() {
		if !seen[k.label] {
			t.Errorf("key %q is missing from the boards", k.label)
		}
	}
}

// At 390 wide the dock's rows are flat bars stretched edge to edge: six equal
// keys per row, each shorter than the 44-point square it replaced so the three
// expanded rows no longer eat the terminal's height. The hide key rides in the
// header row, so it is reachable from every board.
func TestPhoneTerminalKeyDockFlatRowsFillTheWidth(t *testing.T) {
	_, tt, _ := openPhoneTerminalApp(t)
	pageW, pages := mobileTerminalKeyLayout(390, 0, 0)
	if want := len(mobileTerminalKeyBoards()); pages != want {
		t.Fatalf("pages = %d, want %d", pages, want)
	}
	if pageW <= 0 || pageW > 390 {
		t.Fatalf("pageW = %g, want it to fit a 390 wide phone", pageW)
	}
	first, ok := tt.AccessNamed("Esc")
	if !ok {
		t.Fatal("first key page has no Esc key")
	}
	if first.Bounds.H <= 0 || first.Bounds.H >= TouchTarget {
		t.Errorf("key height = %g, want a shorter flat bar than %g", first.Bounds.H, TouchTarget)
	}
	var row []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Bounds.H > 0 && n.Bounds.Y == first.Bounds.Y {
			row = append(row, n)
		}
	}
	if len(row) != 6 {
		t.Fatalf("first row has %d buttons, want 6 flat bars", len(row))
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

	// A narrow phone still lays out the same flat bars inside the panel.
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
	pageW, pages := mobileTerminalKeyLayout(390, 0, 0)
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

// The dock's keys reach the emulator: the extra Tab/Alt/Ctrl chords, the
// navigation keys and the punctuation symbols a phone's input method hides all
// send their sequences.
func TestPhoneTerminalKeyDockSendsNewKeys(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	boards := mobileTerminalKeyBoards()

	slot := func(label string) (page int, ok bool) {
		for p, b := range boards {
			for _, row := range b.rows {
				for _, k := range row {
					if k.label == label {
						return p, true
					}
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
	press("Ctrl+L", "\x0c")
	press("Ctrl+A", "\x01")
	press("M-Bksp", "\x1b\x7f")
	press("C-↑", "\x1b[1;5A")
	press("C-←", "\x1b[1;5D")
	press("|", "|")
	press("!", "!")
	press("F1", "\x1bOP")
	press("F12", "\x1b[24~")
	// A modifier key armed in the header pairs with the soft keyboard's own
	// letter or a dock key, and a long press locks it for a run of keys.
	if err := tt.Click("Ctrl"); err != nil {
		t.Fatalf("modifier key Ctrl missing: %v", err)
	}
	tt.Frame()
	before := f.sentText()
	if err := tt.Click("F1"); err != nil {
		t.Fatalf("click F1 with sticky Ctrl: %v", err)
	}
	tt.Frame()
	waitMobileCondition(t, a, "sticky Ctrl+F1", func() bool { return strings.Contains(f.sentText()[len(before):], "\x1b[1;5P") })
	if err := tt.Click("Ctrl"); err != nil {
		t.Fatalf("modifier key Ctrl missing: %v", err)
	}
	tt.Frame()
	before = f.sentText()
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
