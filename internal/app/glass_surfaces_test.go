package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Every interactive surface that sits on the window's material is the same material.
//
// The window is glass — light through a pane, a rim that catches it on one edge, a body
// that is never quite flat. A control drawn as a flat fill on a pane of real material is
// a hole in that material at the one moment a person is looking straight at it, which is
// exactly when they are pointing at it.
func TestEveryControlIsTheWindowsMaterial(t *testing.T) {
	p := Dark()
	for _, tc := range []struct {
		name    string
		surface chromeGlass
	}{
		{"a switch's track, off", p.switchTrack(false)},
		{"a switch's track, on", p.switchTrack(true)},
		{"a switch's knob", p.switchKnob()},
		{"a popover's chosen row", p.chosenRow()},
		{"a menu row under the pointer", p.menuItemHover()},
		{"a waiting message", p.queueGlass()},
		{"a history bar", p.historyGlass()},
		{"the same bar, under the pointer", p.historyGlassHover()},
		{"the same, under the pointer", p.queueGlassHover()},
		{"a popover", p.glassSurface(.68, .64)},
		{"a dialog", p.glassSurface(.78, .74)},
	} {
		if tc.surface.tint.A == 0 {
			t.Errorf("%s has no tint", tc.name)
		}
		// Glass, not paint: the material takes its colour from what is behind it, which
		// only happens when it is drawn through the glass shader rather than filled.
		if !tc.surface.refract {
			t.Errorf("%s is a flat fill, not glass", tc.name)
		}
	}
}

// A search field is a recessed trough rather than a floating pane: search
// filters the page instead of acting on it, so the glass is cut into the
// surface with a darker fill, no refraction, and inset edges that sink it.
func TestSearchFieldIsARecessedTrough(t *testing.T) {
	for _, p := range []Palette{Dark(), Light()} {
		for _, tc := range []struct {
			name    string
			surface chromeGlass
		}{
			{"at rest", p.searchGlass()},
			{"under the pointer", p.searchGlassHover()},
			{"with the caret", p.searchGlassFocus()},
		} {
			if tc.surface.tint.A == 0 {
				t.Errorf("%v: search field %s has no tint", p.isLight(), tc.name)
			}
			if tc.surface.refract {
				t.Errorf("%v: search field %s refracts like a floating pane", p.isLight(), tc.name)
			}
		}
		if shadows := p.searchWellShadows(); len(shadows) < 2 || !shadows[0].Inset || !shadows[1].Inset {
			t.Errorf("%v: search well needs inset shadows, got %+v", p.isLight(), shadows)
		}
	}
}

// A switch's knob never takes its track's colour, or it would disappear into it when on.
func TestTheKnobDoesNotTakeTheTracksColour(t *testing.T) {
	p := Dark()
	on := p.switchTrack(true)
	knob := p.switchKnob()
	if on.tint == knob.tint {
		t.Error("the knob and the lit track are the same tint")
	}
	// The lit track is the accent, and the knob is the material, not the accent: a
	// blue knob on a blue track is one shape, not a switch.
	if on.tint.R == knob.tint.R && on.tint.G == knob.tint.G && on.tint.B == knob.tint.B {
		t.Error("the knob is the accent too")
	}
}

// The chosen item of a popover and the item under the pointer are different facts and
// must not look the same.
func TestAPopoverTellsChosenFromPointedAt(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The two surfaces differ in tint, which is what makes the states tell apart at a
	// glance rather than by remembering which one moves.
	hover := a.pal.menuItemHover()
	chosen := a.pal.chosenRow()
	if hover.tint == chosen.tint {
		t.Error("the chosen row and the pointed-at row are the same tint")
	}
}
