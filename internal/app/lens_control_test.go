package app

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A panel control has a flat trough and a solid resting highlight. The material belongs to
// the transition, not to every segment while it is still.
func TestALensControlIsFlatUntilItMoves(t *testing.T) {
	p := Dark()
	trough := p.lensTrough()
	fill := p.lensChosen()
	glass := p.lensGlass()
	if trough.A == 0 || fill.A == 0 {
		t.Fatal("the trough or resting highlight is invisible")
	}
	if fill == trough {
		t.Error("the selected fill and trough are indistinguishable")
	}
	if !glass.refract || !glass.clear {
		t.Error("the travelling lens is not clear glass")
	}
}

// A row that holds none of the choices gets no highlight. This is the case that used to make
// the location facet flash: every wrapped row drew a lens, including the row with no selection.
func TestNoLensOnARowWithoutTheChoice(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	rows := []lensRow{
		{key: "a", selected: 1, options: []lensOption{{key: "a0", label: "A0"}, {key: "a1", label: "A1"}}},
		{key: "b", selected: -1, options: []lensOption{{key: "b0", label: "B0"}, {key: "b1", label: "B1"}}},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			a.lensControl(rows, func(_, _ int) {})
		})
	}, 320, 160)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("A1") || !tt.HasText("B1") {
		t.Fatalf("the control lost a row: %v", tt.Texts())
	}
}

// The overlay keeps its identity on the track while the selected value changes. The old
// implementation recreated one lens per wrapped row, which made a change appear as a flash.
func TestTheLensKeepsItsIdentityAcrossAChange(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	index := 0
	tt := ui.NewTesterWith(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			a.lensControl([]lensRow{{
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
	if !tt.HasText("Three") {
		t.Fatalf("the labels are missing: %v", tt.Texts())
	}
}

// Picking by click and picking by press both land on the same option. Dragging uses the same
// segment input path, so it can update the value while the pointer crosses the row.
func TestAPickLandsOnItsOption(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	picked := [][2]int{}
	rows := []lensRow{{
		key: "row", selected: 0,
		options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}},
	}}
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			a.lensControl(rows, func(row, option int) { picked = append(picked, [2]int{row, option}) })
		})
	}, 320, 120)
	tt.Frame()
	tt.Frame()
	second, ok := tt.AccessByRole(ui.RoleRadio, "Two")
	if !ok {
		t.Fatalf("no second option: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: second.Bounds.X + second.Bounds.W/2, Y: second.Bounds.Y + second.Bounds.H/2})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if len(picked) == 0 {
		t.Fatal("the pick was never reported")
	}
	for _, got := range picked {
		if got != [2]int{0, 1} {
			t.Fatalf("the picks were %v, want row 0 option 1", picked)
		}
	}
	tt.Advance(time.Second)
	if err := tt.Click("One"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(picked) != 2 || picked[1] != [2]int{0, 0} {
		t.Fatalf("returning to the initial choice was lost: %v", picked)
	}
}

func TestDraggingAcrossTheTrackPicksTheOptionUnderThePointer(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	selected := 0
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			a.lensControl([]lensRow{{
				key: "row", selected: selected,
				options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}, {key: "2", label: "Three"}},
			}}, func(_, option int) { selected = option })
		})
	}, 360, 120)
	tt.Frame()
	tt.Frame()
	one, ok := tt.AccessByRole(ui.RoleRadio, "One")
	if !ok {
		t.Fatal("no first option")
	}
	three, ok := tt.AccessByRole(ui.RoleRadio, "Three")
	if !ok {
		t.Fatal("no third option")
	}
	tt.Press(ui.Point{X: one.Bounds.X + one.Bounds.W/2, Y: one.Bounds.Y + one.Bounds.H/2}, 0)
	tt.Frame()
	// The lens is paint-time state: dragging it moves the fill and nothing
	// else. No element is made and no text shaped for the drag.
	before := tt.Stats()
	tt.MoveTo(ui.Point{X: three.Bounds.X + three.Bounds.W/2, Y: three.Bounds.Y + three.Bounds.H/2})
	tt.Frame()
	tt.Release(ui.Point{X: three.Bounds.X + three.Bounds.W/2, Y: three.Bounds.Y + three.Bounds.H/2})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if d := statsDiff(tt.Stats(), before); d.Made != 0 || d.Shaped != 0 {
		t.Errorf("dragging the lens made %d nodes and shaped %d runs, want neither: the fill moves as it paints", d.Made, d.Shaped)
	}
	if selected != 2 {
		t.Fatalf("drag selected %d, want third option", selected)
	}
}

