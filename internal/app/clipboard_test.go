package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// With one module left visible the switch has nothing to switch between, so
// the header shows only the brand: a one-option segmented control is a dead
// control, and the workspace row below is where the actions live.
func TestSidebarHidesInventorySwitchWithOneVisibleModule(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.setSettings(func(s *store.Settings) {
		s.InventoryHidden = []string{"herdr", "history"}
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find("roost"); !ok {
		t.Fatal("brand missing with one module visible")
	}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleRadio && n.Bounds.W > 0 {
			t.Fatalf("single-module sidebar still draws an inventory radio %q", n.Name)
		}
	}
	// The workspace row still carries search and filters.
	if _, ok := tt.Find(S("header.search")); !ok {
		t.Fatal("search field missing with one module visible")
	}
	if _, ok := tt.Find(S("sidebar.filtersLabel")); !ok {
		t.Fatal("filter button missing with one module visible")
	}
	// Showing a second module brings the switch back.
	a.setSettings(func(s *store.Settings) {
		s.InventoryHidden = []string{"history"}
	})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, "Hermes"); !ok {
		t.Fatal("inventory switch did not return when a second module became visible")
	}
}

func TestOSC52ScannerStripsOnlyClipboardWrites(t *testing.T) {
	var s osc52Scanner
	clean, copies := s.Feed([]byte("before \x1b]52;c;aGVsbG8=\x07 after"))
	if string(clean) != "before  after" || len(copies) != 1 || copies[0] != "hello" {
		t.Fatalf("clean=%q copies=%v", clean, copies)
	}
	// Another OSC (a window title) passes through unchanged.
	title := "\x1b]0;title\x07"
	clean, copies = s.Feed([]byte(title))
	if string(clean) != title || len(copies) != 0 {
		t.Fatalf("title clean=%q copies=%v", clean, copies)
	}
	// A write split across frames is held until its terminator arrives.
	clean, copies = s.Feed([]byte("x\x1b]52;c;aGVs"))
	if string(clean) != "x" || len(copies) != 0 {
		t.Fatalf("split clean=%q copies=%v", clean, copies)
	}
	clean, copies = s.Feed([]byte("bG8=\x1b\\y"))
	if string(clean) != "y" || len(copies) != 1 || copies[0] != "hello" {
		t.Fatalf("split end clean=%q copies=%v", clean, copies)
	}
	// Empty and invalid payloads are not copies and pass through.
	clean, copies = s.Feed([]byte("\x1b]52;c;\x07"))
	if string(clean) != "\x1b]52;c;\x07" || len(copies) != 0 {
		t.Fatalf("empty write clean=%q copies=%v", clean, copies)
	}
	clean, copies = s.Feed([]byte("\x1b]52;c;not base64!\x07"))
	if string(clean) != "\x1b]52;c;not base64!\x07" || len(copies) != 0 {
		t.Fatalf("invalid write clean=%q copies=%v", clean, copies)
	}
}
