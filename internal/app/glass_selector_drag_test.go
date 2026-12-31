package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// The phone module dock is a slider as well as a switch: a press anywhere in
// the capsule, including its padding, can start a drag and the lens follows
// the pointer until release chooses the module under it. Both a mouse drag and
// a finger drag land on the same choices.
func TestPhoneModuleDockFollowsADragFromAnyPoint(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return workspaceFixture{sent: make(chan string, 4)}, nil
	})
	waitForApp(t, a, func() bool {
		conn, ok := a.client.Conn("herdr")
		return ok && conn.State == client.StateConnected
	})
	a.hasSel.Set(false)
	a.setInventory(inventoryHermes)
	a.refresh()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	dock, ok := tt.AccessByRole(ui.RoleTabList, S("sidebar.moduleMenu"))
	if !ok {
		t.Fatal("phone module dock missing")
	}
	choices := a.inventoryChoices()
	left := ui.Point{X: dock.Bounds.X + 1, Y: dock.Bounds.Y + dock.Bounds.H/2}
	right := ui.Point{X: dock.Bounds.X + dock.Bounds.W - 1, Y: left.Y}

	tt.Press(left, 0)
	tt.Frame()
	tt.MoveTo(right)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("dragging the dock did not move its lens")
	}
	tt.Release(right)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if got, want := a.inventory.Peek(), choices[len(choices)-1]; got != want {
		t.Fatalf("mouse drag chose %v, want %v", got, want)
	}

	tt.FingerDown(right)
	tt.FingerMove(left)
	tt.Frame()
	tt.FingerUp(left)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if got, want := a.inventory.Peek(), choices[0]; got != want {
		t.Fatalf("finger drag chose %v, want %v", got, want)
	}
}

// The panel lens controls are sliders from any point of their track too,
// including the outer padding: pressing there and dragging to the last option
// picks it, and no rebuild happens just to move the lens.
func TestPanelLensDragStartsFromTheTrackEdge(t *testing.T) {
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
	group, ok := tt.AccessByRole(ui.RoleRadioGroup, "")
	if !ok {
		t.Fatal("lens control missing")
	}
	left := ui.Point{X: group.Bounds.X + 1, Y: group.Bounds.Y + group.Bounds.H/2}
	right := ui.Point{X: group.Bounds.X + group.Bounds.W - 1, Y: left.Y}
	tt.FingerDown(left)
	tt.Frame()
	tt.FingerMove(right)
	tt.Frame()
	if selected != 0 {
		t.Fatalf("drag changed the choice before release: %d", selected)
	}
	tt.FingerUp(right)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if selected != 2 {
		t.Fatalf("finger drag selected %d, want the last option", selected)
	}
}

// Both the phone dock and the panel controls paint the same lens with the same
// slide spring, so a change looks and moves the same everywhere.
func TestGlassSelectorControlsShareTheDockLensAndMotion(t *testing.T) {
	if lensSlideSpring.Spring.Stiffness != 196 || lensSlideSpring.Spring.Damping != 21 {
		t.Fatalf("slide spring = %+v, want the dock's omega 14 / zeta 0.75", lensSlideSpring.Spring)
	}
	if lensDragSpring.Spring.Stiffness != 1600 || lensPressSpring.Spring.Stiffness != 256 {
		t.Fatalf("drag/press springs = %+v / %+v, want the reference springs", lensDragSpring.Spring, lensPressSpring.Spring)
	}
	if lensTravelSwell != 1.35 {
		t.Fatalf("travel swell = %g, want 1.35", lensTravelSwell)
	}
	box, _ := phoneDockLensBox(ui.Rect{X: 0, Y: 0, W: 300, H: 52}, 1, 3, 0)
	grown, _ := phoneDockLensBox(ui.Rect{X: 0, Y: 0, W: 300, H: 52}, 1, 3, 1)
	if grown.W <= box.W || grown.H <= box.H {
		t.Fatalf("travelling dock lens did not swell: rest=%+v moving=%+v", box, grown)
	}
	if box.X+box.W/2 != grown.X+grown.W/2 || box.Y+box.H/2 != grown.Y+grown.H/2 {
		t.Fatalf("dock lens moved while swelling: rest=%+v moving=%+v", box, grown)
	}
}
