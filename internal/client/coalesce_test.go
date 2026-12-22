package client

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// gatedList wraps the fake world so a test can hold one List open and count
// how many actually reached the adapter while callers wait.
type gatedList struct {
	*fake.World
	mu    sync.Mutex
	calls int
	gate  chan struct{}
}

func newGatedList() *gatedList {
	g := &gatedList{World: fake.New(), gate: make(chan struct{})}
	close(g.gate)
	return g
}

func (g *gatedList) hold() {
	g.mu.Lock()
	g.gate = make(chan struct{})
	g.mu.Unlock()
}

func (g *gatedList) release() {
	g.mu.Lock()
	close(g.gate)
	g.mu.Unlock()
}

func (g *gatedList) List(ctx context.Context) ([]core.Session, error) {
	g.mu.Lock()
	g.calls++
	gate := g.gate
	g.mu.Unlock()
	select {
	case <-gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return g.World.List(ctx)
}

func (g *gatedList) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// A manual refresh, a resume refresh and the periodic poll can overlap. They
// must share one remote List instead of each opening the same read at once.
func TestConcurrentRefreshesShareOneList(t *testing.T) {
	ad := newGatedList()
	c, _ := pumpClient(t, ad)
	defer c.Close()
	waitFor(t, func() bool {
		latest, ok := c.Conn("demo")
		return ok && latest.State == StateConnected
	})
	before := ad.callCount()
	ad.hold()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			results <- c.Refresh(ctx, "demo")
		}()
	}
	waitFor(t, func() bool { return ad.callCount() >= before+1 })
	time.Sleep(60 * time.Millisecond)
	if got := ad.callCount(); got != before+1 {
		t.Fatalf("adapter List ran %d times for two overlapping refreshes, want %d", got, before+1)
	}
	ad.release()
	for i := 0; i < 2; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("refresh: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("refresh did not finish after the shared list was released")
		}
	}
	if got := ad.callCount(); got != before+1 {
		t.Fatalf("adapter List ran %d times total, want %d", got, before+1)
	}
}
