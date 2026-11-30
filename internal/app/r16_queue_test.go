package app

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// R16: the queue's four states - paused, in flight, failed, queued - each say
// what they are, and resuming can neither drop nor duplicate an entry.

// countingSource counts the sends an adapter is asked to perform, without
// touching the shared fixture.
type countingSource struct {
	*fake.World
	sends *int
}

func (c countingSource) Send(ctx context.Context, req core.SendRequest) error {
	*c.sends++
	return c.World.Send(ctx, req)
}

func r16AppWithSends(t *testing.T, sends *int) *App {
	t.Helper()
	return newTestWith(t, func(src core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetSource(src.ID)
		return countingSource{World: w, sends: sends}, nil
	})
}

// r16QueueApp is a busy session with a queue and a send counter it can see.
func r16QueueApp(t *testing.T, texts ...string) (*App, core.SessionKey, *int) {
	t.Helper()
	sends := new(int)
	a := r16AppWithSends(t, sends)
	waitSessions(t, a)
	// The second row is the working session, so the queue is not ready: that is
	// the state a paused queue lives in.
	g := a.groups()
	a.open(g[1].Rows[0].Session.Key())
	deadline := 0
	for a.loading && deadline < 200 {
		ui.NewTester(a.View, 400, 300).Frame()
		deadline++
	}
	k := a.selected
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = append([]string(nil), texts...)
		s.QueuePaused = true
	}); err != nil {
		t.Fatal(err)
	}
	return a, k, sends
}

func r16Queue(t *testing.T, a *App, k core.SessionKey, path string) []string {
	t.Helper()
	disk := store.OpenLocal(filepath.Dir(a.local.Path()))
	if err := disk.Err(); err != nil {
		t.Fatalf("reopened local: %v", err)
	}
	_ = path
	return disk.Get(k).Queue
}

// G0: resuming keeps every entry, in order, on disk and in memory - and sends
// nothing.
func TestResumeKeepsEveryEntryAndSendsNothing(t *testing.T) {
	a, k, sends := r16QueueApp(t, "a", "b", "c")
	if n := len(a.local.Get(k).Queue); n != 3 {
		t.Fatalf("G0 fixture queue has %d entries, want 3", n)
	}
	// The paused state is on disk before the resume.
	if !store.OpenLocal(filepath.Dir(a.local.Path())).Get(k).QueuePaused {
		t.Error("G0 the paused state did not reach the file")
	}
	a.resumeQueue(k, "a")
	st := a.local.Get(k)
	if !reflect.DeepEqual(st.Queue, []string{"a", "b", "c"}) {
		t.Errorf("G0 memory queue after resume = %v, want [a b c]", st.Queue)
	}
	if !reflect.DeepEqual(r16Queue(t, a, k, ""), []string{"a", "b", "c"}) {
		t.Errorf("G0 disk queue after resume = %v, want [a b c]", r16Queue(t, a, k, ""))
	}
	if st.QueuePaused {
		t.Error("G0 the queue is still paused after resuming")
	}
	if store.OpenLocal(filepath.Dir(a.local.Path())).Get(k).QueuePaused {
		t.Error("G0 the pause is still on disk after resuming")
	}
	if st.QueueSending {
		t.Error("G0 resuming marked the head as sending")
	}
	if *sends != 0 {
		t.Errorf("G0 resuming sent %d messages, want 0", *sends)
	}
	t.Logf("G0 queue=%v paused=%t sending=%t sends=%d", st.Queue, st.QueuePaused, st.QueueSending, *sends)
}

// G1: an in-flight head cannot be resumed or retried, and no click changes it.
func TestInFlightBlocksAnotherDelivery(t *testing.T) {
	a, k, sends := r16QueueApp(t, "a", "b")
	// Paused *and* in flight. The marker alone is not "in flight" — a marker left
	// by a previous process means "uncertain" (see R26) — so the in-flight flag
	// itself is what this test has to set, exactly as startQueue does.
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.QueuePaused = true
		s.QueueSending = true
	}); err != nil {
		t.Fatal(err)
	}
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	before := a.local.Get(k)
	// The refusal is explained on screen, not only by a greyed button.
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), S("queue.inFlight")) {
		t.Errorf("G1 the in-flight queue does not say why it is locked: %v", tt.Texts())
	}
	// Resume and retry are both unavailable.
	if r, ok := tt.Find(S("queue.resume")); ok {
		t.Logf("G1 resume button present at %+v (must be disabled)", r)
	}
	// Any click at the strip's own controls must not touch the queue.
	for _, label := range []string{S("queue.resume"), S("queue.confirmResume"), S("queue.take")} {
		if _, ok := tt.Find(label); ok {
			_ = tt.Click(label)
			tt.Frame()
		}
	}
	a.resumeQueue(k, "a")
	after := a.local.Get(k)
	if !reflect.DeepEqual(after.Queue, before.Queue) {
		t.Errorf("G1 the queue changed while the head was in flight: %v -> %v", before.Queue, after.Queue)
	}
	if *sends != 0 {
		t.Errorf("G1 %d messages were sent while the head was in flight", *sends)
	}
	if !after.QueueSending {
		t.Error("G1 the in-flight marker was cleared by a refused action")
	}
	// A resume that is refused must also leave the pause alone: while the head is
	// in flight the queue is not "resumed", it is waiting for that send.
	if !after.QueuePaused {
		t.Error("G1 a refused resume cleared the pause while the head was in flight")
	}
	t.Logf("G1 queue=%v sending=%t sends=%d", after.Queue, after.QueueSending, *sends)
}

