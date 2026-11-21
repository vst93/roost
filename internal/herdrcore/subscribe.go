package herdrcore

// The core's push side (milestone C5, docs/M186-C5.md).
//
// `events.subscribe` is not a second kind of request on the multiplexed
// connection: the core answers once with a snapshot and then says that *this
// connection now carries only notifications* (SubscribeResult.channel is null in
// plain mode — measured on hc 0.1.21):
//
//	→ {"jsonrpc":"2.0","id":"sub1","method":"events.subscribe","params":{}}
//	← {"id":"sub1","jsonrpc":"2.0","result":{"channel":null,"seq":11,"terminals":[…]}}
//	← {"jsonrpc":"2.0","method":"event","params":{"data":{…},"seq":12,"terminal":"t1","type":"status"}}
//	← {"jsonrpc":"2.0","method":"heartbeat","params":{"seq":13}}
//	← {"jsonrpc":"2.0","method":"missed","params":{"seq":2901,"terminals":[…]}}
//
// So a subscription owns a connection of its own. Sharing the request/response
// client's socket would silently stop that client from getting answers, which is
// why this file dials its own.
//
// Two facts about `missed`, both measured (docs/M186-C5.md §2.3): it arrives when
// a subscriber falls behind, it carries the same {seq, terminals} snapshot the
// subscribe answer does, and the frames after it are newer than that snapshot.
// roost therefore treats it as "the stream gapped, here is the world again"
// instead of trying to patch the missing events.
//
// Nothing here writes to the core: `events.subscribe` is read-only, and this
// file never calls a method that changes a terminal.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

// ackTimeout bounds the wait for the subscribe answer. A core that accepts the
// socket and then says nothing is not subscribed; the caller gets an error
// instead of a channel that never speaks. It is a var so a test can shorten it
// without waiting fifteen seconds to find out.
var ackTimeout = 15 * time.Second

const (
	// notificationBuffer is the queue between the socket reader and the
	// consumer. A consumer that stops reading loses frames instead of stalling
	// the reader: the subscription has to keep up with the core, not with the
	// slowest client.
	notificationBuffer = 64

	// reconnectBase and reconnectMax bound the one re-subscription loop
	// (250 ms, 500 ms, 1 s, … capped at 30 s).
	reconnectBase = 250 * time.Millisecond
	reconnectMax  = 30 * time.Second
)

// MethodResubscribed is the synthetic notification this transport emits after a
// dropped connection is re-established, and after a `missed` frame. Its Params
// is the fresh snapshot ({seq, terminals}) when the core sent one, so a consumer
// can re-seed from it; it is the same word the TUI transport uses, because
// "the stream gapped, re-read" means the same thing in both runtimes.
const MethodResubscribed = "resubscribed"

// Notification is one frame the core pushed: its method name and its params,
// unparsed. This package does not decide what a notification means.
type Notification struct {
	Method string
	Params json.RawMessage
}

// Subscription is one live `events.subscribe` connection.
type Subscription struct {
	path   string
	method string
	params any

	out chan Notification

	// conn is the connection currently carrying notifications. It is tracked so
	// cancelling the context can close it: a blocked socket read does not notice
	// a cancelled context on its own, and a subscriber that never gets its
	// channel closed is a hub goroutine nobody can stop.
	mu   sync.Mutex
	conn net.Conn
}

// Snapshot is the subscribe answer as it went over the wire: the terminals that
// matched at subscribe time and the sequence number everything after it is
// greater than.
type Snapshot struct {
	Seq       uint64          `json:"seq"`
	Terminals json.RawMessage `json:"terminals"`
}

// Subscribe opens a subscription and returns it once the core has acknowledged.
// The returned channel is closed when ctx ends (or when the core is gone for
// good); a connection that dies *after* startup is not an error, it is retried
// with backoff and announced as a MethodResubscribed notification.
func Subscribe(ctx context.Context, path, method string, params any) (*Subscription, Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, snapshot, early, err := dialSubscribe(ctx, path, method, params)
	if err != nil {
		return nil, Snapshot{}, err
	}
	s := &Subscription{path: path, method: method, params: params, out: make(chan Notification, notificationBuffer)}
	for _, n := range early {
		// Notifications the core sent before its own answer are real events;
		// dropping them because of the order they arrived in would lose the
		// first thing that happened.
		select {
		case s.out <- n:
		default:
		}
	}
	s.track(conn)
	go s.run(ctx, conn)
	return s, snapshot, nil
}

// C is the notification channel. It is never nil and is closed when the
// subscription ends.
func (s *Subscription) C() <-chan Notification { return s.out }

