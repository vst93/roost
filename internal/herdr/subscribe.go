package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Subscription (M6-H3). herdr's socket has a push side: `events.subscribe`
// opens a *streaming* connection that stays open, answers once with
//
//	{"id":"r1","result":{"type":"subscription_started"}}
//
// and then writes one envelope per event, with no id (measured on herdr 0.9.5):
//
//	{"event":"pane.agent_status_changed","data":{"pane_id":"w3B:p1", …}}
//
// The event vocabulary lives in the server's schema (schemas.request.$defs.
// Subscription): 27 names, of which the pane ones that carry a pane_id must be
// subscribed *per pane* — herdr rejects a wildcard:
//
//	{"type":"pane.agent_status_changed"}            -> missing field `pane_id`
//	{"type":"pane.agent_status_changed","pane_id":"*"} -> pane * not found
//
// Subscribe therefore expands a pane-scoped method over the panes `agent.list`
// reports (one read-only call, no new privilege) instead of asking the caller
// to know pane ids. Pane-agnostic methods (`pane.closed`, `pane.created`,
// `layout.updated`, …) are subscribed verbatim.
//
// D0: this file only ever writes `events.subscribe` and reads `agent.list`. It
// sends no keystrokes, creates no pane, changes no layout, and touches no file.
const (
	// subscribeAckTimeout bounds the wait for `subscription_started`. A server
	// that accepts the socket but never acknowledges is not subscribed.
	subscribeAckTimeout = 10 * time.Second

	// reconnectBase and reconnectMax are the exponential backoff bounds for the
	// one re-subscription loop: 250 ms, 500 ms, 1 s, … capped at 30 s.
	reconnectBase = 250 * time.Millisecond
	reconnectMax  = 30 * time.Second

	// eventBuffer is the queue between the socket reader and the consumer. A
	// consumer that stops reading drops events instead of stalling the reader:
	// the subscription must keep up with the server, not with the slowest
	// client.
	eventBuffer = 32
)

// MetaResubscribed is the synthetic event a successful re-subscription emits
// (type "meta", text "resubscribed"). It is emitted after a dropped connection
// is re-established and after a re-subscription forced by a new pane, so a
// consumer can tell "the stream is live again" from "nothing happened".
const MetaResubscribed = "resubscribed"

// paneScoped lists the subscription types herdr refuses without a pane_id. They
// are expanded over the panes in `agent.list`; every other type is subscribed
// once, as-is.
var paneScoped = map[string]bool{
	"pane.agent_status_changed": true,
	"pane.scroll_changed":       true,
	"pane.output_matched":       true,
}

// Event is one frame from a subscription: herdr's envelope, unchanged.
//
// Type is the event name ("pane.agent_status_changed", "pane.closed", …). Data
// is the raw payload, decoded by whoever knows that event's shape. Text is set
// only on the synthetic events this client emits itself (MetaResubscribed), so
// a consumer never has to guess whether a frame came from the server.
type Event struct {
	Type string          `json:"event"`
	Data json.RawMessage `json:"data,omitempty"`
	Text string          `json:"text,omitempty"`
	At   time.Time       `json:"-"`
}

// PaneID extracts the pane an event is about. herdr puts it at data.pane_id for
// the pane events; a pane nested one level deeper (data.pane.pane_id) is also
// accepted so a shape change does not silently lose the pane. Empty means the
// event is not about one pane (layout.updated, the synthetic meta events).
func (e Event) PaneID() string {
	if len(e.Data) == 0 {
		return ""
	}
	var flat struct {
		PaneID string `json:"pane_id"`
		Pane   struct {
			PaneID string `json:"pane_id"`
			ID     string `json:"id"`
		} `json:"pane"`
	}
	if err := json.Unmarshal(e.Data, &flat); err != nil {
		return ""
	}
	switch {
	case flat.PaneID != "":
		return flat.PaneID
	case flat.Pane.PaneID != "":
		return flat.Pane.PaneID
	default:
		return flat.Pane.ID
	}
}

// Decode unmarshals the payload into v.
func (e Event) Decode(v any) error {
	if len(e.Data) == 0 {
		return errors.New("herdr: event has no data")
	}
	return json.Unmarshal(e.Data, v)
}

