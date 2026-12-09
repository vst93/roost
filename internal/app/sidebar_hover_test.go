package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A hover is a row under the pointer, not a band across the panel.
//
// The sidebar's session rows always had their own inset: a row's background is
// a rounded block that starts at the list's 12-point margin and stops 12 points
// before its other edge. The section headings did not — they were a full-bleed
// row, so hovering "Needs you" painted from the window edge to the scrollbar and
// looked like a stripe drawn over the lens rather than a row inside it.
//
// The check reads the painted frame: one point inside the lens's left edge must
// be untouched by a heading's hover, and the row's own background must be there
// under the pointer.
func TestSidebarSectionHoverStaysInsideTheLens(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"dark", true},
		{"light", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := focusTestApp(t)
			attachWorkspaceFixture(t, a)
			// The herdr inventory groups panes by workspace, which is the only
			// place a section heading is a workspace name rather than one of
			// the three status buckets.
			a.setInventory(inventoryHerdr)
			a.sidebarNav.grouping = groupWorkspace
			a.pal = Light()
			if tc.dark {
				a.pal = Dark()
			}
			a.theme = a.pal.Theme(tc.dark)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()

			heading, ok := tt.Find("Roost")
			if !ok || heading.W <= 0 {
				t.Fatalf("no section heading to hover: %+v ok=%t", heading, ok)
			}
			before := tt.Image()
			tt.Move(heading.X+heading.W/2, heading.Y+heading.H/2)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			after := tt.Image()

			cy := int(heading.Y + heading.H/2)
			// One point inside the lens's own left edge. The lens is inset by
			// paneInset from the sidebar's edge, and a hover that reaches this
			// column has left the row it belongs to.
			edgeX := int(paneInset) + 1
			if changed := pixelDelta(before.RGBAAt(edgeX, cy), after.RGBAAt(edgeX, cy)); changed > 6 {
				t.Errorf("the heading's hover reaches x=%d, %d points outside the row's inset: delta=%d",
					edgeX, changed, int(Space12))
			}
			// The row itself must still respond: a hover nobody can see is not
			// a hover, and "make it narrower" must not become "remove it".
			insideX := int(heading.X + heading.W/2)
			if changed := pixelDelta(before.RGBAAt(insideX, cy), after.RGBAAt(insideX, cy)); changed < 6 {
				t.Errorf("the heading shows no hover under the pointer: delta=%d", changed)
			}
		})
	}
}

// pixelDelta is the sum of the channel differences, which is what "this pixel
// changed" means for a wash laid over a flat panel.
func pixelDelta(a, b interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) int {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	return absInt(int(ar>>8)-int(br>>8)) + absInt(int(ag>>8)-int(bg>>8)) + absInt(int(ab>>8)-int(bb>>8))
}

// A section heading and a session row are the same block, one level up: the
// same left and right inset, so the list does not change width as the pointer
// moves from a heading to the row under it.
func TestSidebarHeadingAndRowShareOneInset(t *testing.T) {
	a := focusTestApp(t)
	attachWorkspaceFixture(t, a)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupWorkspace
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	heading, ok := tt.Find("Roost")
	if !ok {
		t.Fatal("no workspace heading")
	}
	row, ok := tt.Find("zsh · Local herdr · herdr / w1:p1")
	if !ok {
		t.Fatal("no session row")
	}
	if heading.X != row.X || heading.W != row.W {
		t.Errorf("the heading spans %.1f..%.1f and the row %.1f..%.1f; a hover would jump width",
			heading.X, heading.X+heading.W, row.X, row.X+row.W)
	}
	if heading.X < paneInset {
		t.Errorf("the heading starts at %.1f, outside the lens inset %.1f", heading.X, paneInset)
	}
	if right := heading.X + heading.W; right > a.sidebarWidth-paneInset {
		t.Errorf("the heading reaches %.1f, past the lens edge %.1f", right, a.sidebarWidth-paneInset)
	}
}
