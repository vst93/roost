package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- fake herdr subscription server --------------------------------------

// streamReq is one request frame the fake received.
type streamReq struct {
	ID     string
	Method string
	Params json.RawMessage
}

// streamOpts tweaks the fake's behaviour for one test.
type streamOpts struct {
	// noAck makes events.subscribe answer with nothing, so the handler can
	// write its own (error) frame instead of the acknowledgement.
	noAck bool
}

// fakeStream speaks both halves of the measured protocol: request/response
// (answer one frame, then close) and the streaming events.subscribe (answer
// once with subscription_started, then keep writing envelopes with no id).
type fakeStream struct {
	path string
	opts *streamOpts
	// handle serves one connection. sub is 1 for the first subscription
	// connection, 2 for the second, …; 0 for a request/response connection.
	handle func(nc net.Conn, req streamReq, sub int)

	mu     sync.Mutex
	frames []string
	subs   int
	conns  []net.Conn
}

func startFakeStream(t *testing.T, opts *streamOpts, handle func(nc net.Conn, req streamReq, sub int)) *fakeStream {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	if opts == nil {
		opts = &streamOpts{}
	}
	s := &fakeStream{path: path, opts: opts, handle: handle}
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
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				_ = json.Unmarshal(line, &req)
				id := ""
				_ = json.Unmarshal(req.ID, &id)
				sr := streamReq{ID: id, Method: req.Method, Params: req.Params}
				sub := 0
				if req.Method == "events.subscribe" {
					s.mu.Lock()
					s.subs++
					sub = s.subs
					s.mu.Unlock()
					if !s.opts.noAck {
						ack, _ := json.Marshal(map[string]any{
							"id":     id,
							"result": map[string]any{"type": "subscription_started"},
						})
						if _, err := nc.Write(append(ack, '\n')); err != nil {
							return
						}
					}
				}
				s.handle(nc, sr, sub)
			}(nc)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		s.closeAll()
		wg.Wait()
	})
	return s
}

func (s *fakeStream) track(nc net.Conn) {
	s.mu.Lock()
	s.conns = append(s.conns, nc)
	s.mu.Unlock()
}

func (s *fakeStream) closeAll() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, nc := range conns {
		_ = nc.Close()
	}
}

func (s *fakeStream) record(frame string) {
	s.mu.Lock()
	s.frames = append(s.frames, frame)
	s.mu.Unlock()
}

func (s *fakeStream) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.frames))
	copy(out, s.frames)
	return out
}

// subscribeParamsOf returns the decoded params of the nth subscribe frame.
func (s *fakeStream) subscribeParamsOf(t *testing.T, n int) subscribeParams {
	t.Helper()
	var seen int
	for _, frame := range s.seen() {
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(frame), &req); err != nil {
			t.Fatalf("bad frame %q: %v", frame, err)
		}
		if req.Method != "events.subscribe" {
			continue
		}
		seen++
		if seen != n {
			continue
		}
		var p subscribeParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			t.Fatalf("bad params %s: %v", req.Params, err)
		}
		return p
	}
	t.Fatalf("no subscribe frame #%d (frames: %v)", n, s.seen())
	return subscribeParams{}
}

// replyAgentList answers agent.list with the given pane ids.
func replyAgentList(nc net.Conn, req streamReq, panes ...string) {
	agents := make([]string, 0, len(panes))
	for _, p := range panes {
		agents = append(agents, fmt.Sprintf(`{"pane_id":%q,"workspace_id":"w3B","agent_status":"idle"}`, p))
	}
	out, _ := json.Marshal(map[string]any{
		"id":     req.ID,
		"result": map[string]any{"type": "agent_list", "agents": json.RawMessage("[" + strings.Join(agents, ",") + "]")},
	})
	_, _ = nc.Write(append(out, '\n'))
}

// writeEvent writes one subscription envelope.
func writeEvent(nc net.Conn, name, data string) {
	if data == "" {
		data = "{}"
	}
	_, _ = io.WriteString(nc, `{"event":"`+name+`","data":`+data+"}\n")
}

// nextEvent reads one event with a bound, failing the test on timeout.
func nextEvent(t *testing.T, ch <-chan Event, timeout time.Duration) (Event, bool) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-time.After(timeout):
		t.Fatalf("no event within %s", timeout)
		return Event{}, false
	}
}