// Subscribe opens a streaming subscription for the named event types and
// returns the channel they arrive on. The channel is closed when ctx is done;
// it is never closed while events may still be written to it.
//
// The error is only about *starting*: no socket, a rejected subscription, no
// acknowledgement. Once Subscribe returns, a dropped connection is retried in
// the background (exponential backoff, 30 s cap) and each successful
// re-subscription pushes Event{Type:"meta", Text:"resubscribed"} down the same
// channel, so a consumer sees the gap and the recovery without polling.
//
// Cancelling ctx stops the retry loop and closes the channel; the connection is
// closed with it. No goroutine outlives ctx.
func (c *Client) Subscribe(ctx context.Context, methods []string) (<-chan Event, error) {
	if c == nil {
		return nil, fmt.Errorf("%w: nil client", ErrUnavailable)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	clean, err := normalizeMethods(methods)
	if err != nil {
		return nil, err
	}
	paneIDs, err := c.paneIDsFor(ctx, clean)
	if err != nil {
		return nil, err
	}

	conn, err := c.dialRaw(ctx)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(conn, 256<<10)
	if err := c.sendSubscribe(ctx, conn, clean, paneIDs); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := awaitAck(conn, br); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("herdr: events.subscribe: %w", err)
	}

	out := make(chan Event, eventBuffer)
	go c.streamEvents(ctx, conn, br, clean, out)
	return out, nil
}

// normalizeMethods trims, drops empty entries and de-duplicates, so a caller
// can pass a list it built by appending without sending a duplicate
// subscription.
func normalizeMethods(methods []string) ([]string, error) {
	seen := make(map[string]bool, len(methods))
	out := make([]string, 0, len(methods))
	for _, m := range methods {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if strings.ContainsAny(m, "\r\n") {
			return nil, fmt.Errorf("herdr: subscription %q must be one line", truncate(m, 60))
		}
		if seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil, errors.New("herdr: events.subscribe: at least one event type is required")
	}
	return out, nil
}

// needsPanes reports whether any method must be expanded per pane.
func needsPanes(methods []string) bool {
	for _, m := range methods {
		if paneScoped[m] {
			return true
		}
	}
	return false
}

// paneIDsFor reads the pane ids a pane-scoped subscription needs. It is one
// `agent.list` call over the pooled request path (read-only; the same call List
// makes) and is skipped entirely when no method needs a pane.
func (c *Client) paneIDsFor(ctx context.Context, methods []string) ([]string, error) {
	if !needsPanes(methods) {
		return nil, nil
	}
	var res struct {
		Agents []struct {
			PaneID string `json:"pane_id"`
		} `json:"agents"`
	}
	if err := c.Call(ctx, "agent.list", struct{}{}, &res); err != nil {
		return nil, fmt.Errorf("herdr: events.subscribe needs the pane list: %w", err)
	}
	ids := make([]string, 0, len(res.Agents))
	for _, e := range res.Agents {
		if e.PaneID != "" {
			ids = append(ids, e.PaneID)
		}
	}
	return ids, nil
}

// subscription is one element of params.subscriptions.
type subscription struct {
	Type   string `json:"type"`
	PaneID string `json:"pane_id,omitempty"`
}

// subscribeParams is the params object of events.subscribe.
type subscribeParams struct {
	Subscriptions []subscription `json:"subscriptions"`
}

// buildSubscriptions expands pane-scoped methods over paneIDs. A pane-scoped
// method with no pane to attach to is skipped: herdr would reject it, and an
// empty pane list is a valid state (no agent panes yet).
func buildSubscriptions(methods, paneIDs []string) []subscription {
	out := make([]subscription, 0, len(methods)+len(paneIDs))
	for _, m := range methods {
		if !paneScoped[m] {
			out = append(out, subscription{Type: m})
			continue
		}
		for _, id := range paneIDs {
			out = append(out, subscription{Type: m, PaneID: id})
		}
	}
	return out
}

// sendSubscribe writes the one request frame of the stream. The id is a string,
// like every other request (herdr rejects an integer id).
func (c *Client) sendSubscribe(ctx context.Context, nc net.Conn, methods, paneIDs []string) error {
	subs := buildSubscriptions(methods, paneIDs)
	if len(subs) == 0 {
		return errors.New("herdr: events.subscribe: nothing to subscribe to (no pane for a pane-scoped event)")
	}
	frame, err := json.Marshal(request{ID: c.newID(), Method: "events.subscribe", Params: subscribeParams{Subscriptions: subs}})
	if err != nil {
		return fmt.Errorf("herdr: encode events.subscribe: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetWriteDeadline(dl)
	} else {
		_ = nc.SetWriteDeadline(time.Now().Add(subscribeAckTimeout))
	}
	if _, err := nc.Write(append(frame, '\n')); err != nil {
		return fmt.Errorf("%w: write events.subscribe: %v", ErrUnavailable, err)
	}
	_ = nc.SetWriteDeadline(time.Time{})
	return nil
}

// awaitAck reads until the subscription is acknowledged. An error frame is
// herdr's own refusal ("pane_not_found", "invalid_request") and is returned
// verbatim; a silent server times out.
func awaitAck(nc net.Conn, br *bufio.Reader) error {
	_ = nc.SetReadDeadline(time.Now().Add(subscribeAckTimeout))
	defer nc.SetReadDeadline(time.Time{})
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if ack, ok := parseAck(line); ok {
				return ack
			}
		}
		if err != nil {
			return fmt.Errorf("no acknowledgement: %v", err)
		}
	}
}