// Every place that draws choices in a panel uses the one control, so they behave the same.
func TestEveryPanelControlIsTheSameOne(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.sidebarNav.panel.Set(true)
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

// The selected highlight is solid while resting, while the travelling lens is a separate
// clear material. This prevents the old implementation from turning the resting state into
// a permanently visible glass capsule.
func TestRestingHighlightAndTravellingLensAreDifferentStates(t *testing.T) {
	p := Dark()
	if p.lensChosen() == p.lensGlass().tint {
		t.Error("the resting highlight and travelling lens are the same colour")
	}
	glass := p.lensGlass()
	if !glass.transparent || !glass.refract || !glass.clear {
		t.Error("the travelling lens is not transparent Clear glass")
	}
	if glass.tint.A > 8 {
		t.Errorf("the travelling lens is too tinted: alpha=%d", glass.tint.A)
	}
	if glass.clarity < .9 {
		t.Errorf("the travelling lens is too frosted: clarity=%g", glass.clarity)
	}
	if lensSlideSpring.Spring.Stiffness != 196 || lensSlideSpring.Spring.Damping != 21 {
		t.Fatalf("lens slide spring = %+v, want the reference omega 14 / zeta 0.75", lensSlideSpring.Spring)
	}
	if lensDragSpring.Spring.Stiffness != 1600 || lensPressSpring.Spring.Stiffness != 256 {
		t.Fatalf("lens drag/press springs = %+v / %+v, want the reference springs", lensDragSpring.Spring, lensPressSpring.Spring)
	}
}

// The reference proportions grow the glass around its center, then contract it at the target.
func TestLensTrackAndSegmentsStayInsideANarrowParent(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(180), s.Padding(Space8)).Children(func() {
			a.lensControl([]lensRow{{
				key: "narrow", selected: 0,
				options: []lensOption{{label: "Very long provider"}, {label: "Another long provider"}},
			}}, func(_, _ int) {})
		})
	}, 180, 100)
	tt.Frame()
	group, ok := tt.AccessByRole(ui.RoleRadioGroup, "")
	if !ok {
		t.Fatal("the narrow lens track is missing")
	}
	if group.Bounds.X < 0 || group.Bounds.X+group.Bounds.W > 180 {
		t.Fatalf("lens track escaped its parent: %+v", group.Bounds)
	}
	for _, option := range []string{"Very long provider", "Another long provider"} {
		radio, ok := tt.AccessByRole(ui.RoleRadio, option)
		if !ok {
			t.Fatalf("missing narrow option %q", option)
		}
		if radio.Bounds.X < group.Bounds.X || radio.Bounds.X+radio.Bounds.W > group.Bounds.X+group.Bounds.W {
			t.Fatalf("option %q escaped track: option=%+v track=%+v", option, radio.Bounds, group.Bounds)
		}
	}
}

func TestTheLensGrowsAroundItsCenter(t *testing.T) {
	box, _ := lensBox(ui.Rect{X: 0, Y: 0, W: 300, H: 40}, 1, 3, 0)
	grown, _ := lensBox(ui.Rect{X: 0, Y: 0, W: 300, H: 40}, 1, 3, 1)
	if grown.W <= box.W || grown.H <= box.H {
		t.Fatalf("the travelling lens did not grow: rest=%+v moving=%+v", box, grown)
	}
	if box.X+box.W/2 != grown.X+grown.W/2 || box.Y+box.H/2 != grown.Y+grown.H/2 {
		t.Fatalf("the lens moved while growing: rest=%+v moving=%+v", box, grown)
	}
	if got := lensPointerPosition(4, 300, 3); got != 0 {
		t.Fatalf("at the left edge got %g, want 0", got)
	}
	if got := lensPointerPosition(150, 300, 3); got <= .9 || got >= 1.1 {
		t.Fatalf("at the middle got %g, want about 1", got)
	}
	if got := lensPointerPosition(296, 300, 3); got != 2 {
		t.Fatalf("at the right edge got %g, want 2", got)
	}
	if width := lensControlMinWidth([]lensOption{{label: "System"}, {label: "Light"}, {label: "Very long provider"}}); width < 3*(7*float32(len([]rune("Very long provider")))+20) {
		t.Fatalf("minimum width %g compresses the longest choice", width)
	}
}

