package app

import (
	"testing"
	"time"
)

// waitTick is the pause a polling helper takes between two looks at the app.
func waitTick() { time.Sleep(5 * time.Millisecond) }

// waitTickOf is the same pause, but it first runs the callbacks update() queued
// for the frame's goroutine. Without a window there is no UI thread, so a helper
// that only slept would be waiting for work nobody runs.
func waitTickOf(a *App) {
	if a != nil {
		a.drainPending()
	}
	time.Sleep(5 * time.Millisecond)
}

func waitForApp(t *testing.T, a *App, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		waitTickOf(a)
	}
	t.Fatal("the app did not reach the expected state")
}
