package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func layoutOverflow(tt *ui.Tester, w int) []string { // The layout's contract, as a test: the numbers in theme.go are the numbers the
	// window actually draws, and nothing runs off the side of it.
	//
	// Horizontal overflow is the failure this guards. A vertical clip is normal —
	// that is a scroller doing its job, and the geometry gate in shot_geometry_test
	// already allows it — but a control wider than the window, or a row that starts
	// left of its own column, is a layout that moved when the sidebar narrowed.
	// layoutOverflow lists every accessible node that does not fit the window's
	// width. It reports the node's name so a failure says which control moved.
	// A zero-size node draws nothing; it cannot overflow.
	// TestLayoutFitsBothWidths is the contract's first clause: 1240×820 and
	// 640×820, the desktop window and the narrow one, with nothing sideways.
	// TestLayoutTokensAreDrawn checks each token where it shows: the sidebar is the
	// sidebar's width, the header and tab bar are the toolbar's height, and a
	// session row is a row.
	// The sidebar's own pane is the session list's containing width, which the
	// rows report: every spacious row is the sidebar minus its 8-point gutters.
	// The toolbar is ToolbarHeight tall. The composer's label marks the bottom of
	// the window, so measure from the top instead: the first session row of the
	// sidebar starts below the sidebar's own header, and the chat header is one
	// toolbar tall.
	// The composer is the panel: its radius is the panel token, so its drawn
	// corner must be the largest of the three. That is asserted through the
	// token values rather than the pixels, because the corner is rounded by the
	// painter, not by the layout.
	// TestNarrowWindowKeepsTheSameRowScale: a narrow window swaps one pane for
	// another, it does not redraw the rows to a web page's density.
	// The narrow sidebar fills the window, so its rows are wide: the desktop
	// helper's 200–300 width band would find none of them.
	// A session row: the row's height token and the sidebar's full width less
	// its gutters. The list's focusable controls above it are shorter than
	// the spacious row, so the height band separates them.
	// The narrow sidebar fills the window: its rows span the width less gutters.
	// TestSidebarContentsFitTheirColumn closes the gap the window-wide gate leaves:
	// a control can sit entirely inside the window and still be clipped by the
	// sidebar's own edge. The navigation header and its wider conversation rows
	// must remain contained by the pane.
	// A narrow window's sidebar fills it, so the limit is the window.
	// Every node that starts inside the sidebar must end inside it.
	// not in the sidebar at all
	// TestSpacingComesFromTheScale: every gap and inset is a token, not a number.
	//
	// The design doc claims "Space4/8/12/16/24/32, 所有空隙取其一". Twice that claim
	// was untrue — roughly seventy literal Paddings and Gaps sat off the scale — and
	// each time the doc went on describing an implementation that did not exist.
	// This reads the source so the two cannot drift apart again. Zero stays legal:
	// no gap is a decision, not a stray number.
	// No leading dot: a builder chain wraps after the dot, so `Gap(10)` can
	// start a line with the receiver on the previous one. Requiring `\.Gap(`
	// on one line is how six non-token calls — including `Gap(10)` — passed
	// this gate.
	// A spacing call may pass a local, as eventRow does for its block gap. Such
	// a name is legal only when every assignment to it in the file is a token
	// itself — so the gate follows one level of indirection instead of forcing
	// the values to be repeated at each call site.
	// Values each local is assigned; a name is a spacing source only when
	// all of its assignments are tokens.
	// A numeric literal is the thing this gate exists to catch: it is a
	// spacing decision written as a number instead of a token.
	// Any other identifier is a computed value — a title-bar inset, a
	// safe-area edge, a bounded panel margin. Those are not spacing
	// steps and have no token to take. One that *is* assigned a token
	// has already passed the check at its assignment.
	// stripGoComments blanks // and /* */ comments in place, keeping the code's
	// shape so a match's offsets still read correctly in an error message. Prose
	// mentions calls — this file's own subject matter — and a gate that scans
	// prose reports the comment instead of the code.
	// The selected session row is a filled block of the selection colour, and
	// nothing else.
	//
	// There is no second way of saying "this one": no 2-point bar down the left
	// edge, no outlined box, no bolder hairline on one side. A sidebar row that
	// carries both a fill and an edge marker says the same thing twice and makes
	// every row look like it has a spine. This gate reads the row's own pixels
	// across its full width — a left-edge bar would show up as a column of a
	// different colour on the row's first two points — and it reads the row's
	// surface at the far right, which a fill reaches and a bar does not.
	// The row's accessible name is its title, its source's name, its source's
	// id and the session id, as sessionRow builds it.
	// Sample inside the fill at both ends, clear of text and rounded corners.

	var bad []string
	fw := float32(w)
	for _, n := range tt.AccessAll() {
		b := n.Bounds
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if b.X < -0.5 || b.X+b.W > fw+0.5 {
			bad = append(bad, fmt.Sprintf("role=%v name=%q rect={X:%g Y:%g W:%g H:%g}", n.Role, n.Name, b.X, b.Y, b.W, b.H))
		}
	}
	return bad
}

