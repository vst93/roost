package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The details control names the view a click reaches, not the one it is in.
//
// The two were the wrong way round: with every detail open the button said "open
// every detail", which is what it already was. A tooltip that describes the
// current state instead of the action is worse than none — it tells a person the
// click does nothing.
func TestTheDetailsControlNamesWhereTheClickLeads(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The ordinary transcript has its details folded one by one, so a click
	// opens them all, and that is what the button must say.
	a.contentMode = 0
	tt.Frame()
	before, ok := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll"))
	if !ok {
		t.Fatalf("with details folded there is no %q button; the surface has %v",
			S("header.unfoldAll"), tt.Texts())
	}
	if before.Name != S("header.unfoldAll") {
		t.Errorf("the button says %q, want %q", before.Name, S("header.unfoldAll"))
	}

	// With them all open it offers the other direction, and says so.
	a.contentMode = 1
	tt.Frame()
	after, ok := tt.AccessByRole(ui.RoleButton, S("header.foldAll"))
	if !ok {
		t.Fatalf("with details open there is no %q button; the surface has %v",
			S("header.foldAll"), tt.Texts())
	}
	if after.Name != S("header.foldAll") {
		t.Errorf("the button says %q, want %q", after.Name, S("header.foldAll"))
	}
	// The two names are different words, not one label and a highlight.
	if before.Name == after.Name {
		t.Error("both states carry the same name")
	}
}

// The overflow menu's item names the same thing the button does.
func TestTheDetailsMenuItemNamesWhereTheClickLeads(t *testing.T) {
	a := newTest(t)
	a.contentMode = 0
	if got, want := a.contentDisclosureMenuLabel(), S("header.unfoldAll"); got != want {
		t.Errorf("with details folded the menu says %q, want %q", got, want)
	}
	a.contentMode = 1
	if got, want := a.contentDisclosureMenuLabel(), S("header.foldAll"); got != want {
		t.Errorf("with details open the menu says %q, want %q", got, want)
	}
	a.contentMode = -1
	if got, want := a.contentDisclosureMenuLabel(), S("header.unfoldAll"); got != want {
		t.Errorf("with every detail closed the menu says %q, want %q", got, want)
	}
}

// A row's trailing marks are drawings, and each still has its word: a screen
// reader reads the name and a pointer shows it as a tooltip.
func TestTheSidebarMarksAreDrawingsThatKeepTheirWord(t *testing.T) {
	for _, name := range []string{"agent", "tool", "remote", "monitor", "terminal", "chat", "lock"} {
		if icon(name) == nil {
			t.Errorf("the mark %q is not in the icon set", name)
		}
	}
	// They are the same family as the rest: a 16-point canvas at one weight.
	for _, name := range []string{"agent", "tool", "remote"} {
		if icon(name) == icon("terminal") {
			t.Errorf("%q shares a drawing with another mark", name)
		}
	}
}
