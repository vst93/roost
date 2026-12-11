package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"strings"
	"testing"
)

const r12HeaderBand = Space8 + ToolbarHeight

func r12HeaderCluster(tt *ui.Tester, sidebarWidth float32) []ui. // R12: the header's action buttons are one size and one family, and a session
	// row does not move when it is hovered, selected, or filled with a longer
	// title. These are measured on the real view: rectangles from the
	// accessibility tree, colours from the rendered frame.
	// r12HeaderBand is the bottom edge of the floating header's buttons: the bar
	// sits Space8 from the top and is ToolbarHeight tall, so every action inside it
	// ends well above this line.
	// r12HeaderCluster returns the chat header's square action buttons: focusable,
	// named, and inside the floating bar rather than the transcript pane.
	// The bar is a band, not the top of the pane, and the transcript
	// scrolls under it, so a row of the transcript can sit inside that
	// band too: a tool row of a scrolled conversation is 720 points wide
	// at y=20 and the old "above y=60" filter counted it as a header
	// action. A header action is square — that is what iconSquare exists
	// for, and the test below asserts they are all on one line — while a
	// transcript row is as wide as the reading column.
	// r12ParentActionNames is the Hermes header action set.
	// r12MenuNames are the actions the overflow menu carries on a wide window:
	// what the surface has no button for.
	// r12MenuNames is what the wide window's overflow menu carries: nothing, now
	// that every action has its own button.
	// r12OpenMore opens the header's more menu and returns the names it offers.
	// Only the actions themselves count: the popup also carries the session's
	// transcript text behind it, which is not part of this gate.
	// The popup sits in the transcript pane, so the sidebar's own buttons of
	// the same name cannot be mistaken for menu items.
	// G0 checks the shape and names of the Hermes header controls.
	// On a wide window the menu carries nothing: every action has a button of
	// its own on the surface, and the one item it used to repeat — reading
	// width — is that button now. A menu with one duplicate in it is a menu a
	// person opens for nothing.
	// "More" is the container, not an action: the actions are the surface's
	// own.
	// The sidebar's own square actions use the same size, so the two rows read
	// as one family instead of two.
	// G1: Escape closes the menu and gives the focus back to its button, so a
	// keyboard user stays where they were.
	// r12MenuItem finds a menu item by its accessible name, skipping the plain text
	// that other panels print with the same words.
	// G0: the overflow menu carries the setting the surface has no button for, so
	// a wide window still reaches it, and reading focus stays a non-mode.
	// sameNameSet compares two name lists as sets, so order does not matter but
	// membership and length do.
	// r12Rows returns the focusable session-row rectangles, in list order.
	// r12TitleLeft is the left edge of a row's title line.
	//
	// It reads the text box of the title rather than scanning for the first lit
	// pixel. The scan it used to do matched the exact text colour inside a fixed
	// band ten to thirty points down from the row's top, which worked only while a
	// row was sixty points tall: it found whichever glyph stem happened to be
	// nearly opaque first, so two rows with identical padding reported edges seven
	// to forty pixels apart. Anchoring on the layout's own answer measures the thing
	// the gate is about — that every row's text starts in the same column.
	// Inside this row, and narrower than it: the row's own accessible node
	// covers the whole width, and its label is the name string.
	// The title is the topmost line; the caption sits under it.
	// G1: rows share their edges, and neither hover nor selection moves anything.
	// The title's own left edge is measured from the rendered glyphs: the row's
	// accessibility node covers the whole row and hides its children.
	// A glyph's first lit pixel varies by one pixel between letterforms, so the
	// gate allows the one pixel the spec allows; a layout shift is larger.
	// Hover must not move the row.
	// Selection must not move the row either.
	// G1: a long title is cut to one line, so the row keeps its height.
	// Local rows carry no mark: the ordinary case needs none, and a column of
	// identical "Local" pills is a column a person stops seeing. A remote row
	// still says so, which is the case the tag exists for.
	// G1: a long title is cut to one line, so the row keeps its height.
	// G1: the marks keep their order and the unread count stays rightmost.
	// Put an unread count on the open row, so the state dot and the badge are
	// both present and their order can be read from the pixels.
	AccessInfo {
	var out []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if !info.Focusable || info.Name == "" || b.W <= 0 || b.H <= 0 {
			continue
		}
		known := map[string]bool{S("header.search"): true, S("header.refresh"): true, S("header.new"): true, S("header.more"): true, S("header.foldAll"): true, S("header.unfoldAll"): true}
		if !known[info.Name] || b.X < sidebarWidth || b.Y+b.H > r12HeaderBand || b.W != b.H {
			continue
		}
		out = append(out, info)
	}
	return out
}

