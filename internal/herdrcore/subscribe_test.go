package herdrcore

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/herdrcore/hctest"
)

// next waits for one notification, failing the test if none arrives. Every test
// here has a deadline: a subscription that never speaks is the bug this file
// exists to catch, and a hanging test says nothing about it.
func next(t *testing.T, ch <-chan Notification) Notification {
	t.Helper()
	select {
	case n, ok := <-ch:
		if !ok {
			t.Fatal("notification channel closed")
		}
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("no notification within 5s")
	}
	return Notification{}
}

// silent waits to be sure nothing arrives.
func silent(t *testing.T, ch <-chan Notification, d time.Duration) {
	t.Helper()
	select {
	case n := <-ch:
		t.Fatalf("unexpected notification %s: %s", n.Method, n.Params)
	case <-time.After(d):
	}
}

// A subscription gets the core's own snapshot answer and then the frames the
// core pushes, unparsed: this package does not decide what a notification means.
func TestSubscribeDeliversSnapshotAndNotifications(t *testing.T) {
	core := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		if method != "events.subscribe" {
			return nil, &hctest.Error{Code: -32601, Message: "unknown method", Kind: "unknown_method"}
		}
		// The measured answer shape (docs/M186-C5.md §2.2): plain mode reports a
		// null channel, which is the core's way of saying "this connection now
		// carries only notifications".
		return hctest.Stream{Result: map[string]any{
			"channel": nil,
			"seq":     11,
			"terminals": []any{map[string]any{
				"address": "t1", "state": "live",
				"status": map[string]any{"state": "working"},
			}},
		}}, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, snap, err := Subscribe(ctx, core.Path, "events.subscribe", struct{}{})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if snap.Seq != 11 {
		t.Fatalf("snapshot seq = %d, want 11", snap.Seq)
	}
	if !strings.Contains(string(snap.Terminals), `"t1"`) {
		t.Fatalf("snapshot terminals = %s, want the t1 record", snap.Terminals)
	}

	frame := map[string]any{"data": map[string]any{"status": map[string]any{"state": "blocked"}}, "seq": 12, "terminal": "t1", "type": "status"}
	if n := core.Push("event", frame); n != 1 {
		t.Fatalf("Push reached %d streams, want 1", n)
	}
	n := next(t, sub.C())
	if n.Method != "event" {
		t.Fatalf("method = %q, want event", n.Method)
	}
	var got struct {
		Terminal string `json:"terminal"`
		Type     string `json:"type"`
	}
	if err := json.Unmarshal(n.Params, &got); err != nil {
		t.Fatalf("params: %v", err)
	}
	if got.Terminal != "t1" || got.Type != "status" {
		t.Fatalf("params = %+v, want t1/status", got)
	}
}

