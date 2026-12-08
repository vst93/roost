package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// R32: the stop button could be pressed twice.
//
// Stop is drawn from the runtime's working status, and that status does not
// change until the interrupt lands. The fake fixture answers in microseconds, so
// the window between the click and the status change is invisible in tests; a
// real runtime takes seconds, and in that window the button was still there and
// still live. A second Ctrl+C then arrives while the pane is already unwinding.
//
// The queue has markers for exactly this ("sent, result unknown"); a stop does
// not, because its result is not a delivery. So it needs its own guard.

// stopCounter counts interrupts and holds each one until the test releases it,
// which is what a real runtime's latency looks like.
type stopCounter struct {
	*fake.World
	mu      sync.Mutex
	calls   int
	release chan struct{}
}

func (s *stopCounter) Interrupt(ctx context.Context, sessionID string) error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.World.Interrupt(ctx, sessionID)
}

func (s *stopCounter) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func r32App(t *testing.T) (*App, core.SessionKey, *stopCounter) {
	t.Helper()
	src := &stopCounter{World: fake.New(), release: make(chan struct{})}
	a := newTestWith(t, func(s core.Source) (adapter.Adapter, error) {
		src.World.SetSource(s.ID)
		return src, nil
	})
	waitSessions(t, a)
	// The fixture's working session is the one a stop applies to.
	g := a.groups()
	a.open(g[1].Rows[0].Session.Key())
	waitLoad(t, a)
	if !a.turnRunning() {
		t.Fatalf("R32 the fixture's second group is not working, so there is nothing to stop")
	}
	return a, a.selected, src
}

// TestStopIsSentOnce is G0: two clicks while one stop is in flight reach the
// runtime once, and the button says what it is doing in between.
func TestStopIsSentOnce(t *testing.T) {
	a, k, src := r32App(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.Find(S("composer.stop")); !ok {
		t.Fatalf("G0 the running session offers no stop action")
	}
	if err := tt.Click(S("composer.stop")); err != nil {
		t.Fatalf("G0 clicking stop: %v", err)
	}
	if !a.stopInFlight(k) {
		t.Fatalf("G0 the stop was not marked in flight")
	}
	tt.Frame()
	// A real runtime has not answered yet, so the turn is still running and the
	// action must be there — disabled, and worded for what it is doing. A button
	// that still reads "Stop" invites a second press and then looks ignored.
	if r, ok := tt.Find(S("composer.stop")); ok {
		t.Errorf("G0 a pending stop still reads %q at %+v", S("composer.stop"), r)
	}
	if _, ok := tt.Find(S("composer.stopping")); !ok {
		t.Errorf("G0 a pending stop does not say it is stopping:\n%v", tt.Texts())
	}

	// And the action itself refuses a duplicate, which is the part that matters:
	// the label is a hint, the guard is the fix. Press it the way a person would
	// after seeing nothing happen — twice more.
	a.stopTurn()
	a.stopTurn()
	if got := r32Settled(t, a, src); got != 1 {
		t.Errorf("G0 the runtime was asked to stop %d time(s), want 1", got)
	}
	_ = k
}

// r32Settled reads the interrupt count once it has stopped moving. Each stop
// runs on its own goroutine, so an immediate read would sometimes see zero and
// sometimes see every request: the count has to be given a moment to settle.
func r32Settled(t *testing.T, a *App, src *stopCounter) int {
	t.Helper()
	last := -1
	for i := 0; i < 100; i++ {
		a.drainPending()
		now := src.count()
		if now == last {
			return now
		}
		last = now
		time.Sleep(5 * time.Millisecond)
	}
	return src.count()
}

// TestStopClearsItsMarkAndAllowsRetry is G1: when the runtime answers, the mark
// is gone — and a failed stop can be tried again, because nothing was delivered.
func TestStopClearsItsMarkAndAllowsRetry(t *testing.T) {
	a, k, src := r32App(t)
	a.stopTurn()
	if !a.stopInFlight(k) {
		t.Fatalf("G1 the stop was not marked in flight")
	}
	close(src.release) // the runtime answers now
	waitForApp(t, a, func() bool { return !a.stopInFlight(k) })
	if src.count() != 1 {
		t.Errorf("G1 the runtime was asked to stop %d time(s), want 1", src.count())
	}

	// A second, deliberate stop after the first finished is allowed: it is a new
	// request, not a duplicate.
	src.mu.Lock()
	src.release = make(chan struct{})
	close(src.release)
	src.mu.Unlock()
	a.stopTurn()
	waitForApp(t, a, func() bool { return !a.stopInFlight(k) })
	if src.count() != 2 {
		t.Errorf("G1 after the first stop finished, a new one reached the runtime %d time(s) in total, want 2", src.count())
	}
}

// TestStopMarkIsPerSession is G2: the mark does not spill over to another
// session's stop action.
func TestStopMarkIsPerSession(t *testing.T) {
	a, k, src := r32App(t)
	a.stopTurn()
	if !a.stopInFlight(k) {
		t.Fatalf("G2 the stop was not marked in flight")
	}
	other := core.SessionKey{Source: k.Source, ID: "some-other-session"}
	if a.stopInFlight(other) {
		t.Errorf("G2 another session's stop is marked in flight")
	}
	close(src.release)
	waitForApp(t, a, func() bool { return !a.stopInFlight(k) })
}
