package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The phone's conversation header keeps one quiet line: no colored status dot
// takes a slot beside the title, and a long slash-separated title is shortened
// to its identifying tail instead of running across the bar.
func TestPhoneHeaderDropsStatusDotAndShortensLongTitles(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	full := "workspace/feature/very-long-branch-name-for-phone"
	if s, ok := a.client.Session(k); ok {
		s.Title = full
		a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, SessionInfo: &s})
	} else {
		t.Fatal("no session to retitle")
	}
	a.refresh()
	for _, width := range []float32{320, 390} {
		tt := ui.NewTester(a.View, width, 844)
		tt.Frame()
		want := view.HeaderTitle(full, phoneHeaderTitleMax)
		if want == full || strings.Contains(want, "workspace/") {
			t.Fatalf("phone header did not shorten the long title: %q", want)
		}
		title, ok := tt.AccessNamed(want)
		if !ok {
			t.Fatalf("%g: shortened title %q missing: %v", width, want, tt.Texts())
		}
		if capW := phoneHeaderTitleWidthFor(width); title.Bounds.W > capW+0.5 {
			t.Errorf("%g: title renders %g wide, beyond its cap %g", width, title.Bounds.W, capW)
		}
		if title.Bounds.X < 0 || title.Bounds.X+title.Bounds.W > width+0.5 {
			t.Errorf("%g: title %+v leaves the window", width, title.Bounds)
		}
		if sw, ok := tt.AccessByRole(ui.RoleRadio, S("tab.chat")); ok && title.Bounds.X+title.Bounds.W > sw.Bounds.X+0.5 {
			t.Errorf("%g: title %+v overlaps the chat switch at x=%g", width, title.Bounds, sw.Bounds.X)
		}
		if more, ok := tt.AccessNamed(S("header.more")); ok && title.Bounds.X+title.Bounds.W > more.Bounds.X+0.5 {
			t.Errorf("%g: title %+v overlaps the window overflow at x=%g", width, title.Bounds, more.Bounds.X)
		}
	}
}

// The old header drew a colored dot with the session's status as its label.
// The phone conversation header no longer carries one.
func TestPhoneHeaderHasNoColoredStatusMark(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "demo", ID: "s1"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, n := range tt.AccessAll() {
		if n.Bounds.Y < 70 && (n.Name == S("status.blocked") || n.Name == S("status.working") || n.Name == S("status.done") || n.Name == S("conn.offline")) {
			t.Errorf("phone conversation header still carries a status mark %q at %+v", n.Name, n.Bounds)
		}
	}
}
