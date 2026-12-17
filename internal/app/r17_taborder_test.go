package app

import (
	"fmt"
	"image"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
)

// R17: the keyboard has to reach every action a person needs, in the order the
// eye reads the window, and the focus it lands on has to be visible. The gates
// walk the real view with Tab and read the accessibility tree and the frame.

// r17Step is one focus stop: what has the focus and where it is.
type r17Step struct {
	Name  string
	Role  ui.AccessRole
	Rect  ui.Rect
	Front bool
}

// r17Focus is the one element that has the keyboard focus in the last frame.
func r17Focus(tt *ui.Tester) (r17Step, bool) {
	for _, info := range tt.AccessAll() {
		if info.Focused {
			return r17Step{Name: info.Name, Role: info.Role, Rect: info.Bounds, Front: info.Focusable}, true
		}
	}
	return r17Step{}, false
}

// r17Walk presses Tab (or Shift+Tab) at most n times and returns the stops, in
// order. It stops early when the focus comes back to where it started, so the
// result is one full cycle of the window's focus order.
func r17Walk(t *testing.T, tt *ui.Tester, n int, back bool) []r17Step {
	t.Helper()
	mods := ui.Modifiers(0)
	if back {
		mods = ui.Shift
	}
	var out []r17Step
	for i := 0; i < n; i++ {
		tt.Key(mods, ui.KeyTab)
		tt.Frame()
		st, ok := r17Focus(tt)
		if !ok {
			t.Fatalf("R17 Tab %d left the focus on nothing", i+1)
		}
		if len(out) > 0 && st.Name == out[0].Name && st.Rect == out[0].Rect {
			break // the order wrapped: one cycle is enough
		}
		out = append(out, st)
	}
	return out
}

// r17IdleApp is an app with a session that is not streaming, so the composer
// offers its send action instead of the stop button.
func r17IdleApp(t *testing.T) (*App, core.SessionKey) {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()[2] // Recent: the sessions that are done or idle
	k := g.Rows[len(g.Rows)-1].Session.Key()
	a.open(k)
	waitLoad(t, a)
	return a, k
}

// r17Region names the part of the window a stop belongs to: the sidebar, the
// chat header, the transcript, or the composer at the bottom.
func r17Region(st r17Step, sidebar, composerTop float32) int {
	if st.Rect.X < sidebar {
		return 0
	}
	if st.Rect.Y < 60 {
		return 1
	}
	if st.Rect.Y >= composerTop {
		return 3
	}
	return 2
}

// r17ComposerTop is where the composer pane starts: above the editor's own row,
// so the queue strip and the action row count as the composer too.
func r17ComposerTop(tt *ui.Tester) float32 {
	if r, ok := tt.Find(S("composer.label")); ok {
		return r.Y - 70
	}
	return 620
}