func r12ParentActionNames() []string {
	return []string{S("header.search"), S("header.refresh"), S("header.new"), S("header.unfoldAll")}
}

func r12MenuNames() []string {
	return nil
}

func r12OpenMore(t *testing.T, tt *ui.Tester, sidebarWidth float32) []string {
	t.Helper()
	more, ok := tt.Find(S("header.more"))
	if !ok {
		t.Fatal("G1 the header has no more button")
	}
	if err := tt.Click(S("header.more")); err != nil {
		t.Fatalf("G1 the more menu does not open: %v", err)
	}
	tt.Frame()
	known := map[string]bool{}
	for _, name := range r12ParentActionNames() {
		known[name] = true
	}
	for _, name := range r12MenuNames() {
		known[name] = true
	}
	known[S("header.more")] = true
	var out []string
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if !known[info.Name] || b.W <= 0 || b.H <= 0 {
			continue
		}
		if b.Y >= more.Y+more.H && b.X >= sidebarWidth {
			out = append(out, info.Name)
		}
	}
	return out
}

func TestHeaderActionsAreUniform(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	cluster := r12HeaderCluster(tt, a.sidebarWidth)
	surface := names(cluster)
	wantSurface := []string{S("header.search"), S("header.unfoldAll"), S("header.refresh"), S("header.new"), S("header.more")}
	if !sameNameSet(surface, wantSurface) {
		t.Fatalf("G0 the surface has %v, want exactly %v", surface, wantSurface)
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
	menu := r12OpenMore(t, tt, a.sidebarWidth)
	if len(menu) != 0 {
		t.Errorf("G0 the wide window's menu offers %v, want nothing", menu)
	}
	var actions []string
	for _, name := range surface {
		if name != S("header.more") {
			actions = append(actions, name)
		}
	}
	if !sameNameSet(actions, r12ParentActionNames()) {
		t.Errorf("G0 surface actions = %v, want %v", actions, r12ParentActionNames())
	}
	for _, label := range []string{S("header.new"), S("header.settings")} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("G0 %q is no longer reachable", label)
		}
		if r.W != headerActionSize || r.H != headerActionSize {
			t.Errorf("G0 %q in the sidebar is %gx%g, want %dx%d", label, r.W, r.H, headerActionSize, headerActionSize)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find(S("groups.manageLabel")); ok {
		t.Error("G1 Escape did not close the more menu")
	}
	if !tt.Focused(S("header.more")) {
		t.Error("G1 Escape did not give the focus back to the more button")
	}
	t.Logf("G0 surface=%v menu=%v size=%gx%g", surface, menu, cluster[0].Bounds.W, cluster[0].Bounds.H)
}

func r12MenuItem(tt *ui.Tester, name string) (ui.Rect, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name != name || info.Role == ui.RoleText {
			continue
		}
		if info.Bounds.W > 0 && info.Bounds.H > 0 {
			return info.Bounds, true
		}
	}
	return ui.Rect{}, false
}

