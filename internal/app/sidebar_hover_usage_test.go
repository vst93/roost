package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A Hermes usage push updates the session's token counters and route while the
// sidebar row shows none of them. The list compares its items by value, so a
// row whose session still carried those readings was remade on every push and
// the hover under the pointer blinked.
func TestSidebarRowHoverSurvivesLiveUsageUpdates(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	var key core.SessionKey
	var title string
	for _, it := range a.sidebarFeed.Peek() {
		if it.row.Session.ID != "" {
			key, title = it.row.Session.Key(), it.row.Title
			break
		}
	}
	row, ok := tt.Find(title)
	if !ok {
		t.Fatalf("row %q missing: %v", title, tt.Texts())
	}
	pt := ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2}
	tt.MoveTo(pt)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	settled := tt.Image().RGBAAt(int(pt.X), int(pt.Y))
	for i := 0; i < 3; i++ {
		if s, ok := a.client.Session(key); ok {
			s.ContextUsage = &core.ContextUsage{Used: int64(1000 + i), Size: 200000}
			s.TokenUsage = &core.TokenUsage{Input: int64(i + 1)}
			a.client.Apply(core.Notice{Source: key.Source, Session: key.ID, SessionInfo: &s})
		}
		a.bump()
		tt.Frame()
		if got := tt.Image().RGBAAt(int(pt.X), int(pt.Y)); got != settled {
			t.Fatalf("sidebar hover lost on usage update %d: settled=%v got=%v", i, settled, got)
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}
}