// TestTabReachesEveryActionRequiringOne is G0: from the first frame, Tab reaches
// the sidebar's filter entry, the search entry, a header action, the editor and
// the send action, and never lands on a zero-sized node. The narrow window keeps
// both the sidebar entry and the composer.
func TestTabReachesEveryActionRequiringOne(t *testing.T) {
	a, _ := r17IdleApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// A person tabs to the editor, types, then tabs on to send: a disabled send
	// button with nothing to send is not a stop, which is right.
	seq := r17Walk(t, tt, 60, false)
	if len(seq) == 0 {
		t.Fatal("G0 Tab reached nothing")
	}
	hit := map[string]int{}
	for i, st := range seq {
		if st.Rect.W <= 0 || st.Rect.H <= 0 {
			t.Errorf("G0 Tab %d stopped on %q with an empty box %+v", i+1, st.Name, st.Rect)
		}
		if _, ok := hit[st.Name]; !ok {
			hit[st.Name] = i + 1
		}
	}
	// The filter entry shows the short word but carries the full label as its
	// accessible name, which is what Tab reports.
	filters := S("sidebar.filtersLabel")
	if filters == "" {
		filters = S("sidebar.filtersShort")
	}
	want := []string{filters, S("header.search"), S("composer.label")}
	for _, name := range want {
		if _, ok := hit[name]; !ok {
			t.Errorf("G0 Tab never reached %q in %d stops", name, len(seq))
		}
	}
	headerAction := false
	for _, name := range []string{S("header.new"), S("header.more")} {
		if _, ok := hit[name]; ok {
			headerAction = true
		}
	}
	if !headerAction {
		t.Errorf("G0 Tab never reached a header action in %d stops", len(seq))
	}
	if _, ok := hit[S("composer.label")]; !ok {
		t.Fatalf("G0 the editor is unreachable, so the send action cannot follow it")
	}

	// Now the send action: go back to the editor, type as a person would, then
	// tab on. A send button with nothing to send is disabled and is no stop.
	if !r17TabTo(t, tt, S("composer.label"), ui.Rect{}) {
		t.Fatalf("G0 the editor is unreachable, so it cannot be typed in")
	}
	tt.Type("hello")
	tt.Frame()
	send := ""
	for i := 0; i < 12; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		st, ok := r17Focus(tt)
		if !ok {
			t.Fatalf("G0 Tab after typing left the focus on nothing")
		}
		if st.Rect.W <= 0 || st.Rect.H <= 0 {
			t.Errorf("G0 Tab after typing stopped on %q with an empty box %+v", st.Name, st.Rect)
		}
		if st.Name == S("composer.send") {
			send = st.Name
			t.Logf("G0 send action %q at %+v", st.Name, st.Rect)
			break
		}
	}
	if send == "" {
		t.Errorf("G0 Tab never reached the send action with text in the editor")
	}

	// The narrow window is a different shape: the sidebar is a screen of its own,
	// so the entry that matters is the button that opens it, and the composer must
	// stay reachable. The filter entry itself is a stop once that screen is open.
	nt := ui.NewTester(a.View, 640, 820)
	nt.Frame()
	nseq := r17Walk(t, nt, 60, false)
	narrow := map[string]bool{}
	for i, st := range nseq {
		if st.Rect.W <= 0 || st.Rect.H <= 0 {
			t.Errorf("G0 640 Tab %d stopped on %q with an empty box %+v", i+1, st.Name, st.Rect)
		}
		narrow[st.Name] = true
		t.Logf("G0 NARROW %02d %-30q %+v", i+1, st.Name, st.Rect)
	}
	for _, name := range []string{S("header.back"), S("composer.label")} {
		if !narrow[name] {
			t.Errorf("G0 at 640px Tab never reached %q in %d stops", name, len(nseq))
		}
	}

	// Reaching the entry is not the same as getting through it: open the sidebar
	// screen from the keyboard and check the filter entry is a stop there.
	ns := ui.NewTester(a.View, 640, 820)
	ns.Frame()
	if !r17TabTo(t, ns, S("header.back"), ui.Rect{}) {
		t.Fatalf("G0 at 640px the sidebar entry %q is not in the Tab order", S("header.back"))
	}
	ns.Key(0, ui.KeyEnter)
	ns.Frame()
	inside := r17Walk(t, ns, 40, false)
	inSidebar := map[string]bool{}
	for i, st := range inside {
		if st.Rect.W <= 0 || st.Rect.H <= 0 {
			t.Errorf("G0 640 sidebar Tab %d stopped on %q with an empty box %+v", i+1, st.Name, st.Rect)
		}
		inSidebar[st.Name] = true
		t.Logf("G0 SIDEBAR %02d %-30q %+v", i+1, st.Name, st.Rect)
	}
	if !inSidebar[filters] && !inSidebar[S("sidebar.filtersShort")] {
		t.Errorf("G0 at 640px the sidebar screen opened but Tab never reached the filter entry in %d stops", len(inside))
	}
	t.Logf("G0 1240 stops=%d 640 stops=%d after-entry stops=%d", len(seq), len(nseq), len(inside))

	// The whole order, for the evidence file.
	for i, st := range seq {
		t.Logf("G0 SEQ %02d %-30q %+v", i+1, st.Name, st.Rect)
	}
}

// TestTabFollowsTheReadingOrder is G1: the regions the focus visits run in one
// direction, sidebar then header then transcript then composer, and it never
// goes back up. The order inside a region is the view's own business.
func TestTabFollowsTheReadingOrder(t *testing.T) {
	a, _ := r17IdleApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	top := r17ComposerTop(tt)
	seq := r17Walk(t, tt, 60, false)
	if len(seq) < 5 {
		t.Fatalf("G1 only %d stops to judge the order by", len(seq))
	}
	last, lastAt := -1, 0
	for i, st := range seq {
		r := r17Region(st, a.sidebarWidth, top)
		t.Logf("G1 SEQ %02d region=%d %-30q %+v", i+1, r, st.Name, st.Rect)
		if r < last {
			t.Errorf("G1 Tab %d went back from region %d (%q) to region %d (%q) at %+v",
				i+1, last, seq[lastAt].Name, r, st.Name, st.Rect)
		}
		if r > last {
			last, lastAt = r, i
		}
	}
	if last < 1 {
		t.Errorf("G1 the focus never left the sidebar, so the order is not shown")
	}
}

