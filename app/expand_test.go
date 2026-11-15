package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
	"github.com/vst93/roost/internal/proto"
)

// M57-H29: the transcript header's "Full output" switch.
//
// The plain read is the adapter's own, and the Codex, Claude and herdr adapters
// cut a tool body at 4000 runes. The switch asks for the hub's second read
// (expand=1). The two fake reads answer different bodies on purpose: a test that
// only checked the rendering could not tell which request produced it.

// readLog records the transcript reads the window asked for, from the reading
// goroutine.
type readLog struct {
	mu       sync.Mutex
	ids      []string
	expanded []bool
}

func (l *readLog) add(id string, expand bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ids = append(l.ids, id)
	l.expanded = append(l.expanded, expand)
}

func (l *readLog) last() (id string, expanded, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.ids) == 0 {
		return "", false, false
	}
	return l.ids[len(l.ids)-1], l.expanded[len(l.expanded)-1], true
}

// expandSource is a fakeSource with the hub's second read behind an Expander.
type expandSource struct {
	fakeSource
	full map[string][]proto.Event
	log  *readLog
}

func (e expandSource) Transcript(_ context.Context, id string) ([]proto.Event, error) {
	e.log.add(id, false)
	return e.transcript[id], nil
}

func (e expandSource) TranscriptExpanded(_ context.Context, id string) ([]proto.Event, error) {
	e.log.add(id, true)
	return e.full[id], nil
}

const (
	cutBody  = "build log: the first line…"
	fullBody = "build log: the first line, and the second line the cut removed (and more)"
)

func expandFixture(log *readLog) Source {
	at := time.Now()
	return expandSource{
		fakeSource: fakeSource{
			sessions: []proto.Session{
				{ID: "s1", Agent: "codex", Title: "Long build", Source: "roost", UpdatedAt: &at, Status: proto.StatusDone},
			},
			transcript: map[string][]proto.Event{
				"s1": {{ID: 1, Type: proto.EventToolResult, Role: "tool", ToolName: "bash", Text: cutBody, Timestamp: at}},
			},
		},
		log: log,
		full: map[string][]proto.Event{
			"s1": {{ID: 1, Type: proto.EventToolResult, Role: "tool", ToolName: "bash", Text: fullBody, Timestamp: at}},
		},
	}
}

func TestAppFullOutputReReadsExpanded(t *testing.T) {
	log := &readLog{}
	a := uitest.Mount(t, func() ui.Node { return AppWith(expandFixture(log)) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("1 session")
	// The switch is about a transcript, so it is not there before one is picked.
	a.ExpectNo("Full output")

	a.Tap("Long build")
	a.WaitFor("▸ bash")
	a.Expect("Full output")

	// Unfold the row to see the body the plain read sent, cut.
	a.Tap("▸ bash")
	a.Expect("▾ bash", cutBody)
	a.ExpectNo(fullBody)

	a.Tap("Full output")
	a.WaitFor(fullBody)
	a.Expect("▾ bash")
	a.ExpectNo(cutBody)

	id, expanded, ok := log.last()
	if !ok || id != "s1" || !expanded {
		t.Fatalf("last read = %q expanded=%v (ok=%v), want s1 expanded", id, expanded, ok)
	}
}

// TestAppFullOutputFollowsTheHubsAnswer (M60-B9): the switch asks the hub for
// a second read, and the hub reports per agent whether its adapter cuts tool
// bodies at all. Over a channel that never cuts — Hermes — the plain read is
// already whole, so "Full output" would do nothing but re-read it. The switch is
// absent there and present over a codex-shaped one, with the same client code
// and the same endpoint: only /api/v1/agents' "expand" bit differs.
func TestAppFullOutputFollowsTheHubsAnswer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expand bool
		want   bool
	}{
		{name: "a channel that cuts tool bodies", expand: true, want: true},
		{name: "a channel whose read is already whole", expand: false, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := hubFixture()
			backend.cutsToolText = tc.expand
			server := newHubServer(t, backend, "tok")
			src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})
			a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))

			a.WaitFor("2 sessions")
			a.Tap("Fix the build")
			a.WaitFor("why is it red")
			if tc.want {
				a.Expect("Full output")
				return
			}
			a.ExpectNo("Full output")
		})
	}
}

// TestAppFullOutputAbsentWithoutSecondRead: the switch is drawn only over a
// source that has the second read. A plain fakeSource (no Expander) gets no
// control that cannot work.
func TestAppFullOutputAbsentWithoutSecondRead(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.ExpectNo("Full output")
}

// TestAppFullOutputFollowsTheAgentNotTheWindow (M61-H31): M60-B9 made the switch
// a fact the hub reports per agent. The unit test above proves the client reads
// that answer; this proves the window keeps asking the right agent after a
// switch — one hub whose two adapters disagree, one window pressing through
// codex → hermes → codex. The failure it exists to catch is a switch that
// latches: the hub's answer for the agent that was current when the window
// started, reapplied to everyone.
func TestAppFullOutputFollowsTheAgentNotTheWindow(t *testing.T) {
	primary := hubFixture()
	primary.cutsToolText = true // codex-shaped: its plain read cuts tool bodies
	mounted := mountedFixture()
	mounted.cutsToolText = false // hermes-shaped: the plain read is already whole
	server := newAgentHubServer(t, primary, "codex", "tok", map[string]*hubFake{"hermes": mounted})

	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	a.WaitFor(agentsLabel)
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect("Full output")

	// The agent that never cuts: no switch, even though the same window offered
	// one a moment ago on the other adapter.
	a.Tap("hermes")
	a.WaitFor("1 session")
	a.Tap("herdr session")
	a.WaitFor("from herdr")
	a.ExpectNo("Full output")

	// And back. The switch is a property of the channel, not of the window: it
	// returns with the channel, without a reload or a reconnect.
	a.Tap("codex")
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect("Full output")
}
