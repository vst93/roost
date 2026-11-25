package herdrcore

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/herdrcore/hctest"
	"github.com/vst93/roost/internal/proto"
)

// watchCore is a fake core that answers `terminal.list` from a mutable slice and
// streams notifications the test pushes, so a test can say "the list still says
// working, then the push says done" and pin which one roost believes.
type watchCore struct {
	core      *hctest.Core
	terminals []map[string]any
}

func newWatchCore(t *testing.T, terminals ...map[string]any) (*Adapter, *watchCore) {
	t.Helper()
	w := &watchCore{terminals: terminals}
	w.core = hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		switch method {
		case "events.subscribe":
			// The measured answer (docs/M186-C5.md §2.2): channel null in plain
			// mode, plus the snapshot of matching terminals.
			return hctest.Stream{Result: map[string]any{
				"channel":   nil,
				"seq":       1,
				"terminals": w.terminals,
			}}, nil
		case "terminal.list":
			return map[string]any{"terminals": w.terminals, "hidden_finished": 0, "machines": []any{}}, nil
		default:
			return nil, &hctest.Error{Code: -32601, Message: "unknown method", Kind: "unknown_method"}
		}
	})
	a, err := Open(w.core.Path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a, w
}

// live builds one live terminal with the given 7501 state ("" = never reported).
func live(address, state string) map[string]any {
	t := map[string]any{
		"address": address, "state": "live", "cwd": "/srv/app",
		"created_ms": 1700000000000, "turn": 0,
	}
	if state != "" {
		t["status"] = map[string]any{"state": state}
		t["status_ms"] = 1700000005000
		t["reported"] = true
	}
	return t
}

// recv waits for one event on a subscriber channel.
func recv(t *testing.T, ch <-chan proto.Event) proto.Event {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("watch channel closed")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event within 5s")
	}
	return proto.Event{}
}

// A status frame becomes a status event for that terminal, with the transition
// spelled out the same way the TUI adapter spells it.
func TestWatchMapsStatusToASessionStatusEvent(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	// The subscribe snapshot seeds the status, so the first pushed change has a
	// real left half instead of "unknown".
	if n := w.core.Push("event", map[string]any{
		"data": map[string]any{"records": map[string]any{}, "reported": true, "status": map[string]any{"state": "done"}},
		"seq":  2, "terminal": "t1", "type": "status",
	}); n != 1 {
		t.Fatalf("push reached %d streams, want 1", n)
	}

	ev := recv(t, ch)
	if ev.Type != proto.EventStatus {
		t.Fatalf("type = %q, want status", ev.Type)
	}
	if ev.SessionID != "t1" {
		t.Fatalf("session = %q, want t1", ev.SessionID)
	}
	if ev.Text != "working→done" {
		t.Fatalf("text = %q, want working→done", ev.Text)
	}
	if ev.Timestamp.IsZero() {
		t.Fatal("timestamp is zero: a pushed status is a moment in time")
	}
}

// A program that stops reporting has no status any more, and "unknown" is the
// honest word for it — not "idle", which would claim it is doing nothing.
func TestWatchClearedStatusIsUnknownNotIdle(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	w.core.Push("event", map[string]any{
		"data": map[string]any{"records": map[string]any{}, "reported": true, "status": nil},
		"seq":  2, "terminal": "t1", "type": "status",
	})
	ev := recv(t, ch)
	if ev.Text != "working→unknown" {
		t.Fatalf("text = %q, want working→unknown", ev.Text)
	}
}

