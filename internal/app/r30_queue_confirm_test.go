package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// R30: a confirmation is a statement about one message, and it was stored as a
// bare boolean on the window.
//
// "I checked — resume" / "I checked — retry" is the one place roost takes a
// person's word for something it cannot verify: whether a request already
// arrived. Opening it on one queue and then switching sessions carried the open
// confirmation to the next queue, where the same button read "I checked" about a
// message nobody had looked at. The boolean made that possible; binding it to
// the session and the head text makes the stale confirmation unrepresentable.

// r30TwoQueues is an app with two paused queues over a connected source, so the
// resume and retry controls are live (a queue whose source is offline greys them
// out, which is a different gate).
func r30TwoQueues(t *testing.T) (*App, core.SessionKey, core.SessionKey) {
	t.Helper()
	a, kA := r17IdleApp(t)
	g := a.groups()
	kB := g[2].Rows[0].Session.Key()
	if kB == kA {
		kB = g[1].Rows[0].Session.Key()
	}
	for _, k := range []core.SessionKey{kA, kB} {
		name := string(k.Source) + "/" + k.ID
		if err := a.local.Update(k, func(s *store.SessionLocal) {
			s.Queue = []string{name + "-ONE", name + "-TWO"}
			s.QueuePaused = true
		}); err != nil {
			t.Fatal(err)
		}
	}
	a.open(kA)
	waitLoad(t, a)
	return a, kA, kB
}

// TestConfirmationDoesNotFollowTheSession is G0: a resume confirmation opened on
// A is not shown on B, and B's queue is untouched by it.
func TestConfirmationDoesNotFollowTheSession(t *testing.T) {
	a, kA, kB := r30TwoQueues(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("queue.resume")); err != nil {
		t.Fatalf("G0 opening the resume confirmation on A: %v", err)
	}
	tt.Frame()
	if !a.queueConfirm.open(kA, string(kA.Source)+"/"+kA.ID+"-ONE") {
		t.Fatalf("G0 the confirmation was not recorded for A's head: %+v", a.queueConfirm)
	}
	if _, ok := tt.Find(S("queue.confirmResume")); !ok {
		t.Fatalf("G0 A does not show its own confirmation")
	}

	// Switch to B, which never had a confirmation.
	a.selected = kB
	a.refresh()
	tt.Frame()
	if a.queueConfirm.open(kB, string(kB.Source)+"/"+kB.ID+"-ONE") {
		t.Fatalf("G0 the stale confirmation now claims B's head")
	}
	if _, ok := tt.Find(S("queue.confirmResume")); ok {
		t.Errorf("G0 B shows \"I checked — resume\" for a message nobody looked at:\n%v", tt.Texts())
	}
	if _, ok := tt.Find(S("queue.resume")); !ok {
		t.Errorf("G0 B has a paused queue but no way to open its own confirmation")
	}

	// And B's queue was never released by the stale flag.
	if !a.local.Get(kB).QueuePaused {
		t.Error("G0 B's queue was resumed by a confirmation opened on A")
	}
	if !a.local.Get(kA).QueuePaused {
		t.Error("G0 A's queue was resumed without its own confirmation")
	}
}

// TestConfirmationFollowsItsHead is G1: if the head changes while the
// confirmation is open, the confirmation no longer applies — the button returns
// instead of offering to act on a different message.
func TestConfirmationFollowsItsHead(t *testing.T) {
	a, k, _ := r30TwoQueues(t)
	a.queueConfirm = queueConfirmState{kind: confirmResume, key: k, head: string(k.Source) + "/" + k.ID + "-ONE"}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find(S("queue.confirmResume")); !ok {
		t.Fatalf("G1 the confirmation is not shown for the head it was opened on")
	}

	// The head is taken back (or removed) while the confirmation is open.
	if err := a.local.Update(k, func(s *store.SessionLocal) { s.Queue = s.Queue[1:] }); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	tt.Frame()
	if _, ok := tt.Find(S("queue.confirmResume")); ok {
		t.Errorf("G1 the confirmation still offers to resume a message that is no longer the head:\n%v", tt.Texts())
	}
	if a.queueConfirm.open(k, string(k.Source)+"/"+k.ID+"-TWO") {
		t.Errorf("G1 the stale confirmation now claims the new head")
	}
}

// TestRetryConfirmationIsSeparate is G2: the two confirmations are not
// interchangeable — a resume confirmation cannot confirm a retry, and the retry
// warning is what a failed head shows.
func TestRetryConfirmationIsSeparate(t *testing.T) {
	a, k, _ := r30TwoQueues(t)
	// Make A's head failed so the retry action is the one on offer.
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Failed, s.FailErr = s.Queue[0], "the runtime refused the write"
	}); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// A resume confirmation that still matches the head is drawn as the resume
	// one, and its button never becomes the retry confirmation: the two actions
	// have different consequences and must not share a control.
	head := string(k.Source) + "/" + k.ID + "-ONE"
	a.queueConfirm = queueConfirmState{kind: confirmResume, key: k, head: head}
	tt.Frame()
	if _, ok := tt.Find(S("queue.confirmRetry")); ok {
		t.Errorf("G2 a resume confirmation was drawn as the retry confirmation")
	}
	if _, ok := tt.Find(S("queue.confirmResume")); !ok {
		t.Errorf("G2 the open resume confirmation is not shown for its own head")
	}
	if _, ok := tt.Find(S("queue.retry")); ok {
		t.Errorf("G2 a retry action appeared while a confirmation of another kind is open")
	}

	// Clear it, then open the retry confirmation: it records the retry kind,
	// bound to the same session and head.
	a.queueConfirm = queueConfirmState{}
	tt.Frame()
	if _, ok := tt.Find(S("queue.retry")); !ok {
		t.Fatalf("G2 the failed head has no retry action")
	}
	if err := tt.Click(S("queue.retry")); err != nil {
		t.Fatalf("G2 opening the retry confirmation: %v", err)
	}
	tt.Frame()
	if a.queueConfirm.kind != confirmRetry || a.queueConfirm.key != k || a.queueConfirm.head != head {
		t.Fatalf("G2 retry recorded %+v, want the retry kind bound to %s", a.queueConfirm, head)
	}
	if _, ok := tt.Find(S("queue.confirmResume")); ok {
		t.Errorf("G2 the retry confirmation is drawn as the resume one")
	}
	if _, ok := tt.Find(S("queue.confirmRetry")); !ok {
		t.Errorf("G2 the retry confirmation is not on screen")
	}
}