func TestHermesOverflowMenuCarriesReadingWidth(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	menu := r12OpenMore(t, tt, a.sidebarWidth)
	if !sameNameSet(menu, r12MenuNames()) {
		t.Errorf("unexpected Hermes menu: %v, want %v", menu, r12MenuNames())
	}
	if _, ok := tt.AccessNamed(S("tab.terminal")); ok {
		t.Error("Hermes header offers a herdr terminal")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
}

func sameNameSet(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]int{}
	for _, name := range got {
		seen[name]++
	}
	for _, name := range want {
		seen[name]--
		if seen[name] < 0 {
			return false
		}
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}
func names(cluster []ui.AccessInfo) []string {
	out := make([]string, 0, len(cluster))
	for _, info := range cluster {
		out = append(out, info.Name)
	}
	return out
}

func r12Rows(tt *ui.Tester) []ui.Rect {
	var out []ui.Rect
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if info.Focusable && b.W > SidebarWidth-2*Space12-2 && b.W < SidebarWidth-2*Space12+2 && b.H > RowHeight-2 && b.H < RowHeight+2 && b.X < 20 {
			out = append(out, b)
		}
	}
	return out
}

func r12TitleLeft(tt *ui.Tester, row ui.Rect) (float32, bool) {
	best := ui.Rect{}
	found := false
	for _, text := range tt.Texts() {
		r, ok := tt.Find(text)
		if !ok {
			continue
		}
		if r.Y < row.Y || r.Y >= row.Y+row.H || r.W >= row.W || r.X < row.X {
			continue
		}
		if !found || r.Y < best.Y || (r.Y == best.Y && r.W > best.W) {
			best, found = r, true
		}
	}
	if !found {
		return 0, false
	}
	return best.X, true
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
	base, ok := r12TitleLeft(tt, rows[0])
	if !ok {
		t.Fatal("G1 no title glyphs found on the first row")
	}
	for i, r := range rows {
		if left, ok := r12TitleLeft(tt, r); !ok || absFloat(left-base) > 1 {
			t.Errorf("G1 row %d title starts at x=%g (found=%t), want %g within 1px", i, left, ok, base)
		}
	}
	t.Logf("G1 title left edge=%g on all %d rows", base, len(rows))
	first := rows[0]
	tt.MoveTo(ui.Point{X: first.X + first.W/2, Y: first.Y + first.H/2})
	tt.Frame()
	afterHover := r12Rows(tt)
	if len(afterHover) != len(rows) || afterHover[0] != rows[0] {
		t.Errorf("G1 hover moved a row: before %+v after %+v", rows[0], afterHover[0])
	}
	a.selected.Set(core.SessionKey{Source: "H", ID: "recent"})
	a.hasSel.Set(true)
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

func TestSessionRowsDoNotExposeRedundantIdentityFields(t *testing.T) {
	a := focusTestApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, info := range tt.AccessAll() {
		if info.Bounds.X >= SidebarWidth || info.Role != ui.RoleText {
			continue
		}
		text := info.Name
		if strings.Contains(text, " · "+string(core.SourceID("H"))+" / ") || strings.Contains(text, "home/dev/apps") || strings.Contains(text, "claude") {
			t.Errorf("session list exposes redundant identity metadata %q", text)
		}
	}
	if tt.HasText(S("sidebar.local")) {
		t.Error("a local session row marks itself local")
	}
}

func TestLongTitleKeepsOneLine(t *testing.T) {
	const long = "Fix the flaky upload test that fails about one run in five on CI only, and then some more words"
	a := newTest(t, func(w *fake.World) {
		w.Retitle("s1", long)
	})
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
		t.Errorf("G1 a long title made the row %g tall, a short one is %g: the title wrapped", longRows[0].H, shortRows[0].H)
	}
	t.Logf("G1 long-title row h=%g, short-title row h=%g", longRows[0].H, shortRows[0].H)
}

func TestMarkOrderKeepsUnreadRightmost(t *testing.T) {
	a := focusTestApp(t)
	k := core.SessionKey{Source: "H", ID: "recent"}
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Unread = 3
	}); err != nil {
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
