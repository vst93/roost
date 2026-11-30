package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// R29: a Hermes tool row is a stored row with its own number, so it has exactly
// the identity a bookmark needs — but every non-message row was refused, so the
// star never appeared on a tool call. The documented reason ("tool sub-rows have
// no stable ID") is true of the derived IDs ("4-r", "4-t0"), not of the row.
//
// This round opens the row and keeps the derived IDs closed, and puts the star
// inside the tool's one line so the folded shape does not change.

// r29ToolRow is a conversation whose transcript holds a tool row with a real
// numeric row ID (the demo fixture's own event IDs are not row numbers, so the
// IDs are replaced here the way the Hermes adapter numbers them).
func r29ToolRow(t *testing.T) (*App, core.Event) {
	t.Helper()
	a := newTest(t, func(w *fake.World) {})
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	for _, e := range a.transcript {
		if e.Kind == core.EventTool {
			return a, e
		}
	}
	t.Fatal("R29 the fixture has no tool row to bookmark")
	return nil, core.Event{}
}

// r29NumberIT rewrites one event's ID to a Hermes-style row number, both in the
// transcript and in the event the test holds.
func r29NumberIt(a *App, id string) core.Event {
	for i := range a.transcript {
		if a.transcript[i].ID == id {
			a.transcript[i].ID = "42"
			return a.transcript[i]
		}
	}
	return core.Event{}
}

// TestToolRowCanBeBookmarked is G0: a tool row with a real row ID gets a star,
// and the bookmark it makes is the row's number — not a line number or a label.
func TestToolRowCanBeBookmarked(t *testing.T) {
	a, tool := r29ToolRow(t)
	e := r29NumberIt(a, tool.ID)
	if e.ID != "42" {
		t.Fatalf("G0 the fixture's tool row was not found")
	}
	// The transcript follows its end by default; the tool row is history.
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(0, ui.Start)
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(0, ui.Start)
	k := a.selected
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := S("bookmarks.add")
	if err := tt.Click(s29Star(t, tt, label, e.ID)); err != nil {
		t.Fatalf("G0 clicking the tool row's star: %v", err)
	}
	if !a.localBookmarks().Has(k, "42") {
		t.Fatalf("G0 the tool row was not bookmarked; bookmarks=%v", a.localBookmarks().All())
	}
	t.Logf("G0 bookmarked tool row %q", view.EventHeading(e))
}

// s29Star finds the star button for one event ID and returns its accessible
// name, so the click goes to that row's star and not another row's.
func s29Star(t *testing.T, tt *ui.Tester, label, id string) string {
	t.Helper()
	want := fmt.Sprintf(label, id)
	if _, ok := tt.AccessByRole(ui.RoleButton, want); ok {
		return want
	}
	t.Fatalf("no star labelled %q for event %q; buttons: %v", want, id, s29Buttons(tt))
	return ""
}

func s29Buttons(tt *ui.Tester) []string {
	var out []string
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Bounds.W > 0 {
			out = append(out, info.Name)
		}
	}
	return out
}

// TestDerivedIDsStayUnbookmarkable is G1: the reason tool rows were refused —
// derived IDs — is still refused, so the change opens exactly one case.
func TestDerivedIDsStayUnbookmarkable(t *testing.T) {
	for _, tc := range []struct {
		id   string
		why  string
		kind core.EventKind
	}{
		{"42-r", "a reasoning row's derived ID", core.EventThinking},
		{"42-t0", "a tool sub-call's derived ID", core.EventTool},
		{"l42", "a line number", core.EventMessage},
		{"", "an empty ID", core.EventMessage},
		{"042", "a non-canonical number", core.EventMessage},
	} {
		if bookmarkable(core.KindHermes, core.Event{ID: tc.id, Kind: tc.kind}) {
			t.Errorf("G1 %s (%q) was accepted as a bookmark ID", tc.why, tc.id)
		}
	}
	for _, kind := range []core.SourceKind{core.KindHerdrTUI, core.KindHerdrCore, core.KindCodex, core.KindClaude} {
		if bookmarkable(kind, core.Event{ID: "42", Kind: core.EventTool}) {
			t.Errorf("G1 a %v tool row was accepted; only Hermes numbers its rows", kind)
		}
	}
}

// TestBookmarkedToolRowGoesBackToIt is G2: Go lands on the tool row itself.
func TestBookmarkedToolRowGoesBackToIt(t *testing.T) {
	a, tool := r29ToolRow(t)
	e := r29NumberIt(a, tool.ID)
	k := a.selected
	if err := a.localBookmarks().Set(store.Bookmark{Key: k, Event: "42", Excerpt: "tool row"}, true); err != nil {
		t.Fatal(err)
	}
	a.openBookmarks()
	if a.bookmarkPanel == nil {
		t.Fatal("G2 the bookmarks panel did not open")
	}
	a.goBookmark(a.bookmarkPanel, "42")
	if a.bookmarkID != "42" {
		t.Fatalf("G2 Go did not land on the tool row: bookmarkID=%q notice=%q", a.bookmarkID, a.bookmarkPanel.notice)
	}
	if i := bookmarkIndex(a.transcript, "42"); i < 0 || a.transcript[i].Kind != core.EventTool {
		t.Fatalf("G2 the located row is not the tool row")
	}
	_ = e
}