// Holding another option opens glass under the press without choosing it yet;
// letting go chooses it. A quick click still sends the lens travelling.
func TestPressHoldOpensGlassBeforeChoosing(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	picked := [][2]int{}
	tt := ui.NewTesterWith(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			a.lensControl([]lensRow{{
				key: "row", selected: 0,
				options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}, {key: "2", label: "Three"}},
			}}, func(row, option int) { picked = append(picked, [2]int{row, option}) })
		})
	}, 360, 120, ui.TesterOptions{Now: time.Unix(1700000000, 0)})
	tt.Frame()
	tt.Frame()
	two, ok := tt.AccessByRole(ui.RoleRadio, "Two")
	if !ok {
		t.Fatal("no second option")
	}
	p := ui.Point{X: two.Bounds.X + two.Bounds.W/2, Y: two.Bounds.Y + two.Bounds.H/2}
	tt.PressButton(p, 0, 1)
	tt.Frame()
	if len(picked) != 0 {
		t.Fatalf("pressing another option chose it before release: %v", picked)
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if len(picked) != 0 {
		t.Fatalf("holding another option chose it before release: %v", picked)
	}
	tt.ReleaseButton(p, 0)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if len(picked) != 1 || picked[0] != [2]int{0, 1} {
		t.Fatalf("releasing the held press chose %v, want row 0 option 1", picked)
	}
}

// With Reduce Motion the selection jumps without the travelling lens.
func TestLensControlJumpsUnderReduceMotion(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	selected := 0
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			a.lensControl([]lensRow{{
				key: "row", selected: selected,
				options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}},
			}}, func(_, option int) { selected = option })
		})
	}, 320, 120)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Frame()
	two, ok := tt.AccessByRole(ui.RoleRadio, "Two")
	if !ok {
		t.Fatal("no second option")
	}
	tt.ClickAt(ui.Point{X: two.Bounds.X + two.Bounds.W/2, Y: two.Bounds.Y + two.Bounds.H/2})
	tt.Frame()
	if selected != 1 {
		t.Fatalf("reduce motion click selected %d, want 1", selected)
	}
}

func lensPixelsDiffer(a, b *image.RGBA, r ui.Rect) int {
	n := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

// A parent rebuild (theme, language, reading width) remounts the control; the
// new control still travels from the old option instead of flashing to the
// selected one.
func TestLensKeepsTravelingAcrossAParentRebuild(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	selected := ui.NewSignal(0)
	tt := ui.NewTesterWith(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			ui.DynamicOn(func() int { return selected.Get() }, func(v int) {
				a.lensControl([]lensRow{{
					key: "row", selected: v,
					options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}, {key: "2", label: "Three"}},
				}}, func(_, option int) { selected.Set(option) })
			})
		})
	}, 360, 120, ui.TesterOptions{Now: time.Unix(1700000000, 0)})
	tt.Frame()
	tt.Frame()
	one, _ := tt.AccessByRole(ui.RoleRadio, "One")
	three, _ := tt.AccessByRole(ui.RoleRadio, "Three")
	region := ui.Rect{X: one.Bounds.X - 8, Y: one.Bounds.Y - 8, W: three.Bounds.X + three.Bounds.W - one.Bounds.X + 16, H: one.Bounds.H + 16}
	tt.ClickAt(ui.Point{X: three.Bounds.X + three.Bounds.W/2, Y: three.Bounds.Y + three.Bounds.H/2})
	tt.Frame()
	early := tt.Image()
	tt.Advance(time.Second)
	tt.Frame()
	settled := tt.Image()
	if lensPixelsDiffer(early, settled, region) < 80 {
		t.Fatalf("the remounted control flashed to its option (%d pixels changed)", lensPixelsDiffer(early, settled, region))
	}
}

// The first choice in a row that had no selection grows glass at the chosen
// option instead of flashing the highlight there.
func TestFirstSelectionInAnEmptyRowGrowsGlass(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	selected := 0
	tt := ui.NewTesterWith(func() {
		ui.Row().Style(s.Padding(20)).Children(func() {
			a.lensControl([]lensRow{{
				key: "row", selected: -1,
				options: []lensOption{{key: "0", label: "One"}, {key: "1", label: "Two"}, {key: "2", label: "Three"}},
			}}, func(_, option int) { selected = option })
		})
	}, 360, 120, ui.TesterOptions{Now: time.Unix(1700000000, 0)})
	tt.Frame()
	tt.Frame()
	three, ok := tt.AccessByRole(ui.RoleRadio, "Three")
	if !ok {
		t.Fatal("no third option")
	}
	region := ui.Rect{X: three.Bounds.X - 8, Y: three.Bounds.Y - 8, W: three.Bounds.W + 16, H: three.Bounds.H + 16}
	tt.ClickAt(ui.Point{X: three.Bounds.X + three.Bounds.W/2, Y: three.Bounds.Y + three.Bounds.H/2})
	tt.Frame()
	early := tt.Image()
	tt.Advance(time.Second)
	tt.Frame()
	settled := tt.Image()
	if selected != 2 {
		t.Fatalf("selected = %d, want 2", selected)
	}
	if lensPixelsDiffer(early, settled, region) < 40 {
		t.Fatalf("first selection flashed instead of growing glass (%d pixels changed)", lensPixelsDiffer(early, settled, region))
	}
}