// `turn` is the core's only turn boundary: it goes up each time the status
// leaves working, and it repeats the state word the `status` frame before it
// already carried. Mapping it to a second *status* would claim a transition
// that did not happen ("blocked→blocked") and — because a client reads any
// status as "a turn started" — leave the turn running for ever. It is the
// turn's end, in the core's own words.
func TestWatchMapsTurnToTheEndOfTheTurn(t *testing.T) {
	a, w := newWatchCore(t, live("t2", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	w.core.Push("event", map[string]any{
		"data": map[string]any{"state": "blocked", "turn": 1},
		"seq":  2, "terminal": "t2", "type": "turn",
	})
	ev := recv(t, ch)
	if ev.Type != proto.EventTurnResult {
		t.Fatalf("type = %q, want result: a turn frame ends a turn, it does not repeat the status", ev.Type)
	}
	if ev.SessionID != "t2" {
		t.Fatalf("session = %q, want t2", ev.SessionID)
	}
	// The core's own words, not roost's: its state word and its counter.
	if ev.Text != "turn 1 ended (blocked)" {
		t.Fatalf("text = %q, want turn 1 ended (blocked)", ev.Text)
	}
}

// The status frame and the turn frame that follows it carry the same state word.
// Only the first is a status change; the second is the end of the turn. Emitting
// both as statuses is the bug this pins: it produced a "idle→idle" transition
// that no program ever reported (measured, docs/M188-C7.md §2).
func TestWatchStatusThenTurnIsOneChangeAndOneEnd(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	// The measured pair, in order, exactly as hc 0.1.21 sends it.
	w.core.Push("event", map[string]any{
		"data": map[string]any{"records": map[string]any{}, "reported": true,
			"status": map[string]any{"state": "idle"}},
		"seq": 8, "terminal": "t1", "type": "status",
	})
	w.core.Push("event", map[string]any{
		"data": map[string]any{"state": "idle", "turn": 2},
		"seq":  9, "terminal": "t1", "type": "turn",
	})

	first := recv(t, ch)
	if first.Type != proto.EventStatus || first.Text != "working→idle" {
		t.Fatalf("first = %+v, want status working→idle", first)
	}
	second := recv(t, ch)
	if second.Type != proto.EventTurnResult {
		t.Fatalf("second = %+v, want the turn's end", second)
	}
	if second.Text != "turn 2 ended (idle)" {
		t.Fatalf("second text = %q", second.Text)
	}

	// And List() believes the turn frame: it is still the newest word roost has.
	rows, err := a.List(ctx, agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != proto.StatusIdle {
		t.Fatalf("rows = %+v, want one idle terminal", rows)
	}
}

// A finished terminal becomes a one-line meta event, and its cached status is
// dropped: the record dies with the program, so a reused address must not
// inherit it.
func TestWatchFinishedTerminalForgetsItsStatus(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	w.core.Push("event", map[string]any{
		"data": map[string]any{"exit_code": 0, "reason": "exited"},
		"seq":  2, "terminal": "t1", "type": "finished",
	})
	ev := recv(t, ch)
	if ev.Type != proto.EventMeta || ev.Text != "terminal finished" {
		t.Fatalf("event = %+v, want meta \"terminal finished\"", ev)
	}
	a.wmu.Lock()
	_, cached := a.status["t1"]
	a.wmu.Unlock()
	if cached {
		t.Fatal("cached status survived the terminal: a dead terminal must not report a live state")
	}
}

// A pushed status is newer than a list answer that was in flight when it
// arrived, so List reports the pushed one until the stream is re-established.
func TestListPrefersThePushedStatusOverAStaleList(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	w.core.Push("event", map[string]any{
		"data": map[string]any{"reported": true, "status": map[string]any{"state": "blocked"}},
		"seq":  2, "terminal": "t1", "type": "status",
	})
	// Subscribe before Push: a second Watch after the push may miss the event.
	recv(t, ch) // drain the fan-out so the map is written

	// The core's own list still says working: the frame is newer.
	w.terminals = []map[string]any{live("t1", "working")}
	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %v, want one", sessions)
	}
	if sessions[0].Status != proto.StatusBlocked {
		t.Fatalf("status = %q, want blocked (the push wins over the stale list)", sessions[0].Status)
	}
}

// ch0 borrows a fresh subscriber for a test that needs to drain events.
func ch0(t *testing.T, a *Adapter) <-chan proto.Event {
	t.Helper()
	ch, err := a.Watch(context.Background())
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	return ch
}

// A subscriber that fell behind is told the stream gapped, and the snapshot that
// came with the notice becomes the truth again.
func TestWatchMissedAnnouncesTheGapAndReseeds(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	// The subscriber fell behind: the core hands over the world again.
	w.core.Push("missed", map[string]any{
		"seq":       2901,
		"terminals": []any{live("t1", "blocked")},
	})
	ev := recv(t, ch)
	if ev.Type != proto.EventMeta || ev.Text != "resubscribed" {
		t.Fatalf("event = %+v, want meta \"resubscribed\"", ev)
	}
	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %v, want one", sessions)
	}
}

// Two subscribers share one upstream connection: N SSE clients must not mean N
// sockets to the core.
func TestWatchFansOutToOneSubscription(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	second, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if n := w.core.Streams(); n != 1 {
		t.Fatalf("streams = %d, want 1 shared subscription", n)
	}
	w.core.Push("event", map[string]any{
		"data": map[string]any{"reported": true, "status": map[string]any{"state": "done"}},
		"seq":  2, "terminal": "t1", "type": "status",
	})
	if ev := recv(t, first); ev.SessionID != "t1" {
		t.Fatalf("first subscriber got %+v", ev)
	}
	if ev := recv(t, second); ev.SessionID != "t1" {
		t.Fatalf("second subscriber got %+v", ev)
	}
	// And the subscribe frame really was sent once.
	frames := 0
	for _, f := range w.core.Frames() {
		if contains(f, "events.subscribe") {
			frames++
		}
	}
	if frames != 1 {
		t.Fatalf("subscribe frames = %d, want 1", frames)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || len(s) >= len(sub) && (s[:len(sub)] == sub || contains(s[1:], sub))
}

// Heartbeats keep the stream alive; they are not news, so they must not reach a
// client that would render every event as a line.
func TestWatchDropsHeartbeatsButCountsThem(t *testing.T) {
	a, w := newWatchCore(t, live("t1", "working"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	w.core.Push("heartbeat", map[string]any{"seq": 2})
	// A status frame after it is the proof that the heartbeat was consumed rather
	// than left in front of the queue.
	w.core.Push("event", map[string]any{
		"data": map[string]any{"reported": true, "status": map[string]any{"state": "done"}},
		"seq":  3, "terminal": "t1", "type": "status",
	})
	ev := recv(t, ch)
	if ev.Type != proto.EventStatus {
		t.Fatalf("first event = %+v, want the status, not the heartbeat", ev)
	}
	counted := false
	for _, line := range a.ObservedEvents() {
		if line == "heartbeat ×1" {
			counted = true
		}
	}
	if !counted {
		t.Fatalf("observed = %v, want heartbeat counted", a.ObservedEvents())
	}
}

// The capability bit is the client's only way to know it may open a stream.
func TestCapabilitiesAdvertiseWatch(t *testing.T) {
	a, _ := newWatchCore(t)
	if a.Capabilities()&agent.CapWatch == 0 {
		t.Fatalf("capabilities = %v, want watch in it", a.Capabilities())
	}
}

// A core that is not running cannot push, and Watch says so instead of handing
// back a channel that never speaks.
func TestWatchWithoutACoreFails(t *testing.T) {
	a, err := Open(hctest.ErrNoSocket(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	ch, err := a.Watch(context.Background())
	if err == nil {
		t.Fatal("Watch succeeded with no core")
	}
	if ch != nil {
		t.Fatal("Watch returned a channel together with an error")
	}
}

// Closing the adapter ends the stream: a hub shutdown must not leave a
// subscriber blocked on a channel nobody will ever write to again.
func TestCloseEndsTheWatch(t *testing.T) {
	a, _ := newWatchCore(t, live("t1", "working"))
	ctx := context.Background()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("got an event after Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("channel still open 5s after Close")
	}
}
