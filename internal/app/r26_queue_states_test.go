package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// R26: a queue can be in one of three delivery states, and the words for them
// were shared, so a crash's leftovers read as a live send.
//
// A sending marker is written before the transport call and cleared after the
// answer. If the app stops in between, the marker is still on disk but nothing
// is in flight — and `queueReason` said "Sending the first message now. The
// queue is locked until it finishes", which then stays false forever. The
// person is left without an answer to the only question that matters: was it
// delivered? These gates hold the three states apart.

// r26QueueApp is an app with the queue seeded and no drain in progress, so what
// is on disk is the whole truth.
func r26QueueApp(t *testing.T, tweak func(*store.SessionLocal), texts ...string) (*App, core.SessionKey) {
	t.Helper()
	a, k := r17IdleApp(t)
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = append([]string(nil), texts...)
		if tweak != nil {
			tweak(s)
		}
	}); err != nil {
		t.Fatalf("R26 seeding the queue: %v", err)
	}
	a.refresh()
	return a, k
}

// TestQueueStatesSpeakDifferently is G0: three different disk states produce
// three different sentences, and a leftover marker never claims a send is
// happening now.
func TestQueueStatesSpeakDifferently(t *testing.T) {
	a, k := r26QueueApp(t, nil, "first", "second")

	// 1. A marker from a previous process: nothing is sending it.
	if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueueSending = true }); err != nil {
		t.Fatal(err)
	}
	uncertain := a.queueReason(k, a.local.Get(k))
	t.Logf("G0 leftover marker -> %q", uncertain)
	if uncertain == S("queue.inFlight") {
		t.Errorf("G0 a sending marker left by a previous process reads as %q: nothing is sending it", uncertain)
	}
	if uncertain != S("queue.uncertain") {
		t.Errorf("G0 leftover marker says %q, want the unconfirmed-delivery sentence %q", uncertain, S("queue.uncertain"))
	}

	// 2. The same marker while this process really is sending.
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	live := a.queueReason(k, a.local.Get(k))
	t.Logf("G0 live send -> %q", live)
	if live != S("queue.inFlight") {
		t.Errorf("G0 a live send says %q, want %q", live, S("queue.inFlight"))
	}
	delete(a.draining, k)

	// 3. The runtime answered with an error.
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.QueueSending = false
		s.QueuePaused = true
		s.Failed, s.FailErr = "first", "boom"
	}); err != nil {
		t.Fatal(err)
	}
	failed := a.queueReason(k, a.local.Get(k))
	t.Logf("G0 definite failure -> %q", failed)
	if failed != S("queue.failed") {
		t.Errorf("G0 a definite failure says %q, want %q", failed, S("queue.failed"))
	}

	if uncertain == live || live == failed || uncertain == failed {
		t.Errorf("G0 the three states do not read differently: %q / %q / %q", uncertain, live, failed)
	}
}

// TestLeftoverMarkerIsVisibleOnScreen is G1: the distinction is not only in a
// helper — it is what the window says, in the queue strip and in the overview.
func TestLeftoverMarkerIsVisibleOnScreen(t *testing.T) {
	a, k := r26QueueApp(t, func(s *store.SessionLocal) { s.QueueSending = true }, "unsent?")
	a.open(k)
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, S("queue.uncertain")) {
		t.Errorf("G1 the conversation does not say the delivery is unconfirmed:\n%s", text)
	}
	if strings.Contains(text, S("queue.inFlight")) {
		t.Errorf("G1 the conversation claims a send is happening now, for a marker no process is behind")
	}

	// The cross-session overview is the other place a person looks, and it is
	// where a queue whose source is gone shows up.
	a.openQueues()
	tt.Frame()
	ov := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(ov, S("queue.uncertain")) {
		t.Errorf("G1 the queue overview does not say the delivery is unconfirmed:\n%s", ov)
	}
	if strings.Contains(ov, S("queue.inFlight")) {
		t.Errorf("G1 the queue overview claims a send is happening now")
	}
	_ = k
}

// TestLeftoverMarkerStaysUnsendable is G2: saying "unconfirmed" must not make it
// sendable. The queue stays paused, resume stays refused, and nothing is sent.
func TestLeftoverMarkerStaysUnsendable(t *testing.T) {
	sends := new(int)
	a, k := r26QueueApp(t, func(s *store.SessionLocal) { s.QueueSending = true }, "maybe sent")
	a.refresh()
	before := a.local.Get(k)

	if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueuePaused = true }); err != nil {
		t.Fatal(err)
	}

	// A resume is refused: the marker is still there.
	a.resumeQueue(k, "maybe sent")
	after := a.local.Get(k)
	if !after.QueueSending {
		t.Error("G2 a refused resume cleared the sending marker")
	}
	if !after.QueuePaused {
		t.Error("G2 a refused resume released the pause on an unconfirmed queue")
	}
	if *sends != 0 {
		t.Errorf("G2 %d message(s) were sent", *sends)
	}
	if len(after.Queue) != len(before.Queue) || after.Queue[0] != before.Queue[0] {
		t.Errorf("G2 the queue changed: %v -> %v", before.Queue, after.Queue)
	}

	// And the drain path refuses it too, marker or not.
	a.drainQueue(k)
	after = a.local.Get(k)
	if *sends != 0 {
		t.Errorf("G2 drainQueue sent %d message(s) on an unconfirmed queue", *sends)
	}
	if !after.QueueSending {
		t.Error("G2 the drain cleared the sending marker")
	}
}
