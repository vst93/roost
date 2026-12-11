package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestEveryToolbarControlShowsHover is the default rule: a control under the
// pointer changes its background. The sidebar's new-tab, queue and filter
// buttons used a wash so faint it measured 1.02 against the panel, which is
// invisible; a hover that cannot be seen is a hover that does not exist.
func TestEveryToolbarControlShowsHover(t *testing.T) {
	for _, tc := range []struct {
		name string
		pal  Palette
	}{
		{"light", Light()},
		{"dark", Dark()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.pal = tc.pal
			a.theme = tc.pal.Theme(!tc.pal.isLight())
			a.open(a.groups()[0].Rows[0].Session.Key())
			waitLoad(t, a)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			for _, label := range []string{
				S("sidebar.filtersLabel"), S("header.settings"),
			} {
				b, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("%s not found", label)
				}
				cy := int(b.Bounds.Y + b.Bounds.H/2)
				tt.MoveTo(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
				tt.Frame()
				// The tint eases in; the settled colour needs a frame or two.
				tt.Advance(400 * time.Millisecond)
				tt.Frame()
				img := tt.Image()
				inside := img.RGBAAt(int(b.Bounds.X+4), cy)
				outside := img.RGBAAt(int(b.Bounds.X-8), cy)
				// A hover has to be visible, not merely different: a one-point
				// shift is a rounding error, and that is what shipped.
				d := absInt(int(inside.R)-int(outside.R)) + absInt(int(inside.G)-int(outside.G)) + absInt(int(inside.B)-int(outside.B))
				if d < 12 {
					t.Errorf("%s hover is too faint: inside=%v outside=%v delta=%d", label, inside, outside, d)
				}
				tt.MoveTo(ui.Point{X: 0, Y: 0})
				tt.Frame()
				tt.Advance(400 * time.Millisecond)
			}
		})
	}
}
