//go:build live

package hermes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// TestLiveWriteTurn is the write half of the live acceptance, and it works only
// in a session it creates itself.
//
// The rule this test keeps: nothing the person already has is touched. It
// creates a session through the gateway, says one thing in it, watches the
// reply stream, and stops the turn. It never resumes, prompts, interrupts or
// answers in a session it did not create.
func TestLiveWriteTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("a live turn costs a real model call")
	}
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	notices := make(chan core.Notice, 512)
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go func() {
		_ = a.Watch(watchCtx, func(n core.Notice) {
			select {
			case notices <- n:
			default:
			}
		})
	}()

	cr, ok := adapter.Adapter(a).(adapter.Creator)
	if !ok {
		t.Fatal("the adapter does not implement Creator")
	}
	s, err := cr.Create(ctx, adapter.CreateOptions{
		Title: "roost live probe",
		Text:  "Reply with exactly: ROOST_LIVE_OK",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if s.ID == "" {
		t.Fatal("create answered without an id")
	}
	t.Logf("created session %s", s.ID)

	// Watch the reply stream in it, and only in it.
	var streamed, finished int
	var text strings.Builder
	deadline := time.After(150 * time.Second)
	for finished == 0 {
		select {
		case n := <-notices:
			if n.Session != s.ID || n.Event == nil {
				continue
			}
			if n.Event.Role != core.RoleAssistant {
				continue
			}
			if n.Event.Streaming {
				streamed++
				text.WriteString(n.Event.Text)
				continue
			}
			finished++
			if n.Event.Text != "" {
				text.Reset()
				text.WriteString(n.Event.Text)
			}
		case <-deadline:
			t.Fatalf("no finished reply in 150s (streamed %d deltas, %d bytes)", streamed, text.Len())
		}
	}
	t.Logf("streamed %d deltas, finished reply %d bytes", streamed, text.Len())
	if text.Len() == 0 {
		t.Error("the reply is empty")
	}
	if streamed == 0 {
		t.Error("no delta arrived: the reply did not stream, it appeared whole")
	}

	// The transcript of that session now holds what was said.
	evs, err := a.Transcript(ctx, s.ID, 0)
	if err != nil {
		t.Fatalf("transcript after the turn: %v", err)
	}
	var sawUser, sawAssistant bool
	for _, e := range evs {
		if e.Kind != core.EventMessage {
			continue
		}
		switch e.Role {
		case core.RoleUser:
			if strings.Contains(e.Text, "ROOST_LIVE_OK") {
				sawUser = true
			}
		case core.RoleAssistant:
			sawAssistant = true
		}
	}
	if !sawUser {
		t.Error("the prompt is not in the transcript")
	}
	if !sawAssistant {
		t.Error("the reply is not in the transcript")
	}

	// Stop is the last write, and it must leave the session quiet.
	if it, ok := adapter.Adapter(a).(adapter.Interrupter); ok {
		if err := it.Interrupt(ctx, s.ID); err != nil {
			t.Logf("interrupt after a finished turn: %v (a runtime may refuse it)", err)
		} else {
			t.Log("interrupt accepted")
		}
	}
}

// TestLiveCreateOnlyIsTheCheapestWrite checks the create path alone, for when a
// model call is not wanted.
func TestLiveCreateOnly(t *testing.T) {
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cr := adapter.Adapter(a).(adapter.Creator)
	s, err := cr.Create(ctx, adapter.CreateOptions{Title: "roost live probe, no turn"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if s.ID == "" {
		t.Fatal("no id")
	}
	t.Logf("created %s without a turn", s.ID)
}
