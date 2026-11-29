package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// R12: the header's action buttons are one size and one family, and a session
// row does not move when it is hovered, selected, or filled with a longer
// title. These are measured on the real view: rectangles from the
// accessibility tree, colours from the rendered frame.

// r12HeaderCluster returns the chat header's square action buttons: focusable,
// named, on the header line, in the transcript pane (not the sidebar).
func r12HeaderCluster(tt *ui.Tester, sidebarWidth float32) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if !info.Focusable || info.Name == "" || b.W <= 0 || b.H <= 0 {
			continue
		}
		if b.Y >= 60 || b.X < sidebarWidth {
			continue
		}
		out = append(out, info)
	}
	return out
}

// G0: the header's square actions are one size, one centre line, one name each,
// and none of them was lost or added.
func TestHeaderActionsAreUniform(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	cluster := r12HeaderCluster(tt, a.sidebarWidth)
	if len(cluster) != 7 {
		t.Fatalf("G0 the header cluster has %d actions, want 7 (none added, none lost): %v", len(cluster), names(cluster))
	}
	seen := map[string]bool{}
	base := cluster[0].Bounds.Y + cluster[0].Bounds.H/2
	for _, info := range cluster {
		b := info.Bounds
		if seen[info.Name] {
			t.Errorf("G0 two actions share the name %q", info.Name)
		}
		seen[info.Name] = true
		if b.W != headerActionSize || b.H != headerActionSize {
			t.Errorf("G0 %q is %gx%g, want %dx%d", info.Name, b.W, b.H, headerActionSize, headerActionSize)
		}
		if centre := b.Y + b.H/2; centre != base {
			t.Errorf("G0 %q centre y=%g, want %g (all on one line)", info.Name, centre, base)
		}
	}
	// The sidebar's own square actions use the same size, so the two rows read
	// as one family instead of two.
	for _, label := range []string{S("help.title"), S("header.new")} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("G0 %q is no longer reachable", label)
		}
		if r.W != headerActionSize || r.H != headerActionSize {
			t.Errorf("G0 %q in the sidebar is %gx%g, want %dx%d", label, r.W, r.H, headerActionSize, headerActionSize)
		}
	}
	t.Logf("G0 cluster=%d size=%gx%g names=%v", len(cluster), cluster[0].Bounds.W, cluster[0].Bounds.H, names(cluster))
}

func names(cluster []ui.AccessInfo) []string {
	out := make([]string, 0, len(cluster))
	for _, info := range cluster {
		out = append(out, info.Name)
	}
	return out
}

// r12Rows returns the focusable session-row rectangles, in list order.
func r12Rows(tt *ui.Tester) []ui.Rect {
	var out []ui.Rect
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if info.Focusable && b.W > 200 && b.W < 300 && b.H > 40 && b.H < 80 && b.X < 20 {
			out = append(out, b)
		}
	}
	return out
}

// r12TitleLeft finds the first pixel of the title glyphs on a row's title line.
func r12TitleLeft(tt *ui.Tester, row ui.Rect) (float32, bool) {
	img := tt.Image()
	text := Dark().Text
	for y := int(row.Y) + 10; y < int(row.Y)+30; y++ {
		for x := int(row.X) + 2; x < int(row.X+row.W)-2; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			rr, gg, bb := int(r>>8), int(g>>8), int(b>>8)
			if absInt(rr-int(text.R)) <= 6 && absInt(gg-int(text.G)) <= 6 && absInt(bb-int(text.B)) <= 6 {
				return float32(x), true
			}
		}
	}
	return 0, false
}

