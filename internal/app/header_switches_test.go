package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The details control shows the view it switches to, as the reading-width
// control does, and the two carry different drawings.
//
// It used to draw "fold" in both directions, so the button looked the same before
// and after and a person had to click it to learn what it did.
func TestTheDetailsButtonShowsTheViewItSwitchesTo(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The ordinary transcript has its tool lines folded one by one, so the
	// offer is to open them all.
	if _, ok := tt.Find(S("header.unfoldAll")); !ok {
		t.Fatalf("nothing to open every detail; the surface has %v", tt.Texts())
	}
	if err := tt.Click(S("header.unfoldAll")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.contentMode <= 0 {
		t.Fatal("the button did not fold every detail")
	}
	// With everything open the button offers the other view, under a name that
	// says so: the two states are not one glyph with a highlight.
	if _, ok := tt.Find(S("header.foldAll")); !ok {
		t.Fatalf("nothing to fold every detail; the surface has %v", tt.Texts())
	}
	if _, ok := tt.Find(S("header.unfoldAll")); ok {
		t.Error("both detail buttons are on screen at once")
	}
	if err := tt.Click(S("header.foldAll")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.contentMode >= 0 {
		t.Fatal("the button did not open every detail again")
	}
}

// The two drawings are different files.
func TestTheDetailsButtonDrawsTwoDifferentIcons(t *testing.T) {
	if icon("fold-all") == icon("unfold-all") {
		t.Fatal("both directions share one drawing, so the button cannot show the switch")
	}
}

// The wide window's overflow menu carries nothing. Every action it used to hold
// has a button on the surface, so its one item was a duplicate of one of them.
func TestTheWideHeaderMenuIsEmpty(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	menu := r12OpenMore(t, tt, a.sidebarWidth)
	if len(menu) != 0 {
		t.Errorf("the wide window's overflow menu offers %v, want nothing", menu)
	}
}

// A phone has no room for the buttons, so the menu still carries them, and it
// names the details action after the view it switches to as the button does.
func TestThePhoneHeaderMenuCarriesTheActions(t *testing.T) {
	// The menu's label is what this pins; it does not need a phone to be built.
	a := newTest(t)
	waitSessions(t, a)
	if got, want := a.contentDisclosureMenuLabel(), S("header.unfoldAll"); got != want {
		t.Errorf("the menu says %q, want %q", got, want)
	}
	a.contentMode = 1
	if got, want := a.contentDisclosureMenuLabel(), S("header.foldAll"); got != want {
		t.Errorf("with every detail open the menu says %q, want %q", got, want)
	}
}
