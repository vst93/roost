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

// The connection lifecycle is what keeps "roost is an observation layer" true
// while the app is running: one adapter per source, closed exactly once, a
// connection that closes while it is still being built must not leak, and a
// closed client must refuse to build another.
//
// None of this had a test. The pieces are small and each one is a place where a
// leak shows up as a socket that outlives the window.

// counted wraps a fake and records Close, so a double close or a missed close is
// visible rather than inferred.
type counted struct {
	*fake.World
	mu     sync.Mutex
	closes int
}

func (c *counted) Close() error {
	c.mu.Lock()
	c.closes++
	c.mu.Unlock()
	return c.World.Close()
}

func (c *counted) closed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closes
}

func newCounted(t *testing.T, c *Client) *counted {
	t.Helper()
	src := &counted{World: fake.New()}
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(s core.Source) (adapter.Adapter, error) {
		src.World.SetSource(s.ID)
		return src, nil
	})
	waitFor(t, func() bool { _, ok := c.Session(core.SessionKey{Source: "demo", ID: "s1"}); return ok })
	return src
}

// TestCloseIsIdempotentAndClosesEachAdapterOnce is G0: Close may be called twice
// (the window's close handler and a test's cleanup both do it) and each adapter
// sees exactly one Close.
func TestCloseIsIdempotentAndClosesEachAdapterOnce(t *testing.T) {
	c := New()
	src := newCounted(t, c)
	c.Close()
	c.Close()
	c.Close()
	// The adapter is closed from the goroutine that ran Close; give the
	// bookkeeping a moment, then assert exactly once.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && src.closed() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := src.closed(); got != 1 {
		t.Errorf("the adapter was closed %d time(s), want exactly 1", got)
	}
}

// TestCloseWhileBuildingDoesNotLeakTheAdapter is G1: Add builds the adapter
// outside the lock. If Close runs in that window, the freshly built adapter has
// nobody to own it — it must be closed, not dropped.
func TestCloseWhileBuildingDoesNotLeakTheAdapter(t *testing.T) {
	c := New()
	built := make(chan *counted, 1)
	release := make(chan struct{})
	// Add runs the factory synchronously, so it goes on its own goroutine: the
	// point of this test is Close arriving *during* the build.
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Add(context.Background(), core.Source{ID: "slow", Kind: core.KindHermes}, func(s core.Source) (adapter.Adapter, error) {
			w := &counted{World: fake.New()}
			w.World.SetSource(s.ID)
			built <- w
			<-release // hold the build open until Close has run
			return w, nil
		})
	}()
	w := <-built
	c.Close()      // closes while the adapter is still being built
	close(release) // the build now finishes with a closed client
	<-done
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && w.closed() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := w.closed(); got != 1 {
		t.Errorf("an adapter built after Close was closed %d time(s), want exactly 1: it leaked", got)
	}
	// Conn reports nothing once the client is closed (that is its contract: a
	// closed client has no live connections), so the leak check above is the
	// assertion that matters here.
	if _, ok := c.Conn("slow"); ok {
		t.Error("a closed client reported a live connection")
	}
}

// TestClosedClientRefusesToBuild is G2: after Close, Add must not build an
// adapter — a late caller (a settings save, a queued retry) must not reopen a
// window that is gone.
func TestClosedClientRefusesToBuild(t *testing.T) {
	c := New()
	c.Close()
	called := false
	c.Add(context.Background(), core.Source{ID: "late", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		called = true
		return fake.New(), nil
	})
	if called {
		t.Error("an adapter was built for a closed client")
	}
	// And the search path refuses too, rather than waiting for a slot that will
	// never come.
	if err := c.SearchProgress(context.Background(), "", "q", 10, nil); err == nil {
		t.Error("SearchProgress returned no error for a closed client")
	}
}

// TestFailedBuildIsRecordedAndDoesNotStick is G3: a source whose factory fails
// is recorded as an error, and its connection entry still exists so the window
// can show what happened instead of a source that vanished.
func TestFailedBuildIsRecordedAndDoesNotStick(t *testing.T) {
	c := New()
	defer c.Close()
	boom := errors.New("no such runtime")
	c.Add(context.Background(), core.Source{ID: "broken", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return nil, boom
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, ok := c.Conn("broken")
		if ok && conn.State == StateError && conn.Err != nil && errors.Is(conn.Err, boom) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	conn, _ := c.Conn("broken")
	t.Fatalf("a failed build is not recorded with its cause: state=%v err=%v", conn.State, conn.Err)
}
