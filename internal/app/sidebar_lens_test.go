package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSidebarSelectionSlidesBetweenRows(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.client.Close()
	a.drainPending()
	items := a.sidebarItems()
	from, to := items[1].row.Session.Key(), items[3].row.Session.Key()
	a.selected, a.hasSel = from, true
	builds := 0
	tt := ui.NewTester(func(c *ui.Context) {
		builds++
		a.View(c)
	}, 1240, 820)
	tt.Frame()
	slab := func() int {
		img := tt.Image()
		for y := 145; y < 770; y++ {
			pixel := img.RGBAAt(18, y)
			want := a.pal.Selected
			if pixel.R == want.R && pixel.G == want.G && pixel.B == want.B {
				return y
			}
		}
		t.Fatal("selection fill missing")
		return 0
	}
	start := slab()
	a.selected = to
	tt.Frame()
	beforeAnimate := builds
	tt.Advance(55 * time.Millisecond)
	middle := slab()
	if builds != beforeAnimate {
		t.Fatalf("selection animation rebuilt the view %d times", builds-beforeAnimate)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	end := slab()
	if !(start < middle && middle < end) {
		t.Fatalf("selection did not slide through an intermediate point: %d → %d → %d", start, middle, end)
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	a.selected = from
	tt.Frame()
	if got := slab(); got != start {
		t.Fatalf("Reduce Motion should place the fill at %d, got %d", start, got)
	}
}