func absFloat(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// G1: rows share their edges, and neither hover nor selection moves anything.
func TestSessionRowsAlignAndDoNotShift(t *testing.T) {
	a := focusTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	rows := r12Rows(tt)
	if len(rows) < 3 {
		t.Fatalf("G1 found %d session rows, want at least 3", len(rows))
	}
	for i, r := range rows {
		if r.X != rows[0].X {
			t.Errorf("G1 row %d starts at x=%g, want %g (one row left edge)", i, r.X, rows[0].X)
		}
		if r.W != rows[0].W {
			t.Errorf("G1 row %d is %g wide, want %g (one time right edge)", i, r.W, rows[0].W)
		}
	}
	// The title's own left edge is measured from the rendered glyphs: the row's
	// accessibility node covers the whole row and hides its children.
	base, ok := r12TitleLeft(tt, rows[0])
	if !ok {
		t.Fatal("G1 no title glyphs found on the first row")
	}
	// A glyph's first lit pixel varies by one pixel between letterforms, so the
	// gate allows the one pixel the spec allows; a layout shift is larger.
	for i, r := range rows {
		if left, ok := r12TitleLeft(tt, r); !ok || absFloat(left-base) > 1 {
			t.Errorf("G1 row %d title starts at x=%g (found=%t), want %g within 1px", i, left, ok, base)
		}
	}
	t.Logf("G1 title left edge=%g on all %d rows", base, len(rows))
	// Hover must not move the row.
	first := rows[0]
	tt.Move(first.X+first.W/2, first.Y+first.H/2)
	tt.Frame()
	afterHover := r12Rows(tt)
	if len(afterHover) != len(rows) || afterHover[0] != rows[0] {
		t.Errorf("G1 hover moved a row: before %+v after %+v", rows[0], afterHover[0])
	}
	// Selection must not move the row either.
	a.selected, a.hasSel = core.SessionKey{Source: "H", ID: "recent"}, true
	tt.Frame()
	afterSelect := r12Rows(tt)
	if len(afterSelect) != len(rows) || afterSelect[0] != rows[0] {
		t.Errorf("G1 selection moved a row: before %+v after %+v", rows[0], afterSelect[0])
	}
	if left, ok := r12TitleLeft(tt, afterSelect[0]); !ok || absFloat(left-base) > 1 {
		t.Errorf("G1 selection moved the title from x=%g to x=%g (found=%t)", base, left, ok)
	}
	t.Logf("G1 rows=%d x=%g w=%g h=%g", len(rows), rows[0].X, rows[0].W, rows[0].H)
}

// G1: a long title is cut to one line, so the row keeps its height.
func TestLongTitleKeepsOneLine(t *testing.T) {
	const long = "Fix the flaky upload test that fails about one run in five on CI only, and then some more words"
	a := newTest(t, func(w *fake.World) { w.Retitle("s1", long) })
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	short := newTest(t)
	waitSessions(t, short)
	st := ui.NewTester(short.View, 1240, 820)
	st.Frame()
	longRows, shortRows := r12Rows(tt), r12Rows(st)
	if len(longRows) == 0 || len(shortRows) == 0 {
		t.Fatal("G1 no rows to compare")
	}
	if longRows[0].H != shortRows[0].H {
		t.Errorf("G1 a long title made the row %g tall, a short one is %g: the title wrapped",
			longRows[0].H, shortRows[0].H)
	}
	t.Logf("G1 long-title row h=%g, short-title row h=%g", longRows[0].H, shortRows[0].H)
}

// G1: the marks keep their order and the unread count stays rightmost.
func TestMarkOrderKeepsUnreadRightmost(t *testing.T) {
	a := focusTestApp(t)
	k := core.SessionKey{Source: "H", ID: "recent"}
	// Put an unread count on the open row, so the state dot and the badge are
	// both present and their order can be read from the pixels.
	if err := a.local.Update(k, func(s *store.SessionLocal) { s.Unread = 3 }); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	img := tt.Image()
	rows := r12Rows(tt)
	dot := Dark().Working
	badge := Dark().Text
	for _, r := range rows {
		band := int(r.Y + r.H - 20)
		dotX, badgeX, badgeRight := -1, -1, -1
		for x := int(r.X); x < int(r.X+r.W); x++ {
			cr, cg, cb, _ := img.At(x, band).RGBA()
			rr, gg, bb := uint8(cr>>8), uint8(cg>>8), uint8(cb>>8)
			if dotX < 0 && rr == dot.R && gg == dot.G && bb == dot.B {
				dotX = x
			}
			if rr == badge.R && gg == badge.G && bb == badge.B {
				if badgeX < 0 {
					badgeX = x
				}
				badgeRight = x
			}
		}
		if dotX >= 0 && badgeX >= 0 {
			if dotX >= badgeX {
				t.Errorf("G1 the state dot x=%d is not left of the unread badge x=%d", dotX, badgeX)
			}
			if badgeRight < int(r.X+r.W)-30 {
				t.Errorf("G1 the unread badge ends at x=%d, not at the row's right edge %g", badgeRight, r.X+r.W)
			}
			t.Logf("G1 dotX=%d badgeX=%d badgeRight=%d rowRight=%g", dotX, badgeX, badgeRight, r.X+r.W)
		}
	}
}
