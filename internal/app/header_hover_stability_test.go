package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// assertHoverSettles checks that a header action keeps its hover tint across
// revisions: the header follows the state it shows instead of being remade on
// every poll or stream update.
func assertHoverSettles(t *testing.T, a *App, tt *ui.Tester, label string) bool {
	t.Helper()
	b, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		return false
	}
	px, cy := int(b.Bounds.X+4), int(b.Bounds.Y+b.Bounds.H/2)
	tt.MoveTo(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	settled := tt.Image().RGBAAt(px, cy)
	for i := 0; i < 3; i++ {
		a.bump()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if got := tt.Image().RGBAAt(px, cy); got != settled {
			t.Fatalf("%s hover flickered on revision %d: settled=%v got=%v", label, i, settled, got)
		}
	}
	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	return true
}

func TestHeaderActionsHoverSurvivesRevisions(t *testing.T) {
	t.Run("chat", func(t *testing.T) {
		a := newTest(t)
		waitSessions(t, a)
		a.open(a.groups()[0].Rows[0].Session.Key())
		waitLoad(t, a)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		seen := 0
		for _, label := range []string{S("header.search"), S("header.unfoldAll"), S("header.readingStandard"), S("header.new")} {
			if assertHoverSettles(t, a, tt, label) {
				seen++
			}
		}
		if seen == 0 {
			t.Fatalf("no header action found: %v", tt.Texts())
		}
	})

	t.Run("terminal", func(t *testing.T) {
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		t.Cleanup(a.closeTerminal)
		_ = attachKeyboardFixture(t, a)
		a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
		waitTerminal(t, a)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		seen := 0
		for _, label := range []string{S("terminal.focus"), S("terminal.copy")} {
			if assertHoverSettles(t, a, tt, label) {
				seen++
			}
		}
		if seen == 0 {
			t.Fatalf("no terminal header action found: %v", tt.Texts())
		}
	})
}
