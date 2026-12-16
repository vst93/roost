package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// A terminal-only pane is not writable as a conversation, but it is not
// read-only either: its row says it is a terminal, not that it is locked.
func TestTerminalPaneShowsATerminalMarkNotALock(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	attachWorkspaceFixture(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click("herdr"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, n := range tt.AccessAll() {
		if n.Name == S("settings.readonly") {
			t.Fatalf("a terminal-only pane drew the read-only lock: %+v", n)
		}
	}
}
