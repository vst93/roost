package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The reading-width button draws the width the transcript has now, and its
// tooltip says what a click does to it.
//
// The two halves are for two different questions. A person looks at the icon to
// confirm the state they are reading in, and at the tooltip to learn what the
// click will do; an icon cannot say "this is not what you have", so a drawing of
// the other view reads as the current one and the button lies.
func TestTheReadingWidthButtonShowsTheWidthItHas(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)

	// The standard column draws the narrow column, and its tooltip offers the
	// full width.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("header.readingStandard"))
	if !ok {
		t.Fatalf("the standard column does not draw itself; it has %v", tt.Texts())
	}
	if !strings.Contains(btn.Description, S("header.readingWideAction")) {
		t.Errorf("the tooltip does not offer the full width: %q", btn.Description)
	}
	if err := tt.Click(S("header.readingStandard")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().WideChat {
		t.Fatal("the button did not switch to the full width")
	}
	if left, _, _ := r18ProseSpan(t, tt, true); left > a.sidebarWidth+transcriptPad+1 {
		t.Fatalf("transcript still has the standard gutter after widening: left=%g", left)
	}

	// The full width draws the wide frame, and its tooltip offers the standard
	// column: the two states must not share one glyph, or the button would look
	// the same before and after.
	btn, ok = tt.AccessByRole(ui.RoleButton, S("header.readingWide"))
	if !ok {
		t.Fatalf("the full width does not draw itself; it has %v", tt.Texts())
	}
	if !strings.Contains(btn.Description, S("header.readingStandardAction")) {
		t.Errorf("the tooltip does not offer the standard column: %q", btn.Description)
	}
	if _, ok := tt.Find(S("header.readingStandard")); ok {
		t.Error("both width buttons are on screen at once")
	}
	if err := tt.Click(S("header.readingWide")); err != nil {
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
	// A menu item is an action, so it names the view a click reaches — the same
	// thing the button's tooltip says.
	if got, want := readingWidthMenuLabel(false), S("header.readingWideAction"); got != want {
		t.Errorf("in the standard column the menu says %q, want %q", got, want)
	}
	if got, want := readingWidthMenuLabel(true), S("header.readingStandardAction"); got != want {
		t.Errorf("in the full width the menu says %q, want %q", got, want)
	}
}