// --- tests ---------------------------------------------------------------

// Three event frames in, three out, and the pane-scoped method is expanded over
// the panes agent.list reports (herdr refuses a wildcard).
func TestSubscribeStreamsEvents(t *testing.T) {
	srv := startFakeStream(t, nil, func(nc net.Conn, req streamReq, sub int) {
		switch req.Method {
		case "agent.list":
			replyAgentList(nc, req, "w3B:p1", "w3E:p1")
		case "events.subscribe":
			writeEvent(nc, "pane.agent_status_changed", `{"pane_id":"w3B:p1","workspace_id":"w3B","agent_status":"working"}`)
			writeEvent(nc, "pane.closed", `{"pane_id":"w3B:p1"}`)
			writeEvent(nc, "layout.updated", `{}`)
			_, _ = io.Copy(io.Discard, nc) // stay subscribed until the client leaves
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := NewClient(srv.path).Subscribe(ctx, []string{"pane.agent_status_changed", "pane.closed"})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	ev, ok := nextEvent(t, ch, 3*time.Second)
	if !ok || ev.Type != "pane.agent_status_changed" || ev.PaneID() != "w3B:p1" {
		t.Fatalf("first event = %+v (ok=%v)", ev, ok)
	}
	var status struct {
		AgentStatus string `json:"agent_status"`
	}
	if err := ev.Decode(&status); err != nil || status.AgentStatus != "working" {
		t.Fatalf("payload not preserved: %v (%s)", err, ev.Data)
	}
	if ev, _ := nextEvent(t, ch, 3*time.Second); ev.Type != "pane.closed" || ev.PaneID() != "w3B:p1" {
		t.Fatalf("second event = %+v", ev)
	}
	if ev, _ := nextEvent(t, ch, 3*time.Second); ev.Type != "layout.updated" {
		t.Fatalf("third event = %+v", ev)
	}

	// The subscription frame: pane-scoped types expanded per pane, the other
	// type once.
	params := srv.subscribeParamsOf(t, 1)
	got := make([]string, 0, len(params.Subscriptions))
	for _, s := range params.Subscriptions {
		if s.PaneID == "" {
			got = append(got, s.Type)
		} else {
			got = append(got, s.Type+"@"+s.PaneID)
		}
	}
	want := []string{"pane.agent_status_changed@w3B:p1", "pane.agent_status_changed@w3E:p1", "pane.closed"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("subscriptions = %v, want %v", got, want)
	}

	// Cancelling closes the channel (and the connection).
	cancel()
	select {
	case _, open := <-ch:
		for open {
			_, open = <-ch
		}
	case <-time.After(3 * time.Second):
		t.Fatal("channel not closed after cancel")
	}
}

// A dropped connection is re-subscribed once with backoff, and the gap is
// announced as a meta "resubscribed" event on the same channel.
func TestSubscribeReconnects(t *testing.T) {
	var subs int
	var mu sync.Mutex
	srv := startFakeStream(t, nil, func(nc net.Conn, req streamReq, sub int) {
		switch req.Method {
		case "agent.list":
			replyAgentList(nc, req, "w3B:p1")
		case "events.subscribe":
			mu.Lock()
			subs++
			n := subs
			mu.Unlock()
			if n == 1 {
				writeEvent(nc, "pane.agent_status_changed", `{"pane_id":"w3B:p1","agent_status":"working"}`)
				return // the server drops the connection
			}
			writeEvent(nc, "pane.agent_status_changed", `{"pane_id":"w3B:p1","agent_status":"done"}`)
			_, _ = io.Copy(io.Discard, nc)
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := NewClient(srv.path).Subscribe(ctx, []string{"pane.agent_status_changed"})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if ev, _ := nextEvent(t, ch, 3*time.Second); ev.Type != "pane.agent_status_changed" {
		t.Fatalf("first event = %+v", ev)
	}

	// 250 ms backoff, so a 5 s budget is generous without being slow.
	ev, _ := nextEvent(t, ch, 5*time.Second)
	if ev.Type != "meta" || ev.Text != MetaResubscribed {
		t.Fatalf("after reconnect got %+v, want meta/resubscribed", ev)
	}
	if ev, _ := nextEvent(t, ch, 3*time.Second); ev.Type != "pane.agent_status_changed" {
		t.Fatalf("event after reconnect = %+v", ev)
	}

	// The pane set is re-read on every attempt: the second subscribe frame is
	// expanded again, not replayed.
	params := srv.subscribeParamsOf(t, 2)
	if len(params.Subscriptions) != 1 || params.Subscriptions[0].PaneID != "w3B:p1" {
		t.Fatalf("second subscribe = %+v", params.Subscriptions)
	}
}

// A refusal is herdr's own words, not a silent timeout.
func TestSubscribeAckError(t *testing.T) {
	srv := startFakeStream(t, &streamOpts{noAck: true}, func(nc net.Conn, req streamReq, sub int) {
		if req.Method == "agent.list" {
			replyAgentList(nc, req, "w3B:p1")
			return
		}
		_, _ = io.WriteString(nc, `{"id":"`+req.ID+`","error":{"code":"pane_not_found","message":"pane w3B:p1 not found"}}`+"\n")
	})

	_, err := NewClient(srv.path).Subscribe(context.Background(), []string{"pane.agent_status_changed"})
	if err == nil {
		t.Fatal("want an error for a rejected subscription")
	}
	if !strings.Contains(err.Error(), "pane_not_found") {
		t.Fatalf("error = %v, want herdr's code", err)
	}
}

// No pane to attach a pane-scoped subscription to is an error before any
// subscribe frame is sent (herdr would reject it anyway).
func TestSubscribeNoPaneForPaneScopedMethod(t *testing.T) {
	srv := startFakeStream(t, nil, func(nc net.Conn, req streamReq, sub int) {
		replyAgentList(nc, req) // no panes
	})
	_, err := NewClient(srv.path).Subscribe(context.Background(), []string{"pane.agent_status_changed"})
	if err == nil || !strings.Contains(err.Error(), "nothing to subscribe") {
		t.Fatalf("error = %v", err)
	}
}

// Empty and duplicate method lists are cleaned up, not sent as-is.
func TestSubscribeNormalizesMethods(t *testing.T) {
	srv := startFakeStream(t, nil, func(nc net.Conn, req streamReq, sub int) {
		switch req.Method {
		case "agent.list":
			replyAgentList(nc, req, "w3B:p1")
		case "events.subscribe":
			_, _ = io.Copy(io.Discard, nc)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := NewClient(srv.path).Subscribe(ctx, []string{"pane.closed", " ", "pane.closed"}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	params := srv.subscribeParamsOf(t, 1)
	if len(params.Subscriptions) != 1 || params.Subscriptions[0].Type != "pane.closed" {
		t.Fatalf("subscriptions = %+v", params.Subscriptions)
	}

	if _, err := NewClient(srv.path).Subscribe(ctx, nil); err == nil {
		t.Fatal("want an error for an empty method list")
	}
}

// The backoff is exponential and capped at 30 s (the spec's ceiling).
func TestBackoffDelay(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{0, 250 * time.Millisecond},
		{1, 500 * time.Millisecond},
		{2, time.Second},
		{7, reconnectMax}, // 250ms<<7 = 32s, above the cap
		{40, reconnectMax},
	}
	for _, c := range cases {
		got := backoffDelay(c.attempt)
		want := c.want
		if want > reconnectMax {
			want = reconnectMax
		}
		if got != want {
			t.Errorf("backoffDelay(%d) = %s, want %s", c.attempt, got, want)
		}
	}
}

// A subscription must not leak its reader goroutine when the caller cancels.
func TestSubscribeGoroutinesExit(t *testing.T) {
	srv := startFakeStream(t, nil, func(nc net.Conn, req streamReq, sub int) {
		switch req.Method {
		case "agent.list":
			replyAgentList(nc, req, "w3B:p1")
		case "events.subscribe":
			_, _ = io.Copy(io.Discard, nc)
		}
	})
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := NewClient(srv.path).Subscribe(ctx, []string{"pane.closed"}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines did not return to %d (now %d)", before, runtime.NumGoroutine())
}
