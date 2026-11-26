//go:build live

package herdrtui

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// These run against the herdr TUI that is already running on this machine.
//
//	go test -tags live ./internal/adapter/herdrtui -v
//
// Read-only: the tests list agents and read their screens. Nothing is typed
// into a pane, because a pane is the person's live terminal and this suite has
// no business touching it.

func liveAdapter(t *testing.T) *Adapter {
	t.Helper()
	sock := os.Getenv("HERDR_LIVE_SOCKET")
	if sock == "" {
		sock = Discover()
	}
	if _, err := os.Stat(sock); err != nil {
		t.Skipf("no herdr socket at %s", sock)
	}
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { a.Close() })
	return a
}

func TestLiveList(t *testing.T) {
	a := liveAdapter(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ss, err := a.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	t.Logf("%d agents in panes", len(ss))
	for _, s := range ss {
		if s.ID == "" {
			t.Error("a session without a pane id cannot be opened")
		}
		if s.Runtime != "tui" {
			t.Errorf("runtime = %q, want tui", s.Runtime)
		}
		if s.Source != "tui" {
			t.Errorf("source = %q", s.Source)
		}
		if s.Status == "" {
			t.Errorf("%s has no status", s.ID)
		}
		t.Logf("  %s · %s · %s · %q", s.ID, s.Agent, s.Status, s.Title)
	}
}

func TestLiveReadScreen(t *testing.T) {
	a := liveAdapter(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ss, err := a.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(ss) == 0 {
		t.Skip("no agent in a pane to read")
	}
	s := ss[0]
	evs, err := a.Transcript(ctx, s.ID, 0)
	if err != nil {
		t.Fatalf("transcript of %s: %v", s.ID, err)
	}
	if len(evs) == 0 {
		t.Fatalf("an empty screen from %s", s.ID)
	}
	e := evs[0]
	if e.Kind != core.EventNotice {
		t.Errorf("a pane screen came back as %v: it must not pretend to be a conversation", e.Kind)
	}
	if e.Text == "" {
		t.Error("empty text")
	}
	t.Logf("%s: %d bytes of screen, truncated=%v", s.ID, len(e.Text), e.Truncated)
}

func TestLiveUnknownPaneIs404(t *testing.T) {
	a := liveAdapter(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := a.Transcript(ctx, "w0:p999", 0)
	if err == nil {
		t.Fatal("an unknown pane answered")
	}
	t.Logf("unknown pane: %v", err)
}
