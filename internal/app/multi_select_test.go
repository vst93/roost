package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func TestMultiSelectClickTogglesAndFlipsChecked(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	oneSel, twoSel := ui.NewSignal(false), ui.NewSignal(true)
	got := [][2]int{}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			a.multiSelectControl([]multiSelectRow{{
				key: "row",
				options: []multiSelectOption{
					{key: "one", label: "One", selected: oneSel.Get},
					{key: "two", label: "Two", selected: twoSel.Get},
				},
			}}, func(row, option int) bool {
				got = append(got, [2]int{row, option})
				sels := []*ui.Signal[bool]{oneSel, twoSel}
				sels[option].Set(!sels[option].Peek())
				return true
			})
		})
	}, 360, 120)
	tt.Frame()
	tt.Frame()
	one, ok := tt.AccessByRole(ui.RoleCheckBox, "One")
	if !ok || one.Checked {
		t.Fatalf("One should start unchecked: %+v ok=%v", one, ok)
	}
	two, ok := tt.AccessByRole(ui.RoleCheckBox, "Two")
	if !ok || !two.Checked {
		t.Fatalf("Two should start checked: %+v ok=%v", two, ok)
	}
	tt.ClickAt(ui.Point{X: one.Bounds.X + one.Bounds.W/2, Y: one.Bounds.Y + one.Bounds.H/2})
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(got) != 1 || got[0] != [2]int{0, 0} || !oneSel.Peek() {
		t.Fatalf("click did not toggle One: got=%v one=%v", got, oneSel.Peek())
	}
	one, ok = tt.AccessByRole(ui.RoleCheckBox, "One")
	if !ok || !one.Checked {
		t.Fatalf("One did not flip to checked: %+v ok=%v", one, ok)
	}
}

func TestMultiSelectDisabledOptionIgnoresClicks(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	selected := []bool{true, false}
	calls := 0
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			a.multiSelectControl([]multiSelectRow{{
				key: "row",
				options: []multiSelectOption{
					{key: "ok", label: "Enabled", selected: func() bool { return selected[0] }},
					{key: "no", label: "Locked", tooltip: "needs a remote connection", disabled: func() bool { return true }, selected: func() bool { return selected[1] }},
				},
			}}, func(row, option int) bool {
				calls++
				selected[option] = !selected[option]
				return true
			})
		})
	}, 360, 120)
	tt.Frame()
	tt.Frame()
	locked, ok := tt.AccessByRole(ui.RoleCheckBox, "Locked")
	if !ok {
		t.Fatalf("the locked option is missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: locked.Bounds.X + locked.Bounds.W/2, Y: locked.Bounds.Y + locked.Bounds.H/2})
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if calls != 0 || selected[1] {
		t.Fatalf("a disabled option accepted a click: calls=%d selected=%v", calls, selected)
	}
	if locked.Description != "needs a remote connection" {
		t.Fatalf("the disabled option lost its tooltip: %+v", locked)
	}
}

func TestMultiSelectSelectedOptionHasAccentAndMark(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			a.multiSelectControl([]multiSelectRow{{
				key: "row",
				options: []multiSelectOption{
					{key: "on", label: "On", selected: func() bool { return true }},
					{key: "off", label: "Off", selected: func() bool { return false }},
				},
			}}, func(_, _ int) bool { return true })
		})
	}, 360, 120)
	tt.Frame()
	tt.Frame()
	on, ok := tt.AccessByRole(ui.RoleCheckBox, "On")
	if !ok || !on.Checked {
		t.Fatalf("the selected option is not checked: %+v ok=%v", on, ok)
	}
	if tt.HasText("✓") == false {
		t.Fatalf("the selected option has no check mark: %v", tt.Texts())
	}
	p := Dark()
	if got := a.multiSelectGlass(true); got.tint != p.AccentFill {
		t.Fatalf("the selected chip is not accent filled: %+v", got)
	}
	if got := a.multiSelectGlass(false); got.tint != p.controlGlass().tint || got.rim != p.glassRim() {
		t.Fatalf("the resting chip is not clear glass with a rim: %+v", got)
	}
}

func TestMultiSelectSpaceTogglesFocusedOption(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	oneSel, twoSel := ui.NewSignal(false), ui.NewSignal(false)
	got := -1
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			a.multiSelectControl([]multiSelectRow{{
				key: "row",
				options: []multiSelectOption{
					{key: "one", label: "One", selected: oneSel.Get},
					{key: "two", label: "Two", selected: twoSel.Get},
				},
			}}, func(_, option int) bool {
				got = option
				sels := []*ui.Signal[bool]{oneSel, twoSel}
				sels[option].Set(!sels[option].Peek())
				return true
			})
		})
	}, 360, 120)
	tt.Frame()
	tt.Frame()
	if err := tt.Focus("One"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if got != 0 || !oneSel.Peek() {
		t.Fatalf("Space did not toggle the focused option: got=%d one=%v", got, oneSel.Peek())
	}
	if err := tt.Focus("One"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if oneSel.Peek() || got != 0 {
		t.Fatalf("the second Space press did not toggle back: one=%v got=%d", oneSel.Peek(), got)
	}
}

// Direct connections keep the remote kinds out of reach while the form shows them.
func TestRemoteKindDisabledKindsWithDirectTransport(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.form.transport.Set(0)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			a.remoteKindChoices()
		})
	}, 500, 200)
	tt.Frame()
	tt.Frame()
	for _, kind := range []core.SourceKind{core.KindHerdrTUI, core.KindHerdrCore} {
		info, ok := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(kind))
		if !ok {
			t.Fatalf("option %s is missing", kind)
		}
		if info.Disabled != true {
			t.Fatalf("%s should be disabled on a direct connection", kind)
		}
	}
	hermes, ok := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHermes))
	if !ok || hermes.Disabled {
		t.Fatalf("Hermes must stay enabled on a direct connection: %+v", hermes)
	}
	// Clicking a remote kind on direct transport must leave the selection alone.
	herdr, _ := tt.AccessByRole(ui.RoleCheckBox, sourceKindBadge(core.KindHerdrTUI))
	tt.ClickAt(ui.Point{X: herdr.Bounds.X + herdr.Bounds.W/2, Y: herdr.Bounds.Y + herdr.Bounds.H/2})
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if a.kindSelected(core.KindHerdrTUI) {
		t.Fatal("clicking a disabled remote kind selected it")
	}
	if !a.kindSelected(core.KindHermes) {
		t.Fatal("Hermes was deselected")
	}
}