// parseAck decodes one frame that may be the acknowledgement. Event frames are
// not acknowledgements and are reported as "not an ack" so the caller keeps
// reading; a malformed line is skipped for the same reason (the stream is
// length-delimited, not self-describing).
func parseAck(line []byte) (error, bool) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return nil, false
	}
	var frame struct {
		ID     string          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
		return nil, false
	}
	switch {
	case frame.Error != nil:
		return frame.Error, true
	case len(frame.Result) > 0:
		return nil, true
	default:
		return nil, false
	}
}

// streamEvents owns the subscription connection: it reads event frames until
// the connection dies, then re-subscribes with backoff, forever, until ctx is
// done. It closes out on return, which is the only place the channel is closed.
func (c *Client) streamEvents(ctx context.Context, conn net.Conn, br *bufio.Reader, methods []string, out chan<- Event) {
	defer close(out)
	defer func() { _ = conn.Close() }()

	refresh := false // a pane was created: re-expand the pane-scoped set
	for {
		// A blocking read cannot be cancelled, so the context closes the
		// socket: that turns "the client went away" into a read error and the
		// goroutine exits instead of sitting on a dead subscription.
		done := make(chan struct{})
		go func(nc net.Conn) {
			select {
			case <-ctx.Done():
				_ = nc.Close()
			case <-done:
			}
		}(conn)

		refresh = readFrames(ctx, br, out)
		close(done)
		if ctx.Err() != nil {
			return
		}
		_ = conn.Close()

		// Re-subscribe. A refresh (new pane) reconnects at once; a dropped
		// connection backs off so a server that keeps failing is not hammered.
		var (
			next    net.Conn
			nextBr  *bufio.Reader
			attempt int
		)
		for {
			if !refresh {
				delay := backoffDelay(attempt)
				attempt++
				t := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
			refresh = false

			// The pane set may have changed while we were disconnected, so it
			// is re-read on every attempt (one read-only agent.list).
			paneIDs, err := c.paneIDsFor(ctx, methods)
			if err == nil {
				next, err = c.dialRaw(ctx)
				if err == nil {
					nextBr = bufio.NewReaderSize(next, 256<<10)
					if err = c.sendSubscribe(ctx, next, methods, paneIDs); err == nil {
						err = awaitAck(next, nextBr)
					}
					if err != nil {
						_ = next.Close()
						next, nextBr = nil, nil
					}
				}
			}
			if next != nil {
				break
			}
			if ctx.Err() != nil {
				return
			}
		}

		conn, br = next, nextBr
		if !emit(ctx, out, Event{Type: "meta", Text: MetaResubscribed, At: time.Now()}) {
			return
		}
	}
}

// readFrames reads one connection's worth of events. It returns true when the
// caller should re-subscribe immediately (a pane was created, so the pane-scoped
// subscription set is out of date), and false when the connection simply ended.
func readFrames(ctx context.Context, br *bufio.Reader, out chan<- Event) bool {
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			ev, ok := parseEvent(line)
			if ok {
				if !emit(ctx, out, ev) {
					return false
				}
				if ev.Type == "pane.created" {
					// The new pane has no status subscription yet. Re-subscribe
					// once, after this event has been delivered.
					return true
				}
			}
		}
		if err != nil {
			return false
		}
	}
}

// parseEvent decodes one event envelope. Anything that is not an envelope is
// reported as "not an event" and skipped: a stray acknowledgement or a blank
// keep-alive line must not look like data.
func parseEvent(line []byte) (Event, bool) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return Event{}, false
	}
	var env struct {
		Event string          `json:"event"`
		Data  json.RawMessage `json:"data"`
		ID    string          `json:"id"`
	}
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return Event{}, false
	}
	if env.Event == "" {
		return Event{}, false // an id-carrying frame (ack/error), not an event
	}
	return Event{Type: env.Event, Data: env.Data, At: time.Now()}, true
}

// emit delivers one event unless the consumer is gone. It never blocks: the
// queue is bounded, and a consumer that falls behind loses events rather than
// stalling the socket reader (a stalled reader is a subscription that lies
// about what it has seen).
func emit(ctx context.Context, out chan<- Event, ev Event) bool {
	select {
	case <-ctx.Done():
		return false
	case out <- ev:
		return true
	default:
		return true // dropped: see above
	}
}

// backoffDelay is the reconnect delay for attempt n: 250 ms, 500 ms, 1 s, …
// capped at 30 s. Exported through a test for the cap, not for callers.
func backoffDelay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if attempt > 20 {
		return reconnectMax
	}
	d := reconnectBase << uint(attempt)
	if d <= 0 || d > reconnectMax {
		return reconnectMax
	}
	return d
}
