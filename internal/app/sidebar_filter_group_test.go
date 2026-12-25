package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Four grouping options are one choice among four, not a wrapped grid: on both
// a phone and a desktop sidebar they sit on a single row, in order.
func TestHerdrGroupingSitsOnOneRow(t *testing.T) {
	for _, tc := range []struct {
		desktop bool
		winW    float32
	}{{false, 390}, {true, 1240}} {
		a, tt := phoneHerdrListApp(t, groupNone)
		if tc.desktop {
			a.platform = ""
			tt = ui.NewTester(a.View, 1240, 820)
			tt.Frame()
		}
		if err := tt.Click(S("sidebar.filtersLabel")); err != nil {
			t.Fatalf("desktop=%t: the filter trigger is unusable: %v", tc.desktop, err)
		}
		tt.Frame()
		label, ok := tt.AccessNamed(S("sidebar.groupBy"))
		if !ok {
			t.Fatalf("desktop=%t: no group-by facet: %v", tc.desktop, tt.Texts())
		}
		// The pane-type facet carries a "Pane type" option of its own, so the
		// grouping row is the one below the group-by heading.
		option := func(name string) (ui.AccessInfo, bool) {
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleRadio && info.Name == name && info.Bounds.Y > label.Bounds.Y {
					return info, true
				}
			}
			return ui.AccessInfo{}, false
		}
		var prevRight float32
		center := float32(-1)
		for i, key := range []string{"sidebar.groupNone", "sidebar.groupWorkspace", "sidebar.groupPaneType", "sidebar.groupSource"} {
			info, ok := option(S(key))
			if !ok {
				t.Fatalf("desktop=%t: grouping option %q is not drawn: %v", tc.desktop, key, tt.Texts())
			}
			b := info.Bounds
			y := b.Y + b.H/2
			if i == 0 {
				center = y
			} else {
				if abs32(y-center) > 1 {
					t.Errorf("desktop=%t: option %q centre y=%g, want %g: the grouping options are not on one row", tc.desktop, key, y, center)
				}
				if b.X < prevRight-1 {
					t.Errorf("desktop=%t: option %q at x=%g starts before the previous one ended at %g", tc.desktop, key, b.X, prevRight)
				}
			}
			if b.W <= 0 || b.H <= 0 {
				t.Errorf("desktop=%t: option %q has empty bounds %+v", tc.desktop, key, b)
			}
			if b.X < 0 || b.X+b.W > tc.winW {
				t.Errorf("desktop=%t: option %q spills outside the window: %+v", tc.desktop, key, b)
			}
			prevRight = b.X + b.W
		}
	}
}
