//go:build live

package hermes

import (
	"context"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// TestLiveClarifyRoundTrip is the half of the live acceptance a fake server
// cannot stand in for: a real agent asks a real question, and the answer has to
// reach it.
//
// It creates its own session and asks the agent to call the clarify tool. The
// question the runtime holds arrives in the session snapshot's `prompts`, not
// as a live frame — which is exactly the shape that made a window show
// "working" over an agent that was waiting.
func TestLiveClarifyRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("a live turn costs a real model call")
	}
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()

	notices := make(chan core.Notice, 512)
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		_ = a.Watch(wctx, func(n core.Notice) {
			select {
			case notices <- n:
			default:
			}
		})
	}()

	cr := adapter.Adapter(a).(adapter.Creator)
	s, err := cr.Create(ctx, adapter.CreateOptions{
		Title: "roost clarify probe",
		Text:  "Call the clarify tool exactly once, asking which branch to use. Do nothing else.",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Logf("created %s", s.ID)

	// The ask may arrive as a notice, or already be held when we look.
	var ask core.Ask
	deadline := time.After(180 * time.Second)
	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	for ask.ID == "" {
		select {
		case n := <-notices:
			if n.Session == s.ID && n.Ask != nil {
				ask = *n.Ask
			}
		case <-poll.C:
			// Re-reading the session is how a window that connects late finds
			// a question that was already asked.
			for _, p := range a.Pending() {
				if p.Session == s.ID {
					ask = p
				}
			}
		case <-deadline:
			t.Fatalf("no clarify in 180s (pending: %d)", len(a.Pending()))
		}
	}
	t.Logf("ask: kind=%s title=%q options=%d", ask.Kind, ask.Title, len(ask.Options))
	if ask.Kind != core.AskClarify {
		t.Errorf("kind = %v, want clarify", ask.Kind)
	}
	if len(ask.Options) == 0 {
		t.Error("a clarify with choices arrived without them")
	}

	ap := adapter.Adapter(a).(adapter.Approver)
	answers := map[string]string{}
	for _, q := range ask.Questions {
		if len(q.Options) > 0 {
			answers[q.ID] = q.Options[0]
		}
	}
	if err := ap.Answer(ctx, ask.Key(), "", answers, ""); err != nil {
		t.Fatalf("answer: %v", err)
	}
	t.Log("answered")

	// The question is gone, and the turn went on.
	gone := time.After(90 * time.Second)
	for {
		select {
		case <-gone:
			t.Fatalf("the ask is still pending after it was answered")
		case <-time.After(2 * time.Second):
			pending := 0
			for _, p := range a.Pending() {
				if p.Session == s.ID {
					pending++
				}
			}
			if pending == 0 {
				t.Log("the ask cleared")
				return
			}
		}
	}
}
