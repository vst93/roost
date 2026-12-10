package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The reading-width control is a switch between two views, not a state that is
// on or off. A person reads the drawing to know where the click leads, so the
// button must show the *other* view: a highlighted square said "this is on" and
// left the direction to be discovered by clicking it.
func TestTheReadingWidthButtonShowsTheViewItSwitchesTo(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)

	// The standard column offers the full width, and says so.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find(S("header.readingWide")); !ok {
		t.Fatalf("the standard column has no %q button; it has %v",
			S("header.readingWide"), tt.Texts())
	}
	if err := tt.Click(S("header.readingWide")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().WideChat {
		t.Fatal("the button did not switch to the full width")
	}

	// The full width offers the standard column, with a different drawing:
	// the two views must not share one glyph, or the button would look the
	// same before and after and only its highlight would move — which is the
	// thing this replaces.
	if _, ok := tt.Find(S("header.readingStandard")); !ok {
		t.Fatalf("the full width has no %q button; it has %v",
			S("header.readingStandard"), tt.Texts())
	}
	if _, ok := tt.Find(S("header.readingWide")); ok {
		t.Error("both width buttons are on screen at once")
	}
	if err := tt.Click(S("header.readingStandard")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.Get().WideChat {
		t.Fatal("the button did not switch back to the standard column")
	}
}

// The two drawings are different files, and the button draws the one it names.
func TestTheReadingWidthButtonDrawsTwoDifferentIcons(t *testing.T) {
	narrow, wide := icon("width-narrow"), icon("width-wide")
	if narrow == nil || wide == nil {
		t.Fatal("a width icon is missing from the set")
	}
	if narrow == wide {
		t.Fatal("both widths share one drawing, so the button cannot show the switch")
	}
}

// The overflow menu names the view it switches to as the button does. A menu
// item that said "Toggle reading width" made a person click to learn which way
// it went.
func TestTheOverflowMenuNamesTheWidthItSwitchesTo(t *testing.T) {
	if got, want := readingWidthMenuLabel(false), S("header.readingWide"); got != want {
		t.Errorf("in the standard column the menu says %q, want %q", got, want)
	}
	if got, want := readingWidthMenuLabel(true), S("header.readingStandard"); got != want {
		t.Errorf("in the full width the menu says %q, want %q", got, want)
	}
}
