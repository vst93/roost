package client

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// A source that drops and comes back is the normal case for a remote runtime:
// a laptop suspends, a tunnel renegotiates, a service restarts. What the person
// sees has to be "reconnecting", then "connected" again — and the recovery has
// to happen quickly, from the shortest wait, not from whatever ceiling a
// previous outage left behind.

// flakySource fails its watch the first n times it is asked, then behaves.
// It records how many times Watch was entered, which is the reconnect count.
type flakySource struct {
	*fake.World
	mu      sync.Mutex
	fails   int
	watches int
	listed  int
}

func newFlaky(fails int) *flakySource {
	return &flakySource{World: fake.New(), fails: fails}
}

func (f *flakySource) Caps() core.Cap { return f.World.Caps() | core.CapWatch }

func (f *flakySource) List(ctx context.Context) ([]core.Session, error) {
	f.mu.Lock()
	f.listed++
	f.mu.Unlock()
	return f.World.List(ctx)
}

func (f *flakySource) Watch(ctx context.Context, emit func(core.Notice)) error {
	f.mu.Lock()
	f.watches++
	remaining := f.fails
	if f.fails > 0 {
		f.fails--
	}
	f.mu.Unlock()
	if remaining > 0 {
		return errors.New("the tunnel dropped")
	}
	<-ctx.Done()
	return nil
}

func (f *flakySource) counts() (watches, listed int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.watches, f.listed
}

// The full sequence: connected → dropped → reconnecting → connected again.
//
// The retry is deliberately not asserted on state alone: after a drop the
// connection passes back through "connected" as soon as its List answers, which
// happens before the watch is re-established. The proof that it reconnected is
// the second watch, so the state is only used to see the drop.
func TestDroppedSourceReconnectsAndSaysSo(t *testing.T) {
	src := newFlaky(1)
	c, _ := pumpClient(t, src)
	defer c.Close()

	// The first drop is recorded as a reconnect, not as a fresh failure: the
	// source had worked, so "reconnecting" is the honest word for it.
	waitFor(t, func() bool {
		conn, ok := c.Conn("demo")
		return ok && conn.State == StateReconnecting && conn.Err != nil
	})

	// And it recovers on its own, without anyone pressing retry.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if watches, _ := src.counts(); watches >= 2 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	watches, _ := src.counts()
	t.Fatalf("the source was watched %d time(s); it never reconnected", watches)
}

// The delay between attempts is spread, so sources that fail together do not
// retry in lockstep. The bound matters as much as the spread: jitter must never
// make a wait longer than the interval it belongs to.
func TestJitterSpreadsWithoutLengtheningTheWait(t *testing.T) {
	const d = 8 * time.Second
	seen := map[time.Duration]bool{}
	for i := 0; i < 200; i++ {
		got := jitter(d)
		if got < d/2 || got > d {
			t.Fatalf("jitter(%v) = %v, outside the second half of the interval", d, got)
		}
		seen[got] = true
	}
	if len(seen) < 2 {
		t.Fatalf("jitter returned a single value %v; it does not spread", seen)
	}
	// A zero or negative wait stays zero: there is nothing to spread.
	if got := jitter(0); got != 0 {
		t.Fatalf("jitter(0) = %v", got)
	}
}

// A source that has worked before must not start its retry at the ceiling. The
// old code never reset the backoff, so one outage made every later recovery
// take 30 seconds; this asserts the reset directly.
func TestBackoffStartsOverAfterAWorkingConnection(t *testing.T) {
	// A source that has worked: the next attempt waits the shortest interval,
	// no matter what the previous outage climbed to.
	if got := nextWait(backoffMax, true); got != backoffFirst {
		t.Fatalf("wait after a working connection = %v, want %v", got, backoffFirst)
	}
	// A source that has never connected: it climbs, because it is not yet a
	// link that dropped, it is a source that has not answered at all.
	if got := nextWait(8*time.Second, false); got != 8*time.Second {
		t.Fatalf("wait before the first connection = %v, want the schedule's 8s", got)
	}
	if got := nextWait(backoffFirst, false); got != backoffFirst {
		t.Fatalf("first wait = %v, want %v", got, backoffFirst)
	}
}

// A refresh failure on an established connection is a reconnect, not an
// initial error: the source has answered before.
func TestRefreshFailureOnAConnectedSourceIsAReconnect(t *testing.T) {
	src := &listFailer{World: fake.New()}
	c, _ := pumpClient(t, src)
	defer c.Close()
	waitFor(t, func() bool {
		conn, ok := c.Conn("demo")
		return ok && conn.State == StateConnected
	})

	src.fail.Store(true)
	if err := c.Refresh(context.Background(), "demo"); err == nil {
		t.Fatal("a failing refresh reported success")
	}
	conn, _ := c.Conn("demo")
	if conn.State != StateReconnecting {
		t.Fatalf("state after a failed refresh on a connected source = %q, want %q", conn.State, StateReconnecting)
	}
}

// listFailer answers lists normally until fail is set.
type listFailer struct {
	*fake.World
	fail atomicBool
}

func (l *listFailer) List(ctx context.Context) ([]core.Session, error) {
	if l.fail.Load() {
		return nil, errors.New("the runtime stopped answering")
	}
	return l.World.List(ctx)
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (b *atomicBool) Store(v bool) {
	b.mu.Lock()
	b.v = v
	b.mu.Unlock()
}

func (b *atomicBool) Load() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.v
}

var _ adapter.Adapter = (*flakySource)(nil)
