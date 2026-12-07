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

// pump is one connection's lifetime: list, then watch (or tick, for a source
// that only polls) until something ends it. Two of its outcomes decide what a
// person sees when a runtime goes away:
//
//   - a watch that fails returns that failure, so the connection is recorded as
//     failed with the runtime's own reason rather than silently going quiet;
//   - a watch that ends cleanly (ctx done, no error) is an ordinary shutdown and
//     must not be reported as a failure.
//
// Neither had a test, and both are one line away from inverting.

// failingWatch pushes nothing and fails as soon as it is called.
type failingWatch struct {
	*fake.World
	err error
}

func (w *failingWatch) Watch(ctx context.Context, emit func(core.Notice)) error { return w.err }
func (w *failingWatch) Caps() core.Cap                                          { return w.World.Caps() | core.CapWatch }

// quietWatch ends cleanly when its context ends.
type quietWatch struct {
	*fake.World
	started chan struct{}
}

func (w *quietWatch) Watch(ctx context.Context, emit func(core.Notice)) error {
	close(w.started)
	<-ctx.Done()
	return nil
}
func (w *quietWatch) Caps() core.Cap { return w.World.Caps() | core.CapWatch }

// pumpClient starts one connection and waits until it is *known*, not until it
// is connected: a source whose watch fails immediately never sits in
// StateConnected long enough to be observed, and waiting for that would be a
// race with the failure rather than a setup step.
func pumpClient(t *testing.T, ad adapter.Adapter) (*Client, *Conn) {
	t.Helper()
	c := New()
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return ad, nil
	})
	waitFor(t, func() bool { conn, ok := c.Conn("demo"); return ok && conn.Adapter != nil })
	conn, _ := c.Conn("demo")
	return c, conn
}

// TestAFailingWatchFailsTheConnection is G0: the watch's error becomes the
// connection's error, with the runtime's own message. A watch that fails is the
// normal way a socket dies, and "the source is gone" has to be recorded, not
// swallowed.
func TestAFailingWatchFailsTheConnection(t *testing.T) {
	cause := errors.New("socket closed by peer")
	w := &failingWatch{World: fake.New(), err: cause}
	c, _ := pumpClient(t, w)
	defer c.Close()

	// The watch fails at once, so run() records the failure and then retries on
	// its jittered backoff: the connection alternates between connected (the
	// retry's List succeeds) and failed. What this gate asserts is that the
	// failure is recorded at all — with the runtime's own reason — not that the
	// state is still failed when we look.
	//
	// A source that had connected and then lost its watch is in the
	// reconnecting state, not the initial error state: the two read differently
	// to the person watching the window, and both mean "this link failed".
	seen := ""
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, ok := c.Conn("demo")
		if ok && (conn.State == StateError || conn.State == StateReconnecting) && conn.Err != nil {
			if errors.Is(conn.Err, cause) {
				return
			}
			seen = conn.Err.Error()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("a failing watch was not recorded with its cause; last error seen: %q", seen)
}

// TestACleanlyEndedWatchIsNotAFailure is G1: when the context ends, Watch returns
// nil and pump returns nil — an ordinary shutdown. Recording that as a failure
// would put a red "connection failed" state on a window that is simply closing.
func TestACleanlyEndedWatchIsNotAFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &quietWatch{World: fake.New(), started: make(chan struct{})}
	c := New()
	defer c.Close()
	c.Add(ctx, core.Source{ID: "demo", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitFor(t, func() bool { conn, ok := c.Conn("demo"); return ok && conn.State == StateConnected })
	<-w.started

	cancel() // the window closes
	// pump returns nil, so run() exits without recording a failure. Give it a
	// moment, then assert the connection was never marked failed.
	time.Sleep(100 * time.Millisecond)
	conn, ok := c.Conn("demo")
	if ok && conn.State == StateError {
		t.Errorf("a clean shutdown was recorded as a failure: %v", conn.Err)
	}
}

// TestAPollOnlySourceStaysConnected becomes G2 by construction: with no Watch
// interface the ticker branch runs, and the connection must stay connected
// rather than ending immediately. The tick itself is 5 seconds, so this only
// asserts that nothing fails first.
func TestAPollOnlySourceStaysConnected(t *testing.T) {
	w := fake.New()
	w.Limited = core.CapList | core.CapRead
	c, _ := pumpClient(t, w)
	defer c.Close()
	time.Sleep(150 * time.Millisecond)
	conn, ok := c.Conn("demo")
	if !ok || conn.State != StateConnected {
		t.Fatalf("a poll-only source did not stay connected: %+v", conn)
	}
}

// TestANoticeFromAReplacedClientIsDropped is G3 for the watch callback: a notice
// arriving after the client that owns the connection is gone must not be folded
// into the new one. This is the same rule the app's own guard keeps (a replaced
// client's notices are ignored), enforced at the source.
func TestANoticeFromAReplacedClientIsDropped(t *testing.T) {
	var mu sync.Mutex
	var emit func(core.Notice)
	started := make(chan struct{})
	w := &capturingWatch{World: fake.New(), started: started, set: func(fn func(core.Notice)) {
		mu.Lock()
		emit = fn
		mu.Unlock()
	}}
	c, _ := pumpClient(t, w)
	<-started
	mu.Lock()
	fn := emit
	mu.Unlock()
	if fn == nil {
		t.Fatal("the watch callback was never installed")
	}

	// A notice while connected is folded.
	fn(core.Notice{Source: "demo", Session: "s4", Status: core.StatusWorking})
	waitFor(t, func() bool {
		s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
		return s.Status == core.StatusWorking
	})

	c.Close()
	// A notice after Close must be ignored: the client is gone, and the app has
	// a new one whose state this stale callback must not touch.
	fn(core.Notice{Source: "demo", Session: "s4", Status: core.StatusBlocked})
	time.Sleep(50 * time.Millisecond)
	if s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"}); s.Status == core.StatusBlocked {
		t.Error("a notice from a closed client was folded into its state")
	}
}

type capturingWatch struct {
	*fake.World
	started chan struct{}
	set     func(func(core.Notice))
}

func (w *capturingWatch) Watch(ctx context.Context, emit func(core.Notice)) error {
	w.set(emit)
	close(w.started)
	<-ctx.Done()
	return nil
}
func (w *capturingWatch) Caps() core.Cap { return w.World.Caps() | core.CapWatch }