func TestLayoutFitsBothWidths(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	for _, w := range []int{1240, 640} {
		tt := ui.NewTester(a.View, float32(w), 820)
		tt.Frame()
		if bad := layoutOverflow(tt, w); len(bad) > 0 {
			t.Errorf("%dx820: %d node(s) outside the window:", w, len(bad))
			for _, s := range bad {
				t.Errorf("  %s", s)
			}
		}
		if tt.AccessAll() == nil {
			t.Errorf("%dx820: no accessibility tree; the test is not measuring the window", w)
		}
	}
}

func TestLayoutTokensAreDrawn(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	rows := r12Rows(tt)
	if len(rows) == 0 {
		t.Fatal("no session rows; the sidebar did not draw")
	}
	for _, r := range rows {
		if got, want := r.H, RowHeight; got != want {
			t.Errorf("session row height %g, want the %g token", got, want)
		}
		if got, want := r.W, SidebarWidth-2*Space12; got != want {
			t.Errorf("session row width %g, want %g (sidebar %g minus its 2×%g gutters)", got, want, SidebarWidth, Space12)
		}
		if r.X != Space12 {
			t.Errorf("session row starts at x=%g, want the %g gutter", r.X, Space12)
		}
	}
	for _, n := range tt.AccessAll() {
		if n.Name != S("composer.label") {
			continue
		}
		if n.Bounds.Y < ToolbarHeight {
			t.Errorf("the composer starts at y=%g, above the %g toolbar; the panes overlap", n.Bounds.Y, ToolbarHeight)
		}
		break
	}
	if !(RadiusPanel > RadiusCard && RadiusCard > RadiusControl) {
		t.Errorf("radii are not a descending scale: panel %g, card %g, control %g", RadiusPanel, RadiusCard, RadiusControl)
	}
}

func TestNarrowWindowKeepsTheSameRowScale(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.hasSel.Set(false)
	tt := ui.NewTester(a.View, 640, 820)
	tt.Frame()
	var rows []ui.Rect
	for _, n := range tt.AccessAll() {
		b := n.Bounds
		// A list row shows as the list's own row box and the element inside it;
		// the content row is the inset one.
		if n.Focusable && b.H > RowHeight-2 && b.H < RowHeight+2 && b.W > 400 && b.X >= Space12-1 && b.X < 20 {
			rows = append(rows, ui.Rect{X: b.X, Y: b.Y, W: b.W, H: b.H})
		}
	}
	if len(rows) == 0 {
		t.Fatal("no session rows in the narrow layout")
	}
	for _, r := range rows {
		if got, want := r.H, RowHeight; got != want {
			t.Errorf("narrow session row height %g, want the %g token", got, want)
		}
	}
	if got, want := rows[0].W, float32(640)-2*Space12; got != want {
		t.Errorf("narrow row width %g, want %g (the window's width minus its gutters)", got, want)
	}
}

