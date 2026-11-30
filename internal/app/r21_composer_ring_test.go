package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// R21: R17 measured the ring on the header buttons and recorded a known gap —
// the toolkit gives a text input no ring, only a caret, so a person who tabs
// into the composer sees nothing change. The ring now comes from the composer's
// own shell. These gates hold it to the same two-way rule the buttons answer
// to, and to the path a person actually takes to get there.

// r21Editor is the editor's box in the current frame.
func r21Editor(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	r, ok := tt.Find(S("composer.label"))
	if !ok {
		t.Fatalf("R21 the composer is not on screen")
	}
	return r
}

// r21Ring counts the pixels of c in the band around the editor's box: the
// shell's box grown by three DIPs on every side, which is where the theme's
// ring lands (offset plus width). The editor's own text is inside the box, so
// only a drawn ring can put this colour in the band.
func r21Ring(img *image.RGBA, c ui.Color, r ui.Rect) int {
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

// TestComposerRingShowsOnlyWithKeyboardFocus is G0: tabbing into the composer
// draws the ring, and the same band is bare while the focus is on a header
// button, so the pixels come from the focus and not from the drawing.
func TestComposerRingShowsOnlyWithKeyboardFocus(t *testing.T) {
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

			// Focused: walk the real Tab order until the editor has it.
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			if !r17TabTo(t, tt, S("composer.label"), ui.Rect{}) {
				t.Fatalf("R21 %s the editor is not in the Tab order", th.name)
			}
			box := r21Editor(t, tt)
			focused := r21Ring(tt.Image(), a.theme.Focus, box)
			t.Logf("R21 %s focused editor %+v ring=%d", th.name, box, focused)
			if focused < 60 {
				t.Errorf("R21 %s the focused composer shows %d ring pixels around %+v, want >= 60",
					th.name, focused, box)
			}

			// Unfocused: the same box, with the focus parked on the header.
			tt2 := ui.NewTester(a.View, 1240, 820)
			tt2.Frame()
			if !r17TabTo(t, tt2, S("header.search"), ui.Rect{}) {
				t.Fatalf("R21 %s the header search entry is not in the Tab order", th.name)
			}
			if st, ok := r17Focus(tt2); ok && st.Name == S("composer.label") {
				t.Fatalf("R21 %s the focus is still in the editor, so nothing was compared", th.name)
			}
			bare := r21Ring(tt2.Image(), a.theme.Focus, box)
			t.Logf("R21 %s unfocused editor ring=%d", th.name, bare)
			if bare > 2 {
				t.Errorf("R21 %s the composer shows %d ring pixels while it does not have the focus, want <= 2",
					th.name, bare)
			}
		})
	}
}

// TestComposerRingFollowsTheKeyboardNotTheMouse is G1: the ring marks where
// typing goes for someone driving from the keyboard, as CSS's :focus-visible
// does, so a click into the editor does not light it.
func TestComposerRingFollowsTheKeyboardNotTheMouse(t *testing.T) {
	a, _ := r17IdleApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	box := r21Editor(t, tt)
	tt.ClickAt(box.X+box.W/2, box.Y+box.H/2)
	tt.Frame()
	if st, ok := r17Focus(tt); !ok || st.Name != S("composer.label") {
		t.Fatalf("R21 clicking the editor left the focus on %q", st.Name)
	}
	if n := r21Ring(tt.Image(), a.theme.Focus, box); n > 2 {
		t.Errorf("R21 a click into the editor drew %d ring pixels, want <= 2: the ring marks the keyboard", n)
	}
}

// TestComposerRingGoesWithTheComposer is G2: the focus layout hides the
// composer, so it must draw no ring either — a ring around nothing would say
// typing goes somewhere it does not.
func TestComposerRingGoesWithTheComposer(t *testing.T) {
	a, _ := r17IdleApp(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !r17TabTo(t, tt, S("composer.label"), ui.Rect{}) {
		t.Fatalf("R21 the editor is not in the Tab order")
	}
	box := r21Editor(t, tt)

	a.toggleReadingFocus()
	if !a.readingFocus {
		t.Fatalf("R21 the focus layout did not take: %v", a.local.Err())
	}
	tt.Frame()
	if _, ok := tt.Find(S("composer.label")); ok {
		t.Fatalf("R21 the composer is still drawn in the focus layout")
	}
	if n := r21Ring(tt.Image(), a.theme.Focus, box); n > 2 {
		t.Errorf("R21 the hidden composer still shows %d ring pixels at %+v, want <= 2", n, box)
	}

	// Coming back does not steal the keyboard (batch 18's rule: returning never
	// focuses or submits), so the ring returns only when a person tabs in again.
	a.toggleReadingFocus()
	if a.readingFocus {
		t.Fatalf("R21 the focus layout did not clear: %v", a.local.Err())
	}
	tt.Frame()
	back := r21Editor(t, tt)
	if st, ok := r17Focus(tt); ok && st.Name == S("composer.label") {
		t.Errorf("R21 returning from the focus layout put the keyboard back in the composer")
	}
	if n := r21Ring(tt.Image(), a.theme.Focus, back); n > 2 {
		t.Errorf("R21 the returned composer shows %d ring pixels without the keyboard, want <= 2", n)
	}
	if !r17TabTo(t, tt, S("composer.label"), ui.Rect{}) {
		t.Fatalf("R21 the editor is not in the Tab order after returning")
	}
	back = r21Editor(t, tt)
	if n := r21Ring(tt.Image(), a.theme.Focus, back); n < 60 {
		t.Errorf("R21 tabbing back into the composer shows %d ring pixels at %+v, want >= 60", n, back)
	}
}
