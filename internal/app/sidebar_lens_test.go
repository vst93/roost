package app

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func TestSidebarSelectionSlidesBetweenRows(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.client.Close()
	a.drainPending()
	items := a.sidebarItems()
	from, to := items[1].row.Session.Key(), items[3].row.Session.Key()
	a.selected.Set(from)
	a.hasSel.Set(true)
	builds := 0
	tt := ui.NewTester(func() {
		builds++
		a.View()
	}, 1240, 820)
	tt.Frame()
	slabN := 0
	slab := func() int {
		slabN++
		img := tt.Image()
		for y := 145; y < 770; y++ {
			pixel := img.RGBAAt(18, y)
			want := a.pal.Selected
			if pixel.R == want.R && pixel.G == want.G && pixel.B == want.B {
				return y
			}
		}
		t.Logf("DBG n=%d sel=%v y213=%v", slabN, a.selected.Peek(), tt.Image().RGBAAt(18, 213))
		t.Fatal("selection fill missing")
		return 0
	}
	start := slab()
	a.selected.Set(to)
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
	a.selected.Set(from)
	tt.Frame()
	if got := slab(); got != start {
		t.Fatalf("Reduce Motion should place the fill at %d, got %d", start, got)
	}
}