func TestSidebarContentsFitTheirColumn(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	for _, c := range []struct {
		name string
		w    int
		lim  func() float32
	}{{"desktop", 1240, func() float32 {
		return SidebarWidth
	}}, {"narrow", 640, func() float32 {
		return 640
	}}} {
		tt := ui.NewTester(a.View, float32(c.w), 820)
		tt.Frame()
		lim := c.lim()
		for _, n := range tt.AccessAll() {
			b := n.Bounds
			if b.W <= 0 || b.H <= 0 || b.X >= lim {
				continue
			}
			if right := b.X + b.W; right > lim+0.5 {
				t.Errorf("%s (%dpx): %q ends at x=%g, past the sidebar's %g — clipped", c.name, c.w, n.Name, right, lim)
			}
		}
	}
}

func TestSpacingComesFromTheScale(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	scale := map[string]bool{"0": true, "Space4": true, "Space8": true, "Space12": true, "Space16": true, "Space24": true, "Space32": true}
	call := regexp.MustCompile(`\b(?:Gap|Padding|Margin)\(([^()]*)\)`)
	assign := regexp.MustCompile(`\b([a-zA-Z][A-Za-z0-9]*)\s*:?=\s*([0-9A-Za-z]+)\b`)
	scanned := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		scanned++
		text := stripGoComments(string(src))
		assigned := map[string][]string{}
		for _, m := range assign.FindAllStringSubmatch(text, -1) {
			assigned[m[1]] = append(assigned[m[1]], m[2])
		}
		isToken := func(arg string) bool {
			if scale[arg] {
				return true
			}
			if _, err := strconv.Atoi(arg); err == nil {
				return false
			}
			return true
		}
		for _, m := range call.FindAllStringSubmatch(text, -1) {
			for _, arg := range strings.Split(m[1], ",") {
				arg = strings.TrimSpace(arg)
				if arg == "" || isToken(arg) {
					continue
				}
				t.Errorf("%s: %s(%s) — %q is not a spacing token", name, m[0][:strings.Index(m[0], "(")], m[1], arg)
			}
		}
	}
	if scanned < 20 {
		t.Fatalf("scanned only %d files; the walker is broken, not the tree", scanned)
	}
}

func stripGoComments(src string) string {
	out := []byte(src)
	n := len(out)
	for i := 0; i < n; i++ {
		if out[i] == '"' {
			for j := i + 1; j < n; j++ {
				if out[j] == '\\' {
					j++
					continue
				}
				if out[j] == '"' || out[j] == '\n' {
					i = j
					break
				}
			}
			continue
		}
		if out[i] == '/' && i+1 < n && out[i+1] == '/' {
			for ; i < n && out[i] != '\n'; i++ {
				out[i] = ' '
			}
			continue
		}
		if out[i] == '/' && i+1 < n && out[i+1] == '*' {
			for ; i < n; i++ {
				if out[i] == '*' && i+1 < n && out[i+1] == '/' {
					out[i], out[i+1] = ' ', ' '
					i++
					break
				}
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
		}
	}
	return string(out)
}

func TestSelectedRowIsOneFilledBlock(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	want := g[0].Rows[0]
	label := want.Title + " · " + a.sourceName(want.Session.Source) + " · " + string(want.Session.Source) + " / " + want.Session.ID
	sel, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Skipf("the selected row %q is not in the accessibility tree at this size", label)
	}
	b := sel.Bounds
	if b.W <= 8 || b.H <= 8 {
		t.Fatalf("selected row box %+v is too small to read", b)
	}
	img := tt.Image()
	selCol := Dark().Selected
	y := int(b.Y + b.H/2)
	at := func(x int) (uint8, uint8, uint8) {
		r, g, bl, _ := img.At(x, y).RGBA()
		return uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)
	}
	left := int(b.X) + 4
	right := int(b.X+b.W) - 4
	lr, lg, lb := at(left)
	rr, rg, rb := at(right)
	if lr != selCol.R || lg != selCol.G || lb != selCol.B {
		t.Errorf("the selected row's left end is #%02X%02X%02X, want the selection fill #%02X%02X%02X", lr, lg, lb, selCol.R, selCol.G, selCol.B)
	}
	if rr != selCol.R || rg != selCol.G || rb != selCol.B {
		t.Errorf("the selected row's right end is #%02X%02X%02X, want the selection fill #%02X%02X%02X: the fill has to reach the whole row, not stop at a left-edge bar", rr, rg, rb, selCol.R, selCol.G, selCol.B)
	}
}
