package tasks

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// The background daemon serves the Tasks API on loopback with its own token,
// writes its state for a later window, and removes it on shutdown.
func TestServeLocalDaemonServesAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeLocalDaemon(ctx, dir, filepath.Join(dir, "herdr.sock")) }()

	var st LocalDaemonState
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, ok := ReadLocalDaemonState(dir); ok && ProbeLocalDaemon(context.Background(), s.Base, s.Token) {
			st = s
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("daemon did not come up")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st.PID == 0 || st.Base == "" || st.Token == "" {
		t.Fatalf("incomplete daemon state: %+v", st)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("daemon did not stop")
	}
	if _, ok := ReadLocalDaemonState(dir); ok {
		t.Fatalf("daemon state left behind after shutdown")
	}
}
