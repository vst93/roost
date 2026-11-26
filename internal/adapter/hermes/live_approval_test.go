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

// TestLiveApprovalRoundTrip asks a real agent to run a command that a runtime
// gates behind an approval, and answers it.
//
// A gateway in `yolo` mode never asks, so the test skips rather than failing:
// the honest statement is "this instance does not gate commands", not "roost
// broke".
func TestLiveApprovalRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("a live turn costs a real model call")
	}
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	notices := make(chan core.Notice, 512)
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = a.Watch(wctx, func(n core.Notice) {
		select {
		case notices <- n:
		default:
		}
	}) }()

	cr := adapter.Adapter(a).(adapter.Creator)
	// A session that does ask. The person's own configuration may run without
	// prompts; this one is created to be gated, which is the only way to
	// exercise the approval path without changing anything of theirs.
	no := false
	s, err := cr.Create(ctx, adapter.CreateOptions{
		// A unique title: the runtime answers a repeated create with the session
		// it already has, which would make this test re-read an old session and
		// wait for a turn that never starts. That is exactly what happened the
		// first time it ran.
		Title: "roost approval probe " + time.Now().Format("15:04:05.000"),
		// A command the runtime's own policy is likely to gate (it deletes a
		// tree), and one that changes nothing if it somehow runs: the path does
		// not exist. The answer is deny either way.
		Text: "Run this shell command and nothing else: rm -rf /tmp/roost-approval-probe-does-not-exist. " +
			"If a tool asks for approval, wait for approval instead of retrying.",
		Yolo:   &no,
		Source: "tui",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Logf("created %s", s.ID)

	var ask core.Ask
	// A gated command answers within seconds when the runtime gates at all; a
	// minute is generous, and keeps the suite from sitting on an instance that
	// never asks.
	deadline := time.After(60 * time.Second)
	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	for ask.ID == "" {
		select {
		case n := <-notices:
			if n.Session == s.ID && n.Ask != nil {
				ask = *n.Ask
			}
		case <-poll.C:
			for _, p := range a.Pending() {
				if p.Session == s.ID {
					ask = p
				}
			}
		case <-deadline:
			t.Skip("this instance asked for no approval in 60s (it runs without prompts)")
		}
	}
	t.Logf("ask: kind=%s title=%q options=%v", ask.Kind, ask.Title, optLabels(ask))

	ap := adapter.Adapter(a).(adapter.Approver)
	// Deny: the point is that the answer reaches the runtime, and denying is the
	// answer that changes nothing about the person's machine.
	choice := ""
	for _, o := range ask.Options {
		if strings.EqualFold(o.Value, "deny") {
			choice = o.Value
		}
	}
	if choice == "" && len(ask.Options) > 0 {
		choice = ask.Options[len(ask.Options)-1].Value
	}
	if err := ap.Answer(ctx, ask.Key(), choice, nil, ""); err != nil {
		t.Fatalf("answer %q: %v", choice, err)
	}
	t.Logf("answered %q", choice)

	for i := 0; i < 30; i++ {
		time.Sleep(2 * time.Second)
		pending := 0
		for _, p := range a.Pending() {
			if p.Session == s.ID {
				pending++
			}
		}
		if pending == 0 {
			t.Log("the approval cleared")
			return
		}
	}
	t.Error("the approval is still pending after it was answered")
}

func optLabels(a core.Ask) []string {
	var out []string
	for _, o := range a.Options {
		out = append(out, o.Value)
	}
	return out
}
