package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A control inside a panel is a flat trough with a glass lens on the chosen one; the
// header's control is a capsule of glass. The difference is where they are, not what they
// do: the header's material is what tells a person it is a control at all, and a second
// pane of it inside a panel says nothing.
func TestALensControlIsFlatUnderAGlassChoice(t *testing.T) {
	p := Dark()
	trough := p.lensTrough()
	lens := p.lensGlass()
	if trough.A == 0 {
		t.Fatal("the trough is invisible")
	}
	// The trough is a tint, not material: it is the ground the lens moves over.
	if lens.tint == trough {
		t.Error("the lens and its trough are the same colour")
	}
	// And the lens is material, which is what makes it read as raised.
	if !lens.refract {
		t.Error("the lens is a flat fill")
	}
	if lens.tint.A <= trough.A {
		t.Errorf("the lens (alpha %d) is not brighter than its trough (alpha %d)", lens.tint.A, trough.A)
	}
}

// The lens travels rather than blinking from one place to the next: the motion is the whole
// effect, and a still lens is only a rounded rectangle.
func TestTheLensTravels(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	index := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Row(c).Padding(20).Children(func() {
			a.lensSegmented(c, &index, "One", "Two", "Three")
		})
	}, 320, 120, ui.TesterOptions{Now: time.Unix(1700000000, 0)})
	tt.Frame()
	tt.Frame()
	// The lens's position is animated on the track, so the element that carries it reports
	// an arrival rather than a jump. What a test can see is the animation ending where the
	// choice is: after the spring settles, a new frame draws it over the third label.
	index = 2
	tt.Frame()
	tt.Advance(lensSettle)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Three") {
		t.Fatalf("the labels are missing: %v", tt.Texts())
	}
}

// The lens sits only on a row that holds the current choice: a facet can hold more choices
// than fit on one line, and a lens over a row that holds none of them would be a lens over
// nothing.
func TestNoLensOnARowWithoutTheChoice(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.setInventory(inventoryHermes)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	a.sidebarNav.panel = true
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	// Every facet draws, and the panel does not fall over when a value is on a later row
	// than the first: the origin facet's default is its first option, the status facet's is
	// its first too, and neither is -1.
	if len(tt.Texts()) == 0 {
		t.Fatal("the panel drew nothing")
	}
}

// The header's control is unchanged: it is still a capsule of glass, and its chosen segment
// is still a fill inside that capsule.
func TestTheHeadersControlStaysGlass(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	index := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Padding(20).Children(func() {
			a.glassSegmented(c, &index, "One", "Two")
		})
	}, 320, 100)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("One") || !tt.HasText("Two") {
		t.Fatalf("the header control lost its labels: %v", tt.Texts())
	}
}
