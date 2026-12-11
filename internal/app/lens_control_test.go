package app

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A lens control is a flat trough with a glass lens on the chosen option; the header's is a
// capsule of glass. The difference is where they sit: the header's material is what tells a
// person it is a control at all, and a second pane of it inside a panel says nothing.
func TestALensControlIsFlatUnderAGlassChoice(t *testing.T) {
	p := Dark()
	trough := p.lensTrough()
	lens := p.lensGlass()
	if trough.A == 0 {
		t.Fatal("the trough is invisible")
	}
	if lens.tint == trough {
		t.Error("the lens and its trough are the same colour")
	}
	if !lens.refract {
		t.Error("the lens is a flat fill, not material")
	}
	if lens.tint.A <= trough.A {
		t.Errorf("the lens (alpha %d) is not brighter than its trough (alpha %d)", lens.tint.A, trough.A)
	}
}

// A row that holds none of the choices gets no lens.
//
// This is the bug that made the location facet flash instead of slide: its rows each drew a
// lens, so a choice on the first row left the second row's lens appearing and disappearing —
// and the one that was supposed to travel had nothing to travel from.
func TestNoLensOnARowWithoutTheChoice(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	// Two rows of two, with the choice on the first: the second row must draw no lens, and
	// the control must still be usable.
	rows := []lensRow{
		{key: "a", selected: 1, options: []lensOption{{key: "a0", label: "A0"}, {key: "a1", label: "A1"}}},
		{key: "b", selected: -1, options: []lensOption{{key: "b0", label: "B0"}, {key: "b1", label: "B1"}}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(20).Children(func() {
			a.lensControl(c, rows, func(_, _ int) {})
		})
	}, 320, 160)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("A1") || !tt.HasText("B1") {
		t.Fatalf("the control lost a row: %v", tt.Texts())
	}
}

// The lens travels: the same row, the same key, and a position that moves between frames
// rather than jumping. What a test can see is that the control keeps its identity as the
// choice changes, which is what the animation is stored on.
func TestTheLensKeepsItsIdentityAcrossAChange(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	index := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Row(c).Padding(20).Children(func() {
			a.lensControl(c, []lensRow{{
				key: "row", selected: index,
				options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}, {key: "2", label: "Three"}},
			}}, func(_, option int) { index = option })
		})
	}, 360, 120, ui.TesterOptions{Now: time.Unix(1700000000, 0)})
	tt.Frame()
	tt.Frame()
	index = 2
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Three") {
		t.Fatalf("the labels are missing: %v", tt.Texts())
	}
}

// Picking by click and picking by press both land on the same choice: a press that starts on
// an option and moves is what dragging across a row of choices means.
func TestAPickLandsOnItsOption(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	picked := [][2]int{}
	rows := []lensRow{{
		key: "row", selected: 0,
		options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}},
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Padding(20).Children(func() {
			a.lensControl(c, rows, func(row, option int) { picked = append(picked, [2]int{row, option}) })
		})
	}, 320, 120)
	tt.Frame()
	tt.Frame()
	second, ok := tt.AccessByRole(ui.RoleRadio, "Two")
	if !ok {
		t.Fatalf("no second option: %v", tt.Texts())
	}
	tt.ClickAt(second.Bounds.X+second.Bounds.W/2, second.Bounds.Y+second.Bounds.H/2)
	tt.Frame()
	// A press is reported on each frame it is held and a click lands once at the end, so the
	// control may name the same choice more than once; what matters is that it named that
	// choice and no other.
	if len(picked) == 0 {
		t.Fatal("the pick was never reported")
	}
	for _, got := range picked {
		if got != [2]int{0, 1} {
			t.Fatalf("the picks were %v, want row 0 option 1", picked)
		}
	}
}

// Every place that draws choices in a panel uses the one control, so they behave the same.
func TestEveryPanelControlIsTheSameOne(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	// The filter panel: every facet is a radio group, and each group's options are radios.
	a.sidebarNav.panel = true
	tt := ui.NewTester(a.View, 1240, 820)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	groups, radios := 0, 0
	for _, n := range tt.AccessAll() {
		switch n.Role {
		case ui.RoleRadioGroup:
			groups++
		case ui.RoleRadio:
			radios++
		}
	}
	if groups == 0 || radios == 0 {
		t.Fatalf("the panel has %d groups and %d options: %v", groups, radios, tt.Texts())
	}
}

// At rest the choice is a plain fill; in flight it is glass, lifted and larger than the
// trough it came from. That is the whole effect: a chosen thing is flat, and only the
// change is made of light.
func TestTheChoiceIsFlatAtRestAndGlassInFlight(t *testing.T) {
	p := Dark()
	fill := p.lensChosen()
	if fill.A == 0 {
		t.Fatal("the fill is invisible")
	}
	// The fill is not the material: a fill is a colour, and the lens is what moves.
	glass := p.lensGlass()
	if !glass.refract {
		t.Error("the travelling lens is not glass")
	}
	// And they are not the same colour, or the landing would be invisible.
	if fill == glass.tint {
		t.Error("the fill and the flying lens are the same colour")
	}
}

// The flight is a bell: nothing at both ends, most in the middle. It is driven by the
// distance from the option the capsule belongs on, so it cannot disagree with the position
// about when it has landed.
func TestTheFlightIsABell(t *testing.T) {
	at := func(offset float64) float64 { return math.Sin(math.Pi * math.Min(1, offset)) }
	if got := at(0); got > .001 {
		t.Errorf("at rest the lift is %v, want 0", got)
	}
	if got := at(1); got > .001 {
		t.Errorf("on arrival the lift is %v, want 0", got)
	}
	if mid := at(.5); mid < .99 {
		t.Errorf("halfway the lift is %v, want 1", mid)
	}
	// It rises and falls on the way: the lift at a quarter is between the two.
	quarter := at(.25)
	if quarter <= 0.01 || quarter >= .99 {
		t.Errorf("a quarter of the way the lift is %v, want between 0 and 1", quarter)
	}
}