// TestFocusRingShowsInBothThemes is G2, on the corrected shape: mygo draws the
// ring outside the box, so the band around the box is what is measured. A
// focused button must light its band; the same band without the focus must not.
func TestFocusRingShowsInBothThemes(t *testing.T) {
	for _, th := range []struct {
		name string
		dark bool
	}{{"dark", true}, {"light", false}} {
		t.Run(th.name, func(t *testing.T) {
			a, _ := r17IdleApp(t)
			a.pal = Light()
			if th.dark {
				a.pal = Dark()
			}
			a.theme = a.pal.Theme(th.dark)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()

			// The four square actions on the header line, in their own row.
			seq := r17Walk(t, tt, 40, false)
			var buttons []r17Step
			for _, st := range seq {
				b := st.Rect
				if b.X < a.sidebarWidth || b.Y >= 60 || b.W != headerActionSize || b.H != headerActionSize {
					continue
				}
				buttons = append(buttons, st)
			}
			if len(buttons) < 3 {
				t.Fatalf("G2 only %d square header actions in the Tab order", len(buttons))
			}

			// Lit: the ring is drawn while the focus is on the button.
			for _, st := range buttons {
				tt2 := ui.NewTester(a.View, 1240, 820)
				tt2.Frame()
				r17TabTo(t, tt2, st.Name, st.Rect)
				n := r17Band(tt2.Image(), a.theme.Focus, st.Rect)
				t.Logf("G2 %s focused %-16q band=%d", th.name, st.Name, n)
				if n < 60 {
					t.Errorf("G2 %s focused %q shows %d focus-ring pixels around %+v, want >= 60",
						th.name, st.Name, n, st.Rect)
				}
			}

			// Dark: the same bands while the focus is elsewhere carry no ring, so
			// the pixels above come from the focus and not from the drawing.
			tt3 := ui.NewTester(a.View, 1240, 820)
			tt3.Frame()
			if !r17TabTo(t, tt3, S("composer.label"), ui.Rect{}) {
				t.Fatalf("G2 %s the editor is unreachable", th.name)
			}
			for _, st := range buttons {
				n := r17Band(tt3.Image(), a.theme.Focus, st.Rect)
				t.Logf("G2 %s unfocused %-16q band=%d", th.name, st.Name, n)
				if n > 2 {
					t.Errorf("G2 %s %q shows %d focus-ring pixels while it does not have the focus, want <= 2",
						th.name, st.Name, n)
				}
			}
		})
	}
}

// r17TabTo tabs until the named stop has the focus, at most one cycle.
func r17TabTo(t *testing.T, tt *ui.Tester, name string, rect ui.Rect) bool {
	t.Helper()
	for i := 0; i < 60; i++ {
		if st, ok := r17Focus(tt); ok && st.Name == name && (rect == ui.Rect{} || st.Rect == rect) {
			return true
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	st, ok := r17Focus(tt)
	return ok && st.Name == name && (rect == ui.Rect{} || st.Rect == rect)
}

// r17Band counts the pixels of c in the band the focus ring occupies: the box
// grown by three DIPs, which is outside the box itself.
func r17Band(img *image.RGBA, c s.Color, r ui.Rect) int {
	const grow = 3
	n := 0
	b := img.Bounds()
	x0, y0 := int(r.X)-grow, int(r.Y)-grow
	x1, y1 := int(r.X+r.W)+grow, int(r.Y+r.H)+grow
	for y := max(y0, b.Min.Y); y < min(y1, b.Max.Y); y++ {
		for x := max(x0, b.Min.X); x < min(x1, b.Max.X); x++ {
			o := img.PixOffset(x, y)
			if absInt(int(img.Pix[o])-int(c.R)) <= 2 &&
				absInt(int(img.Pix[o+1])-int(c.G)) <= 2 &&
				absInt(int(img.Pix[o+2])-int(c.B)) <= 2 {
				n++
			}
		}
	}
	return n
}

// TestShiftTabRetracesTheOrder is G3: going backwards is not a trap, and it
// walks back over the stops it came by rather than jumping somewhere else.
func TestShiftTabRetracesTheOrder(t *testing.T) {
	a, _ := r17IdleApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	forward := r17Walk(t, tt, 14, false)
	if len(forward) < 10 {
		t.Fatalf("G3 only %d stops forward", len(forward))
	}
	// Twenty Shift+Tabs must keep moving: no control may hold the focus for five
	// of them in a row, which is what a trap looks like.
	var back []r17Step
	run, worst := 0, 0
	for i := 0; i < 20; i++ {
		tt.Key(ui.Shift, ui.KeyTab)
		tt.Frame()
		st, ok := r17Focus(tt)
		if !ok {
			t.Fatalf("G3 Shift+Tab %d left the focus on nothing", i+1)
		}
		back = append(back, st)
		if i > 0 && st.Name == back[i-1].Name && st.Rect == back[i-1].Rect {
			run++
			worst = max(worst, run+1)
		} else {
			run = 0
		}
	}
	if worst >= 5 {
		t.Errorf("G3 Shift+Tab held the same control for %d presses in a row: %q", worst, back[len(back)-1].Name)
	}

	// It retraces: the focus stands on the last forward stop, so the first five
	// backwards are the five stops before it, in reverse.
	n := len(forward)
	var want []string
	for i := n - 2; i >= n-6 && i >= 0; i-- {
		want = append(want, forward[i].Name)
	}
	var got []string
	for i := 0; i < 5 && i < len(back); i++ {
		got = append(got, back[i].Name)
	}
	t.Logf("G3 forward tail=%v", want)
	t.Logf("G3 backward head=%v", got)
	if strings.Join(got, ">") != strings.Join(want, ">") {
		t.Errorf("G3 Shift+Tab does not retrace the forward order:\n back %v\n want %v", got, want)
	}
	_ = fmt.Sprint
}
