package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestFilterTriggerCarriesNoStandingBadge: filtering, sorting and grouping are
// choices the person makes once and keeps. A dot on the trigger would be a
// notification that never stops, so the trigger stays plain and the list shows
// the result instead.
func TestFilterTriggerCarriesNoStandingBadge(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.pal = Light()
	a.theme = a.pal.Theme(false)
	a.sidebarNav.filter = statusWorking
	a.sidebarNav.sort = orderName
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	// The badge used to sit four points in from the trigger's top-right
	// corner. Nothing blue may appear in that square.
	trigger, ok := tt.AccessByRole(ui.RoleButton, S("sidebar.filtersLabel"))
	if !ok {
		t.Fatal("filter trigger missing")
	}
	b := trigger.Bounds
	for y := int(b.Y) + 2; y < int(b.Y)+9; y++ {
		for x := int(b.X+b.W) - 10; x < int(b.X+b.W)-3; x++ {
			p := img.RGBAAt(x, y)
			// Accent is a saturated blue: far more blue than red.
			if int(p.B) > int(p.R)+60 {
				t.Fatalf("badge pixel at (%d,%d) = %v", x, y, p)
			}
		}
	}
}