// dialSubscribe dials, sends the subscribe frame and waits for its answer. Any
// notification that arrives before the answer is returned so the caller can
// deliver it once the channel exists.
func dialSubscribe(ctx context.Context, path, method string, params any) (net.Conn, Snapshot, []Notification, error) {
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil, Snapshot{}, nil, fmt.Errorf("%w: dial %s: %v (start it with `hc server start`)", ErrUnavailable, path, err)
	}
	frame, err := json.Marshal(request{JSONRPC: "2.0", ID: "sub1", Method: method, Params: params})
	if err != nil {
		_ = conn.Close()
		return nil, Snapshot{}, nil, fmt.Errorf("herdr-core: %s: encode: %w", method, err)
	}
	if _, err := conn.Write(append(frame, '\n')); err != nil {
		_ = conn.Close()
		return nil, Snapshot{}, nil, fmt.Errorf("%w: writing %s to %s: %v", ErrUnavailable, method, path, err)
	}
	deadline := time.Now().Add(ackTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ack := ackTimeout
	_ = conn.SetReadDeadline(deadline)

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64<<10), maxFrame)
	var early []Notification
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var fr incomingFrame
		if err := json.Unmarshal(line, &fr); err != nil {
			_ = conn.Close()
			return nil, Snapshot{}, nil, fmt.Errorf("%w: unparseable frame from %s: %v", ErrUnavailable, path, err)
		}
		if fr.Method != "" {
			early = append(early, Notification{Method: fr.Method, Params: fr.Params})
			continue
		}
		if fr.ID != "sub1" {
			continue // a stray frame: this connection has one pending request
		}
		if fr.Error != nil {
			_ = conn.Close()
			return nil, Snapshot{}, nil, decodeRPCError(fr.Error)
		}
		var snap Snapshot
		_ = json.Unmarshal(fr.Result, &snap)
		_ = conn.SetReadDeadline(time.Time{})
		return conn, snap, early, nil
	}
	reason := sc.Err()
	_ = conn.Close()
	if reason == nil {
		reason = errors.New("connection closed before the subscribe answer")
	}
	if errors.Is(reason, os.ErrDeadlineExceeded) {
		return nil, Snapshot{}, nil, fmt.Errorf("%w: %s on %s did not answer within %s", ErrUnavailable, method, path, ack)
	}
	return nil, Snapshot{}, nil, fmt.Errorf("%w: %s on %s: %v", ErrUnavailable, method, path, reason)
}

// run owns the connection for the life of the subscription: read, and on a drop
// re-subscribe with backoff. It closes out exactly once.
func (s *Subscription) run(ctx context.Context, conn net.Conn) {
	defer close(s.out)
	// One goroutine owns "the context ended", so every blocking read is
	// interruptible without polling deadlines.
	go func() {
		<-ctx.Done()
		s.trackedClose()
	}()
	for {
		s.read(ctx, conn)
		if ctx.Err() != nil {
			_ = conn.Close()
			return
		}
		_ = conn.Close()
		var snap Snapshot
		var ok bool
		conn, snap, ok = s.reconnect(ctx)
		if !ok {
			return
		}
		payload, _ := json.Marshal(snap)
		select {
		case s.out <- Notification{Method: MethodResubscribed, Params: payload}:
		case <-ctx.Done():
			_ = conn.Close()
			return
		}
	}
}

// reconnect retries the subscription until it succeeds or ctx ends. The third
// return value is false when the subscription must end (ctx done).
func (s *Subscription) reconnect(ctx context.Context) (net.Conn, Snapshot, bool) {
	wait := reconnectBase
	for {
		select {
		case <-ctx.Done():
			return nil, Snapshot{}, false
		case <-time.After(wait):
		}
		conn, snap, early, err := dialSubscribe(ctx, s.path, s.method, s.params)
		if err == nil {
			for _, n := range early {
				select {
				case s.out <- n:
				default:
				}
			}
			s.track(conn)
			return conn, snap, true
		}
		if wait *= 2; wait > reconnectMax {
			wait = reconnectMax
		}
	}
}

// track records the connection notifications arrive on.
func (s *Subscription) track(conn net.Conn) {
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
}

// trackedClose closes the connection a blocked read is sitting on.
func (s *Subscription) trackedClose() {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// read delivers notifications until the connection fails or ctx ends.
func (s *Subscription) read(ctx context.Context, conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64<<10), maxFrame)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var fr incomingFrame
		if err := json.Unmarshal(line, &fr); err != nil {
			return // an unreadable frame is a broken peer, and the loop above re-subscribes
		}
		if fr.Method == "" {
			continue // a response on a notifications-only connection: not ours
		}
		select {
		case s.out <- Notification{Method: fr.Method, Params: fr.Params}:
		case <-ctx.Done():
			return
		}
	}
}

// incomingFrame is every shape the core writes: a response (has id), an error
// (has id + error), a notification (has method).
type incomingFrame struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcErrorWire   `json:"error"`
}
