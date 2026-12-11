package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The terminal page carries the copy-on-select switch, on by default, and it
// writes the setting the terminal reads.
//
// The switch existed before this test; what did not exist was a copy that said
// anything, so a person could turn it on and still not know a drag had copied.
// The two are checked together because they are one feature.
func TestTheTerminalPageOffersCopyOnSelect(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsTerminalPage)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := S("settings.terminalCopyOnSelect")
	sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("the terminal page has no %q switch; it has %v", label, tt.Texts())
	}
	if !a.settings.Get().TerminalCopyOnSelect {
		t.Fatal("copy on select is off in a fresh install; it defaults on")
	}
	if got := sw.Description; got != "" && got == S("history.notInstalled") {
		t.Errorf("the switch is disabled: %q", got)
	}

	// The switch itself is what toggles, not its label: clicking the row's
	// words is not a click on the control.
	tap := func() {
		t.Helper()
		sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
		if !ok {
			t.Fatalf("%q left the page", label)
		}
		tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
		tt.Frame()
	}
	if !sw.Checked {
		t.Error("the switch draws itself as off while the setting is on")
	}
	tap()
	if a.settings.Get().TerminalCopyOnSelect {
		t.Fatal("tapping the switch did not turn copy on select off")
	}
	tap()
	if !a.settings.Get().TerminalCopyOnSelect {
		t.Fatal("tapping the switch did not turn copy on select back on")
	}
}
