package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// --- fake herdr socket with a push side ----------------------------------

// watchFake serves `agent.list` (request/response, one frame) and
// `events.subscribe` (ack, then a stream). It is the M6-H3 shape: the same
// socket, two very different conversations.
type watchFake struct {
	path string
	// agents is the raw `agents` array returned by agent.list. It stays the
	// same on every call, so a test can prove that List() reports the pushed
	// status rather than the (stale) list answer.
	agents string
	// onSubscribe, when set, takes over the nth subscription connection and
	// returns whether the shared push loop should run afterwards.
	onSubscribe func(n int, nc net.Conn) bool
	// push carries raw frames to the active subscription connection.
	push chan string

	mu       sync.Mutex
	frames   []string
	subs     int
	lists    int
	conns    []net.Conn
	stopPush chan struct{}
}

func startWatchFake(t *testing.T, agents string, onSubscribe func(n int, nc net.Conn) bool) *watchFake {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	s := &watchFake{
		path:        path,
		agents:      agents,
		onSubscribe: onSubscribe,
		push:        make(chan string, 16),
		stopPush:    make(chan struct{}),
	}
	var wg sync.WaitGroup
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			s.track(nc)
			wg.Add(1)
			go func(nc net.Conn) {
				defer wg.Done()
				defer nc.Close()
				line, err := bufio.NewReader(nc).ReadBytes('\n')
				if len(line) == 0 && err != nil {
					return
				}
				s.record(strings.TrimSpace(string(line)))
				var req struct {
					ID     string          `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				_ = json.Unmarshal(line, &req)
				switch req.Method {
				case "agent.list":
					s.mu.Lock()
					s.lists++
					s.mu.Unlock()
					out, _ := json.Marshal(map[string]any{
						"id":     req.ID,
						"result": map[string]any{"type": "agent_list", "agents": json.RawMessage(s.agents)},
					})
					_, _ = nc.Write(append(out, '\n'))
				case "events.subscribe":
					s.mu.Lock()
					s.subs++
					n := s.subs
					s.mu.Unlock()
					ack, _ := json.Marshal(map[string]any{
						"id":     req.ID,
						"result": map[string]any{"type": "subscription_started"},
					})
					if _, err := nc.Write(append(ack, '\n')); err != nil {
						return
					}
					if s.onSubscribe != nil && !s.onSubscribe(n, nc) {
						return
					}
					// Notice the client hanging up, so this goroutine ends with
					// the connection instead of waiting for the next push.
					gone := make(chan struct{})
					go func() {
						_, _ = io.Copy(io.Discard, nc)
						close(gone)
					}()
					for {
						select {
						case frame := <-s.push:
							if _, err := io.WriteString(nc, frame); err != nil {
								return
							}
						case <-gone:
							return
						case <-s.stopPush:
							return
						}
					}
				default:
					out, _ := json.Marshal(map[string]any{
						"id":    req.ID,
						"error": map[string]any{"code": "invalid_request", "message": "unexpected " + req.Method},
					})
					_, _ = nc.Write(append(out, '\n'))
				}
			}(nc)
		}
	}()
	t.Cleanup(func() {
		close(s.stopPush)
		ln.Close()
		s.closeAll()
		wg.Wait()
	})
	return s
}

func (s *watchFake) track(nc net.Conn) {
	s.mu.Lock()
	s.conns = append(s.conns, nc)
	s.mu.Unlock()
}

func (s *watchFake) closeAll() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, nc := range conns {
		_ = nc.Close()
	}
}

func (s *watchFake) record(frame string) {
	s.mu.Lock()
	s.frames = append(s.frames, frame)
	s.mu.Unlock()
}

func (s *watchFake) counts() (subs, lists int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subs, s.lists
}

// pushFrame queues one raw event envelope for the active subscription.
func (s *watchFake) pushFrame(name, data string) {
	if data == "" {
		data = "{}"
	}
	s.push <- `{"event":"` + name + `","data":` + data + "}\n"
}

// newWatchAdapter points the adapter at the fake socket. No CLI is needed:
// Watch refuses to fall back to the CLI at all (there is no push channel there).
func newWatchAdapter(t *testing.T, srv *watchFake) *Adapter {
	t.Helper()
	t.Setenv("HERDR_SOCKET_PATH", srv.path)
	bin, err := filepath.Abs("testdata/fake-herdr.sh")
	if err != nil {
		t.Fatalf("abs fake-herdr: %v", err)
	}
	t.Setenv("FAKE_HERDR_CALLS", filepath.Join(t.TempDir(), "cli-calls"))
	return &Adapter{BinPath: bin}
}

// recvEvent reads one proto event with a bound.
func recvEvent(t *testing.T, ch <-chan proto.Event, timeout time.Duration) proto.Event {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("watch channel closed")
		}
		return ev
	case <-time.After(timeout):
		t.Fatalf("no event within %s", timeout)
		return proto.Event{}
	}
}

// --- ① the mapping -------------------------------------------------------

// A status push is mapped to one proto status event, a pane close to one meta
// event, and an event roost has no mapping for is ignored (but counted). The
// pushed status is what List() reports next, even though the list answer is
// still the old one.
func TestWatchMapsStatusAndClosed(t *testing.T) {
	agents := "[" + agentJSON("pi", "idle", "w3B:p1", "/tmp/roost-probe", "π - roost-probe", "herdr:pi", "path", "/tmp/probe.jsonl", 74) + "]"
	srv := startWatchFake(t, agents, nil)
	a := newWatchAdapter(t, srv)
	defer a.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Seed the cache the way a UI does: list once, then subscribe.
	before, err := a.List(ctx, agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(before) != 1 || before[0].Status != proto.StatusIdle {
		t.Fatalf("seed list = %+v", before)
	}

	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	srv.pushFrame("pane.agent_status_changed", `{"pane_id":"w3B:p1","workspace_id":"w3B","agent_status":"working","agent":"pi"}`)
	ev := recvEvent(t, ch, 3*time.Second)
	if ev.Type != proto.EventStatus || ev.SessionID != "w3B:p1" {
		t.Fatalf("status event = %+v", ev)
	}
	if ev.Text != "idle→working" {
		t.Fatalf("text = %q, want idle→working", ev.Text)
	}
	if ev.Timestamp.IsZero() {
		t.Error("timestamp must be set")
	}

	// The push is the freshest truth: the list answer is still "idle".
	after, err := a.List(ctx, agent.ListOptions{})
	if err != nil {
		t.Fatalf("List after push: %v", err)
	}
	if after[0].Status != proto.StatusWorking {
		t.Fatalf("List after push = %q, want working (the push must not be lost)", after[0].Status)
	}

	srv.pushFrame("pane.closed", `{"pane_id":"w3B:p1"}`)
	closed := recvEvent(t, ch, 3*time.Second)
	if closed.Type != proto.EventMeta || closed.SessionID != "w3B:p1" || closed.Text != "pane closed" {
		t.Fatalf("close event = %+v", closed)
	}

	// An event name roost does not map must not surface as a proto event.
	srv.pushFrame("pane.focused", `{"pane_id":"w3B:p1"}`)
	select {
	case ev := <-ch:
		t.Fatalf("unknown event leaked into the feed: %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}

	observed := strings.Join(a.ObservedEvents(), ",")
	for _, want := range []string{"pane.agent_status_changed ×1", "pane.closed ×1", "pane.focused ×1"} {
		if !strings.Contains(observed, want) {
			t.Errorf("ObservedEvents = %q, want %q", observed, want)
		}
	}
}

// The first status event for a pane roost has never listed says "unknown→…"
// rather than inventing a previous state.
func TestWatchFirstStatusIsUnknownFrom(t *testing.T) {
	agents := "[" + agentJSON("pi", "idle", "w3B:p1", "/tmp/roost-probe", "π", "herdr:pi", "path", "/tmp/probe.jsonl", 1) + "]"
	srv := startWatchFake(t, agents, nil)
	a := newWatchAdapter(t, srv)
	defer a.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	srv.pushFrame("pane.agent_status_changed", `{"pane_id":"w9Z:p1","agent_status":"blocked"}`)
	if ev := recvEvent(t, ch, 3*time.Second); ev.Text != "unknown→blocked" {
		t.Fatalf("text = %q", ev.Text)
	}
}

// A dropped subscription is re-established by the transport and the adapter
// forwards the "resubscribed" notice, so an SSE client sees the gap.
func TestWatchForwardsResubscribed(t *testing.T) {
	agents := "[" + agentJSON("pi", "idle", "w3B:p1", "/tmp/roost-probe", "π", "herdr:pi", "path", "/tmp/probe.jsonl", 1) + "]"
	srv := startWatchFake(t, agents, func(n int, nc net.Conn) bool {
		if n == 1 {
			// Drop the first subscription right after the ack.
			return false
		}
		return true
	})
	a := newWatchAdapter(t, srv)
	defer a.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	ev := recvEvent(t, ch, 5*time.Second)
	if ev.Type != proto.EventMeta || ev.Text != "resubscribed" {
		t.Fatalf("event = %+v, want meta/resubscribed", ev)
	}
	if subs, _ := srv.counts(); subs != 2 {
		t.Fatalf("subscriptions = %d, want 2 (one initial + one reconnect)", subs)
	}
}

// Watch without a socket is an error, not a silent no-op: the hub then keeps the
// heartbeat-only stream and says why.
func TestWatchNeedsSocket(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(t.TempDir(), "no-such.sock"))
	a := &Adapter{BinPath: "herdr"}
	if _, err := a.Watch(context.Background()); err == nil {
		t.Fatal("want an error without a socket")
	}
}

// Nothing outlives the caller: cancelling the subscriber and closing the
// adapter ends every goroutine the watch started.
func TestWatchGoroutinesExit(t *testing.T) {
	agents := "[" + agentJSON("pi", "idle", "w3B:p1", "/tmp/roost-probe", "π", "herdr:pi", "path", "/tmp/probe.jsonl", 1) + "]"
	srv := startWatchFake(t, agents, nil)
	a := newWatchAdapter(t, srv)

	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := a.Watch(ctx)
	if err != nil {
		cancel()
		t.Fatalf("Watch: %v", err)
	}
	// Prove the stream is live before measuring the teardown.
	srv.pushFrame("pane.agent_status_changed", `{"pane_id":"w3B:p1","agent_status":"working"}`)
	recvEvent(t, ch, 3*time.Second)

	cancel()
	_ = a.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before {
			// The channel must also be closed, not merely idle.
			select {
			case _, open := <-ch:
				if open {
					continue
				}
			default:
				t.Fatal("subscriber channel still open")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines did not return to %d (now %d)", before, runtime.NumGoroutine())
}

// A caller that passes a background context still gets its channel closed when
// the adapter closes: the subscriber goroutine waits on the upstream too, so it
// cannot be stranded.
func TestWatchBackgroundCtxEndsOnClose(t *testing.T) {
	agents := "[" + agentJSON("pi", "idle", "w3B:p1", "/tmp/roost-probe", "π", "herdr:pi", "path", "/tmp/probe.jsonl", 1) + "]"
	srv := startWatchFake(t, agents, nil)
	a := newWatchAdapter(t, srv)

	ch, err := a.Watch(context.Background())
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	_ = a.Close()
	select {
	case _, open := <-ch:
		if open {
			t.Fatal("channel still open after Close")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("channel not closed after Close")
	}
}

// Two subscribers share one upstream subscription: a second Watch must not open
// a second socket to herdr.
func TestWatchFansOutOneUpstream(t *testing.T) {
	agents := "[" + agentJSON("pi", "idle", "w3B:p1", "/tmp/roost-probe", "π", "herdr:pi", "path", "/tmp/probe.jsonl", 1) + "]"
	srv := startWatchFake(t, agents, nil)
	a := newWatchAdapter(t, srv)
	defer a.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch1, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch 1: %v", err)
	}
	ch2, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch 2: %v", err)
	}
	srv.pushFrame("pane.agent_status_changed", `{"pane_id":"w3B:p1","agent_status":"working"}`)

	for i, ch := range []<-chan proto.Event{ch1, ch2} {
		ev := recvEvent(t, ch, 3*time.Second)
		if ev.Type != proto.EventStatus || ev.Text != "unknown→working" {
			t.Fatalf("subscriber %d got %+v", i+1, ev)
		}
	}
	if subs, _ := srv.counts(); subs != 1 {
		t.Fatalf("subscriptions = %d, want 1 (one upstream, fanned out)", subs)
	}
}
