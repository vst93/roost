package tasks

import (
	"context"
	"os"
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
	if st.PID == 0 || st.Base == "" || st.Token == "" || st.Build == "" || st.Build != LocalDaemonBuild() {
		t.Fatalf("incomplete daemon state: %+v, want build %q", st, LocalDaemonBuild())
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

// A daemon that is shutting down after an update must not delete the state a
// newer daemon has already written.
func TestRemoveLocalDaemonStateOnlyRemovesOwnState(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tasks"), 0o700); err != nil {
		t.Fatal(err)
	}
	own := LocalDaemonState{PID: 11, Base: "http://127.0.0.1:1", Token: "old", Build: "a"}
	if err := writeLocalDaemonState(dir, own); err != nil {
		t.Fatal(err)
	}
	removeLocalDaemonStateIfOwned(dir, LocalDaemonState{PID: 22, Token: "new"})
	if _, ok := ReadLocalDaemonState(dir); !ok {
		t.Fatal("removed another daemon's state")
	}
	removeLocalDaemonStateIfOwned(dir, own)
	if _, ok := ReadLocalDaemonState(dir); ok {
		t.Fatal("own state left behind")
	}
}