// The subscribe request is the one the core documents, sent verbatim: a client
// that renamed the method would work against the fake and fail against hc.
func TestSubscribeSendsTheDocumentedFrame(t *testing.T) {
	core := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		return hctest.Stream{Result: map[string]any{"channel": nil, "seq": 0, "terminals": []any{}}}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, _, err := Subscribe(ctx, core.Path, "events.subscribe", struct{}{}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	frames := core.Frames()
	if len(frames) != 1 {
		t.Fatalf("frames = %v, want one", frames)
	}
	if !strings.Contains(frames[0], `"method":"events.subscribe"`) || !strings.Contains(frames[0], `"id":"sub1"`) {
		t.Fatalf("subscribe frame = %s", frames[0])
	}
}

// A refused subscribe is the core saying no, and it must reach the caller as an
// RPC error with the core's own kind — not as a stream that silently never
// speaks.
func TestSubscribeRefusedIsRPCErrorWithKind(t *testing.T) {
	core := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		return nil, &hctest.Error{Code: -32601, Message: `unknown method "events.subscribe"`, Kind: "unknown_method", Hint: "see `hc schema`"}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, _, err := Subscribe(ctx, core.Path, "events.subscribe", struct{}{})
	if err == nil {
		t.Fatal("Subscribe succeeded against a refusing core")
	}
	if KindOf(err) != "unknown_method" {
		t.Fatalf("kind = %q, want unknown_method (err: %v)", KindOf(err), err)
	}
	// The core's one-line fix survives as its own field, not as prose the caller
	// would have to parse out of the message.
	if HintOf(err) != "see `hc schema`" {
		t.Fatalf("hint = %q, want the core's own", HintOf(err))
	}
}

// A core that accepts the socket and never answers the subscribe must not leave
// a caller waiting forever.
func TestSubscribeNoAnswerTimesOut(t *testing.T) {
	old := ackTimeout
	ackTimeout = 300 * time.Millisecond
	t.Cleanup(func() { ackTimeout = old })

	path := hctest.Silent(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	_, _, err := Subscribe(ctx, path, "events.subscribe", struct{}{})
	if err == nil {
		t.Fatal("Subscribe succeeded against a core that never answered")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("timed out after %s, want about 300ms", d)
	}
}

// No socket is the normal "core is not running" state, and it says what to do.
func TestSubscribeWithoutACoreIsUnavailableWithTheFix(t *testing.T) {
	_, _, err := Subscribe(context.Background(), hctest.ErrNoSocket(t), "events.subscribe", struct{}{})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if !strings.Contains(err.Error(), "hc server start") {
		t.Fatalf("err = %v, want the start command in it", err)
	}
}

// A dropped connection is re-established and announced: a client has to be able
// to tell "nothing happened" from "you missed some frames".
func TestSubscribeReconnectsAndAnnouncesTheGap(t *testing.T) {
	core := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		return hctest.Stream{Result: map[string]any{
			"channel": nil, "seq": 3,
			"terminals": []any{map[string]any{"address": "t9", "state": "live"}},
		}}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, _, err := Subscribe(ctx, core.Path, "events.subscribe", struct{}{})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	core.CloseStreams()

	n := next(t, sub.C())
	if n.Method != MethodResubscribed {
		t.Fatalf("first notification after a drop = %q, want %q", n.Method, MethodResubscribed)
	}
	if !strings.Contains(string(n.Params), `"t9"`) {
		t.Fatalf("resubscribed params = %s, want the fresh snapshot", n.Params)
	}

	// And the re-subscription really happened on the wire: the core saw a second
	// subscribe frame, not just a reconnect.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(core.Frames()) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if frames := core.Frames(); len(frames) != 2 || !strings.Contains(frames[1], "events.subscribe") {
		t.Fatalf("frames = %v, want a second events.subscribe", frames)
	}

	// The new connection is a live stream again.
	if got := core.Push("heartbeat", map[string]any{"seq": 4}); got != 1 {
		t.Fatalf("push after resubscribe reached %d streams, want 1", got)
	}
	if n := next(t, sub.C()); n.Method != "heartbeat" {
		t.Fatalf("method = %q, want heartbeat", n.Method)
	}
}

// Killing the context ends the subscription and closes the channel, so a hub
// shutting down does not leave a reader blocked forever.
func TestSubscribeStopsWithTheContext(t *testing.T) {
	core := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		return hctest.Stream{Result: map[string]any{"channel": nil, "seq": 0, "terminals": []any{}}}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	sub, _, err := Subscribe(ctx, core.Path, "events.subscribe", struct{}{})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	cancel()
	select {
	case _, ok := <-sub.C():
		if ok {
			t.Fatal("got a notification after cancel")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("channel still open 3s after cancel")
	}
}

// Notifications the core sends before its own answer are real events: dropping
// them because of arrival order would lose the first thing that happened.
func TestSubscribeKeepsFramesThatArriveBeforeTheAnswer(t *testing.T) {
	path := t.TempDir() + "/core.sock"
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		buf := make([]byte, 256)
		_, _ = nc.Read(buf) // the subscribe frame
		// A notification, then the answer: the core is allowed to do this, and
		// the order is not something a client can demand.
		_, _ = nc.Write([]byte(`{"jsonrpc":"2.0","method":"event","params":{"terminal":"t2","type":"created","seq":1,"data":{}}}` + "\n"))
		_, _ = nc.Write([]byte(`{"jsonrpc":"2.0","id":"sub1","result":{"channel":null,"seq":1,"terminals":[]}}` + "\n"))
		<-time.After(2 * time.Second)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, _, err := Subscribe(ctx, path, "events.subscribe", struct{}{})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	n := next(t, sub.C())
	if n.Method != "event" || !strings.Contains(string(n.Params), `"t2"`) {
		t.Fatalf("first notification = %s %s, want the early event about t2", n.Method, n.Params)
	}
}
