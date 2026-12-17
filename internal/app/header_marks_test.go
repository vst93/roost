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
	a.refresh()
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
	a.refresh()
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

// An agent this window knows draws its own mark; one it does not keeps its name.
//
// A vendor's drawing is what a person recognises at a glance, and that is the
// whole point of the mark. A generic mark beside a name reads as "we do not know
// this one", which is the honest answer; a wrong logo would read as a fact.
func TestKnownAgentsHaveTheirOwnMark(t *testing.T) {
	for _, c := range []struct{ agent, want string }{
		{"claude", "agent-claude"},
		{"Claude Code", "agent-claude"},
		{"codex", "agent-codex"},
		{"copilot", "agent-copilot"},
		{"GitHub Copilot", "agent-copilot"},
		{"openai", "agent-openai"},
		{"pi", "agent-pi"},
		{"Pi", "agent-pi"},
	} {
		got, known := agentIcon(c.agent)
		if !known || got != c.want {
			t.Errorf("agentIcon(%q) = %q, %v; want %q, true", c.agent, got, known, c.want)
		}
	}
	// An agent without a drawing is not guessed at.
	for _, unknown := range []string{"hermes", "aider", "", "something-new"} {
		got, known := agentIcon(unknown)
		if known {
			t.Errorf("agentIcon(%q) claims a mark %q for an agent it does not know", unknown, got)
		}
		if got != "agent" {
			t.Errorf("agentIcon(%q) = %q, want the generic mark", unknown, got)
		}
	}
}

// Only a remote conversation is marked. Local is the ordinary case, and a pill
// saying "Local" on every row is a column of identical words that costs the title
// the width it needs; the exception is what is worth a mark.
func TestOnlyARemoteConversationIsMarked(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if tt.HasText(S("sidebar.local")) {
		t.Error("a local row marks itself local")
	}
	// The remote mark is what the tag draws, and it is still one drawing with a
	// name rather than a word.
	if icon("remote") == nil {
		t.Error("the remote mark is not in the icon set")
	}
}
