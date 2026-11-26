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
	// A pane whose runtime named the agent's own session file reads as a
	// conversation; one that did not falls back to the screen, which says so by
	// being a single notice. Either is correct, and the test says which it got.
	var messages, tools, notices int
	for _, e := range evs {
		switch e.Kind {
		case core.EventNotice:
			notices++
		case core.EventTool:
			tools++
		case core.EventMessage:
			messages++
		}
		if e.Text == "" && e.Title == "" {
			t.Error("an event carries neither text nor a title")
		}
	}
	t.Logf("%s: %d events (%d messages, %d tools, %d notices)", s.ID, len(evs), messages, tools, notices)
	if notices == 1 && messages == 0 {
		t.Log("read the screen: the runtime named no session file for this pane")
	} else if messages > 0 {
		t.Log("read the session file: the runtime named one, so the conversation is structured")
	} else {
		t.Errorf("neither a conversation nor a screen: %+v", evs)
	}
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
