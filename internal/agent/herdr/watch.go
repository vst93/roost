package herdr

import (
	"context"
	"fmt"
	"sort"
	"time"

	sock "github.com/vst93/roost/internal/herdr"
	"github.com/vst93/roost/internal/proto"
)

// WatchMethods is the event set this adapter subscribes to (M6-H3). It is the
// four names the spec names, and nothing else: a subscription is a promise to
// keep up, so an event roost has no mapping for is not subscribed.
//
//	pane.agent_status_changed  -> status event: "<from>→<to>"   (the push)
//	pane.closed                -> meta event: "pane closed"
//	pane.agent_detected        -> ignored, counted (a pane became an agent pane)
//	pane.created               -> ignored, counted; it also makes the transport
//	                              re-expand its pane-scoped subscription
var WatchMethods = []string{
	"pane.agent_status_changed",
	"pane.closed",
	"pane.agent_detected",
	"pane.created",
}

// watchBuffer is one subscriber's queue. A client that stops reading loses
// events instead of stalling the shared subscription for everyone else.
const watchBuffer = 16

// statusCache is one pane's last known status and where it came from.
//
// fromEvent is the whole point: herdr's push is newer than any list answer
// roost may already have in flight, so a pushed status is what List() reports
// until the subscription itself is re-established (a re-subscription
// invalidates the event-sourced values, so a reconnect cannot leave a stale
// status frozen in place — the next list re-seeds it).
type statusCache struct {
	status    proto.Status
	fromEvent bool
}

// Watch starts (once) the adapter's event subscription and returns a channel
// this caller reads. Several callers share one upstream subscription: the fan
// out is per subscriber, so N SSE clients do not mean N sockets to herdr.
//
// The channel closes when ctx is done, when the adapter is closed, or when the
// upstream subscription ends for good. Closing it is always safe: the fan-out
// holds the same lock that closes it.
//
// An error means the subscription could not be started at all (no socket, a
// rejected subscribe). A connection that dies *after* startup is not an error:
// the transport retries with backoff and pushes a meta "resubscribed" event, so
// a client sees the gap rather than a dead stream.
func (a *Adapter) Watch(ctx context.Context) (<-chan proto.Event, error) {
	if _, err := a.StartWatch(ctx); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ch := make(chan proto.Event, watchBuffer)
	a.wmu.Lock()
	if a.wsubs == nil {
		a.wsubs = make(map[chan proto.Event]struct{})
	}
	a.wsubs[ch] = struct{}{}
	upstream := a.wctx
	a.wmu.Unlock()

	// The subscriber leaves when its own context ends *or* when the adapter is
	// closed: waiting only on ctx would leak this goroutine for a caller that
	// passed a background context.
	go func() {
		if upstream == nil {
			<-ctx.Done()
		} else {
			select {
			case <-ctx.Done():
			case <-upstream.Done():
			}
		}
		a.dropSubscriber(ch)
	}()
	return ch, nil
}

// StartWatch opens the subscription if it is not open yet and reports how many
// event names are subscribed. It is idempotent: the second call returns the
// same count and the same error, without opening a second socket.
//
// serve calls it at startup so the banner can say "events: subscribed (N
// methods)" and mean it — the number is only printed after herdr acknowledged
// the subscription.
func (a *Adapter) StartWatch(ctx context.Context) (int, error) {
	a.wmu.Lock()
	if a.wstarted {
		err := a.werr
		a.wmu.Unlock()
		return len(WatchMethods), err
	}
	a.wstarted = true
	a.wmu.Unlock()

	fail := func(err error) (int, error) {
		a.wmu.Lock()
		a.werr = err
		a.wmu.Unlock()
		return len(WatchMethods), err
	}

	client, ep, err := a.socket(ctx)
	if err != nil {
		return fail(fmt.Errorf("herdr: watch needs the socket (there is no push channel over the CLI): %w", err))
	}
	// The subscription outlives any one request: its lifetime is the adapter's,
	// and Close() ends it. A hub client disconnecting must not tear down the
	// feed every other client is reading.
	wctx, stop := context.WithCancel(context.Background())
	sub, err := client.Subscribe(wctx, WatchMethods)
	if err != nil {
		stop()
		return fail(fmt.Errorf("herdr: watch: %w", err))
	}
	a.wmu.Lock()
	a.wctx, a.wstop = wctx, stop
	a.wmu.Unlock()
	a.setChannel("socket " + ep.String())
	go a.runWatch(wctx, sub)
	return len(WatchMethods), nil
}

// stopWatch ends the upstream subscription. Close() calls it.
func (a *Adapter) stopWatch() {
	a.wmu.Lock()
	stop := a.wstop
	a.wstop = nil
	a.wmu.Unlock()
	if stop != nil {
		stop()
	}
}

// runWatch is the one goroutine that owns the upstream channel: it maps each
// herdr event once and fans the result out to every subscriber.
func (a *Adapter) runWatch(ctx context.Context, sub <-chan sock.Event) {
	defer a.closeSubscribers()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub:
			if !ok {
				return
			}
			a.observe(ev.Type)
			a.fanout(a.mapEvent(ev))
		}
	}
}

