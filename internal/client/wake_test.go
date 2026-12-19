package client

import (
	"testing"
	"time"
)

// A wake ends a long backoff wait immediately and reports that it did, so the
// source retries without waiting out the schedule.
func TestWakeEndsTheBackoffWait(t *testing.T) {
	wake := make(chan struct{}, 1)
	start := time.Now()
	go func() {
		time.Sleep(20 * time.Millisecond)
		wake <- struct{}{}
	}()
	cont, woken := waitOutWake(t.Context(), time.Minute, wake)
	if !cont || !woken {
		t.Fatalf("waitOutWake = cont=%v woken=%v, want true/true", cont, woken)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("wake waited %v", elapsed)
	}
	// A plain timer expiry is not a wake.
	cont, woken = waitOutWake(t.Context(), time.Millisecond, make(chan struct{}))
	if !cont || woken {
		t.Fatalf("timer wait = cont=%v woken=%v, want true/false", cont, woken)
	}
}