// G1: a successful send clears the in-flight marker; it must not stick.
func TestInFlightMarkerClearsAfterASuccessfulSend(t *testing.T) {
	sends := new(int)
	a := r16AppWithSends(t, sends)
	waitSessions(t, a)
	// An idle session is ready, so its queue drains.
	a.open(a.groups()[2].Rows[0].Session.Key())
	waitLoad(t, a)
	k := a.selected
	if err := a.local.Update(k, func(s *store.SessionLocal) { s.Queue = []string{"only one"} }); err != nil {
		t.Fatal(err)
	}
	a.drainQueue(k)
	deadline := 0
	for a.local.Get(k).QueueSending && deadline < 400 {
		ui.NewTester(a.View, 800, 600).Frame()
		deadline++
	}
	st := a.local.Get(k)
	if st.QueueSending {
		t.Fatalf("G1 the in-flight marker is stuck: %+v", st)
	}
	if *sends != 1 {
		t.Errorf("G1 the adapter saw %d sends, want 1", *sends)
	}
	if len(st.Queue) != 0 {
		t.Errorf("G1 the sent message is still queued: %v", st.Queue)
	}
	t.Logf("G1 after send: queue=%v sending=%t sends=%d", st.Queue, st.QueueSending, *sends)
}

// G2: four states, four different sentences, and none of them claims success.
func TestQueueStatesAreDistinct(t *testing.T) {
	states := []struct {
		name string
		st   store.SessionLocal
	}{
		{"paused", store.SessionLocal{Queue: []string{"a"}, QueuePaused: true}},
		// A sending marker with no drain behind it is the *unconfirmed* state
		// (R26); in-flight is asserted separately below, with a.draining set.
		{"unconfirmed", store.SessionLocal{Queue: []string{"a"}, QueueSending: true}},
		{"failed", store.SessionLocal{Queue: []string{"a"}, Failed: "a", FailErr: "boom"}},
	}
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[1].Rows[0].Session.Key())
	waitLoad(t, a)
	k := a.selected
	seen := map[string]string{}
	for _, c := range states {
		st := c.st
		reason := a.queueReason(k, st)
		if other, dup := seen[reason]; dup {
			t.Errorf("G2 %s and %s use the same sentence %q", c.name, other, reason)
		}
		seen[reason] = c.name
		for _, claim := range []string{"Sent", "sent.", "已完成", "已发送"} {
			if strings.Contains(reason, claim) {
				t.Errorf("G2 the %s state claims completion: %q", c.name, reason)
			}
		}
	}
	// In flight has its own sentence too: the same marker, with this process
	// actually sending it, must not read as the unconfirmed one.
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	inFlight := a.queueReason(k, store.SessionLocal{Queue: []string{"a"}, QueueSending: true})
	delete(a.draining, k)
	if _, dup := seen[inFlight]; dup {
		t.Errorf("G2 the in-flight state reuses %q", inFlight)
	}
	seen[inFlight] = "in-flight"

	// The normal queued state is a further, different sentence.
	ready := a.queueReason(k, store.SessionLocal{Queue: []string{"a"}})
	if _, dup := seen[ready]; dup {
		t.Errorf("G2 the queued state reuses %q", ready)
	}
	seen[ready] = "queued"
	if len(seen) != 5 {
		t.Errorf("G2 %d distinct queue sentences, want 5: %v", len(seen), seen)
	}
	// The failed sentence says a retry sends it again, and is not the resume one.
	failed := a.queueReason(k, store.SessionLocal{Queue: []string{"a"}, Failed: "a", FailErr: "boom"})
	if !strings.Contains(failed, "again") && !strings.Contains(failed, "再次") {
		t.Errorf("G2 the failed sentence does not say the retry sends it again: %q", failed)
	}
	if strings.Contains(failed, S("queue.resume")) {
		t.Error("G2 the failed sentence is the resume action's own words")
	}
	t.Logf("G2 distinct sentences: %v", seen)
}

// G3: the strip agrees with the stored queue, shows the pause, and clears the
// editor.
func TestQueueStripMatchesTheQueue(t *testing.T) {
	a, k, _ := r16QueueApp(t, "first", "second", "third")
	st := a.local.Get(k)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, S("queue.title")) {
		t.Fatalf("G3 no queue strip on screen: %v", tt.Texts())
	}
	if !strings.Contains(texts, "3") {
		t.Error("G3 the strip does not show the queue's length")
	}
	if !strings.Contains(texts, S("queue.pausedBadge")) {
		t.Error("G3 the paused state is not visible on the strip")
	}
	// The strip must not cover the editor.
	strip, sok := tt.Find(S("queue.title"))
	editor, eok := tt.Find(S("composer.label"))
	if sok && eok {
		if strip.Y < editor.Y+editor.H && editor.Y < strip.Y+strip.H {
			t.Errorf("G3 the queue strip %+v overlaps the editor %+v", strip, editor)
		}
	}
	// Removing the head keeps the strip and the store in step.
	a.takeQueued(k, 0, "first")
	tt.Frame()
	if got := len(a.local.Get(k).Queue); got != 2 {
		t.Errorf("G3 the store has %d entries after a removal, want 2", got)
	}
	if got := store.OpenLocal(filepath.Dir(a.local.Path())).Get(k).Queue; !reflect.DeepEqual(got, []string{"second", "third"}) {
		t.Errorf("G3 the file has %v after a removal, want [second third]", got)
	}
	_ = st
	t.Logf("G3 strip=%+v editor=%+v", strip, editor)
}
