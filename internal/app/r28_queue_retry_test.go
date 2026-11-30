package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// R28: the failed state promised an action that did not exist.
//
// The copy said "Retry sends this message again", but the only buttons on a
// failed queue were "Take it back" and a disabled "Resume…", and resume refuses
// on purpose while a failure is recorded (it refuses on any marker: a failed
// request may already have arrived). So a person was told there was a retry and
// given none; the only route was to take the message back and paste it in.
//
// This round gives that sentence a control: one explicit, confirmed resend of
// the failed head, through the same marker-first path as any other send, with
// the messages behind it still paused.

// TestRetrySendsTheHeadOnceAndKeepsTheRestPaused is G1: the retry actually
// sends the failed head, exactly once, and does not release the queue behind it.
func TestRetrySendsTheHeadOnceAndKeepsTheRestPaused(t *testing.T) {
	sends := new(int)
	a, k := r28FailedQueue(t, sends)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The confirmation is required, as it is for resume: a failed request may
	// already have arrived.
	if err := tt.Click(S("queue.retry")); err != nil {
		t.Fatalf("G1 clicking retry: %v", err)
	}
	tt.Frame()
	if *sends != 0 {
		t.Fatalf("G1 %d send(s) happened before the confirmation", *sends)
	}
	if _, ok := tt.Find(S("queue.confirmRetry")); !ok {
		t.Fatalf("G1 the confirmation step is missing:\n%v", tt.Texts())
	}
	// Cancel first: nothing may be sent or cleared by opening and dismissing it.
	if err := tt.Click(S("settings.cancel")); err != nil {
		t.Fatalf("G1 cancelling: %v", err)
	}
	tt.Frame()
	if *sends != 0 || a.local.Get(k).Failed == "" {
		t.Fatalf("G1 cancelling the retry changed something: sends=%d failed=%q", *sends, a.local.Get(k).Failed)
	}

	// Now confirm.
	if err := tt.Click(S("queue.retry")); err != nil {
		t.Fatalf("G1 clicking retry again: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("queue.confirmRetry")); err != nil {
		t.Fatalf("G1 confirming: %v", err)
	}
	r28Wait(t, func() bool { return *sends > 0 && len(a.local.Get(k).Queue) == 1 })
	st := a.local.Get(k)
	t.Logf("G1 after retry: queue=%v failed=%q paused=%t sends=%d", st.Queue, st.Failed, st.QueuePaused, *sends)
	if *sends != 1 {
		t.Errorf("G1 the retry sent %d message(s), want exactly 1", *sends)
	}
	if len(st.Queue) != 1 || st.Queue[0] != "TAIL" {
		t.Errorf("G1 the queue after retry is %v, want [TAIL]: only the head may be sent", st.Queue)
	}
	if !st.QueuePaused {
		t.Error("G1 the retry released the queue behind the message it resent")
	}
	if st.Failed != "" || st.FailErr != "" {
		t.Errorf("G1 the failure record survived a successful retry: %q / %q", st.Failed, st.FailErr)
	}
}

// TestRetryRefusesWhenTheQueueIsNotReady is G2: while the session cannot take a
// message, the retry is refused and changes nothing. The blocked session in the
// demo fixture has a pending approval, which is exactly "not ready".
func TestRetryRefusesWhenTheQueueIsNotReady(t *testing.T) {
	sends := new(int)
	a := r16AppWithSends(t, sends)
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key() // Needs you: blocked, with an ask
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
	if a.queueReady(k) {
		t.Fatalf("G2 the fixture's blocked session reports ready, so this gate tests nothing")
	}
	before := a.local.Get(k)
	r28Retry(a, k, before.Queue[0])
	if *sends != 0 {
		t.Errorf("G2 a retry was sent to a session that cannot take a message")
	}
	after := a.local.Get(k)
	if after.Queue[0] != before.Queue[0] || after.Failed != before.Failed || !after.QueuePaused {
		t.Errorf("G2 the refused retry changed the queue: %+v -> %+v", before, after)
	}
}

// r28Wait polls until cond holds, or fails the test: the send happens on its own
// goroutine and its result is persisted before the callback runs.
func r28Wait(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("R28 the send never completed")
}

// r28Retry is the call the product makes, in one place so the gates below can
// be run against a tree that does not have it yet (a build-tagged shim is not
// worth it: this project has no such convention).
func r28Retry(a *App, k core.SessionKey, head string) { a.retryFailedHead(k, head) }