// mapEvent is the whole herdr -> proto mapping. Everything not listed here is
// deliberately ignored (and still counted by observe, so the report can say
// what herdr actually sent).
func (a *Adapter) mapEvent(ev sock.Event) []proto.Event {
	switch ev.Type {
	case "pane.agent_status_changed":
		var d struct {
			PaneID      string `json:"pane_id"`
			AgentStatus string `json:"agent_status"`
			WorkspaceID string `json:"workspace_id"`
			Agent       string `json:"agent"`
			Title       string `json:"title"`
		}
		if err := ev.Decode(&d); err != nil || d.PaneID == "" {
			return nil
		}
		to := mapStatus(d.AgentStatus)
		// herdr reports the new state only, so the arrow is completed from the
		// status roost already knows for that pane ("unknown" before the first
		// list or event). This is also the value List() reads next.
		from := a.recordStatus(d.PaneID, to)
		return []proto.Event{{
			Type:      proto.EventStatus,
			SessionID: d.PaneID,
			Text:      string(from) + "→" + string(to),
			Timestamp: stamp(ev.At),
		}}

	case "pane.closed":
		pane := ev.PaneID()
		a.forgetStatus(pane)
		return []proto.Event{{
			Type:      proto.EventMeta,
			SessionID: pane,
			Text:      "pane closed",
			Timestamp: stamp(ev.At),
		}}

	case "meta":
		// The transport's own reconnect notice. The event-sourced statuses are
		// dropped here: events may have been missed while the socket was down,
		// so the next list answer is the better source again.
		if ev.Text == sock.MetaResubscribed {
			a.invalidateStatuses()
			return []proto.Event{{
				Type:      proto.EventMeta,
				Text:      sock.MetaResubscribed,
				Timestamp: stamp(ev.At),
			}}
		}
		return nil

	default:
		return nil
	}
}

// stamp keeps a zero time out of the JSON: proto.Event documents a real
// timestamp, and "0001-01-01" is not one.
func stamp(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now()
	}
	return t
}

// observe counts one received event name. The map is what ObservedEvents
// reports; it is also the honest answer to "which events does herdr actually
// send", which no schema can give.
func (a *Adapter) observe(name string) {
	if name == "" {
		return
	}
	a.wmu.Lock()
	if a.wseen == nil {
		a.wseen = make(map[string]int)
	}
	a.wseen[name]++
	a.wmu.Unlock()
}

// ObservedEvents lists every event name received so far with its count, sorted.
// It is diagnostic only: nothing in roost decides behaviour from it.
func (a *Adapter) ObservedEvents() []string {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	names := make([]string, 0, len(a.wseen))
	for name := range a.wseen {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, fmt.Sprintf("%s ×%d", name, a.wseen[name]))
	}
	return out
}

// fanout delivers to every subscriber without blocking. A full subscriber
// drops the event: the shared subscription must not be held hostage by one slow
// SSE client.
func (a *Adapter) fanout(events []proto.Event) {
	if len(events) == 0 {
		return
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	for _, ev := range events {
		for ch := range a.wsubs {
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// dropSubscriber removes and closes one subscriber. The map check makes a
// second call (after closeSubscribers) a no-op rather than a double close.
func (a *Adapter) dropSubscriber(ch chan proto.Event) {
	a.wmu.Lock()
	if _, ok := a.wsubs[ch]; ok {
		delete(a.wsubs, ch)
		close(ch)
	}
	a.wmu.Unlock()
}

// closeSubscribers closes every subscriber channel: the upstream ended, so no
// event can arrive again and a reader should see a closed channel.
func (a *Adapter) closeSubscribers() {
	a.wmu.Lock()
	subs := a.wsubs
	a.wsubs = nil
	a.wmu.Unlock()
	for ch := range subs {
		close(ch)
	}
}

// --- status cache: what the push learned, read by List -------------------

// mergeStatus decides the status one listed pane is reported with, and records
// the list answer when the push has nothing to say about that pane.
func (a *Adapter) mergeStatus(pane string, listed proto.Status) proto.Status {
	if pane == "" {
		return listed
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.status == nil {
		a.status = make(map[string]statusCache)
	}
	if c, ok := a.status[pane]; ok && c.fromEvent {
		return c.status // the push is newer than this list answer
	}
	a.status[pane] = statusCache{status: listed}
	return listed
}

// recordStatus stores a pushed status and returns what roost believed before,
// which is the left half of the "<from>→<to>" text.
func (a *Adapter) recordStatus(pane string, st proto.Status) proto.Status {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.status == nil {
		a.status = make(map[string]statusCache)
	}
	from := proto.StatusUnknown
	if c, ok := a.status[pane]; ok {
		from = c.status
	}
	a.status[pane] = statusCache{status: st, fromEvent: true}
	return from
}

// invalidateStatuses drops every event-sourced status, so List() re-seeds from
// herdr after a re-subscription instead of trusting a value that may predate a
// gap in the stream.
func (a *Adapter) invalidateStatuses() {
	a.wmu.Lock()
	for pane, c := range a.status {
		if c.fromEvent {
			delete(a.status, pane)
		}
	}
	a.wmu.Unlock()
}

// forgetStatus drops a pane that no longer exists, so a reused pane id cannot
// inherit a dead pane's status.
func (a *Adapter) forgetStatus(pane string) {
	if pane == "" {
		return
	}
	a.wmu.Lock()
	delete(a.status, pane)
	a.wmu.Unlock()
}
