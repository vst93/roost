package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"testing"
)

func TestOpeningShowsTheEndAndReturningResumes(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.CrowdHistory(80)
	})
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k, other := twoSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := a.local.Update(k, func(st *store.SessionLocal) {
		st.ScrollID = "s1e-crowd1"
		st.Follow = false
	}); err != nil {
		t.Fatal(err)
	}
	a.open(k)
	waitLoad(t, a)
	tt.Frame()
	tt.Frame()
	if !a.list.AtEnd() {
		first, last := a.list.Visible()
		t.Fatalf("opening landed at rows %d..%d of %d, not the end", first, last, len(a.transcript.Get()))
	}
	tt.Scroll(ui.Point{X: 700, Y: 300}, 0, -2000)
	tt.Frame()
	tt.Frame()
	reading, _ := a.list.Visible()
	if a.list.AtEnd() {
		t.Fatal("the scroll up did not move away from the end")
	}
	a.open(other)
	waitLoad(t, a)
	tt.Frame()
	a.open(k)
	waitLoad(t, a)
	tt.Frame()
	tt.Frame()
	if a.list.AtEnd() {
		t.Fatal("returning to the conversation landed at its end, losing the reading position")
	}
	back, _ := a.list.Visible()
	if back > reading+8 || back+8 < reading {
		t.Errorf("returning landed at row %d, the reading was at row %d", back, reading)
	}
}

func TestReturningToAnUnreadEndStillShowsTheEnd(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.CrowdHistory(40)
	})
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k, other := twoSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.open(k)
	waitLoad(t, a)
	tt.Frame()
	tt.Frame()
	a.open(other)
	waitLoad(t, a)
	tt.Frame()
	a.open(k)
	waitLoad(t, a)
	tt.Frame()
	tt.Frame()
	if !a.list.AtEnd() {
		first, last := a.list.Visible()
		t.Errorf("returning to an unread conversation landed at rows %d..%d, not the end", first, last)
	}
}

func twoSessions(t *testing.T, a *App) (first, second core.SessionKey) {
	t.Helper()
	var seen []core. // Opening a conversation and returning to one are two different acts, and they
		// land in two different places.
		//
		// Opening shows the end: "open that conversation" means "show me what it says
		// now", and a conversation that opened on its first message with the rest below
		// the fold also showed a jump-to-latest control over a transcript nobody had
		// scrolled.
		//
		// Returning resumes: a person who read half of a long answer and glanced at
		// another conversation did not ask to lose their place in it.
		//
		// The trail is what tells them apart — a conversation it has not shown yet is
		// being opened, one it has is being returned to — and it is asked before the
		// conversation is recorded on it, or every open would look like a return.
		// A stored position from an earlier run of the window, which opening must
		// not honour: this window has not shown the conversation yet.
		// Opening it for the first time lands on the newest message.
		// Read part of it, then glance at another conversation.
		// Coming back resumes where the reading was.
		// A conversation that was never left at a position — the ordinary case, where a
		// person reads to the end and moves on — comes back at the end too, because that
		// is where they were.
		// twoSessions finds two different conversations in the sidebar, whatever groups
		// the fixture sorts them into.
		// A person who scrolled to the end and then switched away comes back to the end,
		// not to the row that was at the top of the screen when they left.
		//
		// The saved position used to be a row, and a row is pinned to the top of the
		// viewport when it is restored. For someone reading at the end that moved the
		// whole conversation: the last message was on screen, and coming back showed the
		// same message at the top with the scrollback of it below.
		// Leaving right after the wheel landed: the layout has not run since.
		SessionKey
	for _, g := range a.groups() {
		for _, row := range g.Rows {
			k := row.Session.Key()
			if len(seen) == 0 || seen[0] != k {
				seen = append(seen, k)
			}
			if len(seen) == 2 {
				return seen[0], seen[1]
			}
		}
	}
	t.Fatalf("the fixture listed %d conversations, want two", len(seen))
	return core.SessionKey{}, core.SessionKey{}
}

func TestScrollingToTheEndAndBackStaysAtTheEnd(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.CrowdHistory(80)
	})
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k, other := twoSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.open(k)
	waitLoad(t, a)
	tt.Frame()
	tt.Frame()
	for i := 0; i < 30; i++ {
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 3000)
	}
	tt.Frame()
	tt.Frame()
	if !a.list.AtEnd() {
		t.Fatal("the wheel did not reach the end")
	}
	a.open(other)
	waitLoad(t, a)
	tt.Frame()
	if st := a.local.Get(k); !st.Follow || st.ScrollID != "" {
		t.Errorf("leaving at the end stored follow=%v row=%q, want follow and no row", st.Follow, st.ScrollID)
	}
	a.open(k)
	waitLoad(t, a)
	tt.Frame()
	tt.Frame()
	if !a.list.AtEnd() {
		first, last := a.list.Visible()
		t.Errorf("returning to a conversation left at its end showed rows %d..%d, not the end", first, last)
	}
}
