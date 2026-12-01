package client

import (
	"context"
	"testing"
	"time"
)

// R45 left one thing uncovered on purpose: the retry schedule. Driving it through
// run() would need a fake clock, but the schedule itself is two pure facts, and
// they are the difference between a window that recovers from a restarting
// runtime and one that hammers it — or one that gives up.

func TestBackoffDoublesAndStopsAtTheCeiling(t *testing.T) {
	want := []time.Duration{
		2 * time.Second,  // from 1s
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second, // 32s would be past the ceiling
		30 * time.Second, // and it stays there
		30 * time.Second,
	}
	got := backoffFirst
	for i, w := range want {
		got = nextBackoff(got)
		if got != w {
			t.Fatalf("step %d: backoff is %v, want %v (from %v)", i+1, got, w, want[max0(i-1)])
		}
	}
	if got != backoffMax {
		t.Errorf("backoff settled at %v, want the ceiling %v", got, backoffMax)
	}
	// A ceiling already reached must not creep: the rule has to be idempotent at
	// the top, or a long outage would keep growing the value internally.
	if nextBackoff(backoffMax) != backoffMax {
		t.Errorf("nextBackoff(%v) moved past the ceiling", backoffMax)
	}
}

func max0(i int) time.Duration {
	if i < 0 {
		return backoffFirst
	}
	d := backoffFirst
	for k := 0; k < i; k++ {
		d = nextBackoff(d)
	}
	return d
}

// TestTheWaitEndsWhenTheClientDoes is the other half: a wait that cannot be
// cancelled keeps a closed window's goroutine alive for up to 30 seconds, and
// makes Close() look hung to anyone watching the process.
func TestTheWaitEndsWhenTheClientDoes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if waitOut(ctx, backoffMax) {
		t.Fatal("waitOut reported a finished wait on a cancelled context")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("a cancelled wait took %v; it should return at once", elapsed)
	}
}

// And a wait with a live context really does wait, then reports it: the pair of
// results is what run() branches on.
func TestTheWaitFinishesWhenTheTimeDoes(t *testing.T) {
	start := time.Now()
	if !waitOut(context.Background(), 10*time.Millisecond) {
		t.Fatal("waitOut reported a cancelled wait on a live context")
	}
	if elapsed := time.Since(start); elapsed < 5*time.Millisecond {
		t.Errorf("waitOut returned after %v, before the 10ms it was given", elapsed)
	}
}
