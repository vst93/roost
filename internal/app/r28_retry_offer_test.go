package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// R28: the failed state promised an action that did not exist.
//
// The copy said "Retry sends this message again", but the only controls on a
// failed queue were "Take it back" and a disabled "Resume…", and resume refuses
// on purpose while a failure is recorded (a failed request may already have
// arrived). So a person was told there was a retry and given none; the only
// route was to take the message back and paste it in.

// r28FailedQueue is an idle session with a failed head and one message behind
// it — the shape a failed send leaves on disk.
func r28FailedQueue(t *testing.T, sends *int) (*App, core.SessionKey) {
	t.Helper()
	a := r16AppWithSends(t, sends)
	waitSessions(t, a)
	g := a.groups()
	k := g[2].Rows[len(g[2].Rows)-1].Session.Key() // Recent: the fixture's idle session
	a.open(k)
	waitLoad(t, a)
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = []string{"HEAD", "TAIL"}
		s.Failed, s.FailErr = "HEAD", "the runtime refused the write"
		s.QueuePaused = true
	}); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	return a, k
}

// TestFailedQueueOffersRetry is G0: the failed state has the control its own
// sentence describes, and the unworkable resume is not offered beside it.
func TestFailedQueueOffersRetry(t *testing.T) {
	a, _ := r28FailedQueue(t, new(int))
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	r, ok := tt.Find(S("queue.retry"))
	if !ok {
		t.Fatalf("G0 the failed queue offers no %q button, but its own copy promises one:\n%v", S("queue.retry"), tt.Texts())
	}
	t.Logf("G0 retry button at %+v", r)
	if _, ok := tt.Find(S("queue.resume")); ok {
		t.Errorf("G0 the failed queue also offers Resume…, which cannot work while a failure is recorded")
	}
}
