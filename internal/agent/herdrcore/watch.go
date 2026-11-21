package herdrcore

// Watch is milestone C5: the core's push feed, so a window stops needing Refresh.
//
// Before this file the core adapter was pull-only: `terminal.list` and
// `terminal.read` answered at the moment they were asked, and a program that
// changed its 7501 status a second later was invisible until a person pressed a
// button (docs/M152-C4.md §3: "core 仍然没有推送"). The core has a push side —
// `events.subscribe` — and this file wires it into the same fan-out the TUI
// adapter and the hub's SSE feed already speak.
//
// The subscription is a *fact* stream, not a message log: `type` names what
// changed about a terminal (created, status, turn, finished, lost, removed, …),
// and every frame is about a terminal address. roost turns the two kinds that
// carry a status into proto status events and the rest into one-line meta
// events; the types it has not measured are counted and ignored rather than
// guessed at (see ObservedEvents).
//
// D0: this file only writes `events.subscribe`. It types nothing into a
// terminal, changes no label, and starts no core.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	core "github.com/vst93/roost/internal/herdrcore"
	"github.com/vst93/roost/internal/proto"
)

// watchBuffer is one subscriber's queue. A client that stops reading loses
// events instead of stalling the shared subscription for everyone else.
const watchBuffer = 16

// statusCache is one terminal's last known status and where it came from.
//
// fromEvent is the whole point: the push is newer than any list answer roost may
// already have in flight, so a pushed status is what List() reports until the
// subscription itself is re-established (a re-subscription invalidates the
// event-sourced values, so a reconnect cannot leave a stale status frozen in
// place — the next list re-seeds it).
type statusCache struct {
	status    proto.Status
	fromEvent bool
}

// Watch starts (once) the adapter's subscription and returns a channel this
// caller reads. Several callers share one upstream connection: the fan-out is
// per subscriber, so N SSE clients do not mean N sockets to the core.
//
// The channel closes when ctx is done, when the adapter is closed, or when the
// upstream subscription ends for good. Closing it is always safe: the fan-out
// holds the same lock that closes it.
//
// An error means the subscription could not be started at all (no socket, a
// refused subscribe). A connection that dies *after* startup is not an error:
// the transport retries with backoff and pushes a MethodResubscribed
// notification, so a client sees the gap rather than a dead stream.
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
// event types it can deliver. It is idempotent: the second call returns the
// same answer without opening a second socket.
//
// serve calls it at startup so the banner can say "events: subscribed" and mean
// it — the line is only printed after the core acknowledged the subscribe.
func (a *Adapter) StartWatch(ctx context.Context) (int, error) {
	a.wmu.Lock()
	if a.wstarted {
		err := a.werr
		a.wmu.Unlock()
		return len(watchTypes), err
	}
	a.wstarted = true
	a.wmu.Unlock()

	fail := func(err error) (int, error) {
		a.wmu.Lock()
		a.werr = err
		a.wmu.Unlock()
		return len(watchTypes), err
	}

	c, err := a.clientFor()
	if err != nil {
		return fail(fmt.Errorf("herdr-core: watch needs the core socket: %w", err))
	}
	// The subscription outlives any one request: its lifetime is the adapter's,
	// and Close() ends it. A hub client disconnecting must not tear down the feed
	// every other client is reading.
	wctx, stop := context.WithCancel(context.Background())
	sub, snapshot, err := core.Subscribe(wctx, c.Path, "events.subscribe", struct{}{})
	if err != nil {
		stop()
		return fail(fmt.Errorf("herdr-core: watch: %w", err))
	}
	a.wmu.Lock()
	a.wctx, a.wstop, a.wsub = wctx, stop, sub
	a.wmu.Unlock()
	a.setChannel("socket " + a.end.String() + " (subscribed)")
	a.seedStatuses(snapshot)
	go a.runWatch(wctx, sub.C())
	return len(watchTypes), nil
}

// watchTypes is what this adapter can map. It is not the core's vocabulary — the
// core sends more types than roost has a meaning for — so it is reported as
// "subscribed to a stream that understands N types" rather than as a promise
// about the wire.
var watchTypes = []string{"created", "status", "turn", "finished", "lost", "removed"}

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
// notification once and fans the result out to every subscriber.
func (a *Adapter) runWatch(ctx context.Context, sub <-chan core.Notification) {
	defer a.closeSubscribers()
	for {
		select {
		case <-ctx.Done():
			return
		case n, ok := <-sub:
			if !ok {
				return
			}
			a.observe(n.Method)
			a.fanout(a.mapNotification(n))
		}
	}
}

// eventParams is one `event` notification (measured on hc 0.1.21):
//
//	{"jsonrpc":"2.0","method":"event","params":{"data":{…},"seq":12,"terminal":"t1","type":"status"}}
type eventParams struct {
	Data     json.RawMessage `json:"data"`
	Seq      uint64          `json:"seq"`
	Terminal string          `json:"terminal"`
	Type     string          `json:"type"`
}

// mapNotification is the whole core -> proto mapping. Everything not listed here
// is deliberately ignored (and still counted by observe, so the report can say
// what the core actually sent).
func (a *Adapter) mapNotification(n core.Notification) []proto.Event {
	switch n.Method {
	case "event":
		var p eventParams
		if err := json.Unmarshal(n.Params, &p); err != nil || strings.TrimSpace(p.Terminal) == "" {
			return nil // a fact about nobody is not routable
		}
		at := proto.Event{SessionID: p.Terminal, Timestamp: time.Now()}
		switch p.Type {
		case "status":
			// data.status is the program's own 7501 record, or null when it
			// stopped reporting (measured: the record is cleared when the
			// program exits its reporting section).
			var d struct {
				Reported bool         `json:"reported"`
				Status   *statusState `json:"status"`
			}
			if err := json.Unmarshal(p.Data, &d); err != nil {
				return nil
			}
			to := proto.StatusUnknown
			if d.Reported && d.Status != nil {
				to = mapStatusWord(d.Status.State)
			}
			from := a.recordStatus(p.Terminal, to)
			at.Type = proto.EventStatus
			at.Text = string(from) + "→" + string(to)
			return []proto.Event{at}
		case "turn":
			// The core's turn boundary, and the only one it has: `turn` goes up
			// each time the status *leaves* working (`hc schema`, Terminal.turn),
			// so this frame is what says "the turn that was running is over".
			//
			// It carries the same state word as the `status` frame that always
			// precedes it (measured on hc 0.1.21, docs/M188-C7.md §2:
			// status{state:blocked} seq=5 then turn{state:blocked,turn:1} seq=6;
			// status{state:idle} seq=8 then turn{state:idle,turn:2} seq=9).
			// Emitting a second *status* event from it therefore claims a
			// transition that did not happen — "blocked→blocked", "idle→idle" —
			// and, because a client reads any status as "a turn started", it
			// leaves the turn running for ever: the window streams and offers
			// Stop with nothing left to stop.
			//
			// So the turn frame becomes the turn-result frame a client already
			// ends a turn on, in the core's own words (its state word and its
			// counter). The status cache is updated silently: `turn` is still
			// the newest word roost has about the terminal, and List() must not
			// answer an older one.
			var d struct {
				State string `json:"state"`
				Turn  int64  `json:"turn"`
			}
			if err := json.Unmarshal(p.Data, &d); err != nil {
				return nil
			}
			a.recordStatus(p.Terminal, mapStatusWord(d.State))
			at.Type = proto.EventTurnResult
			at.Text = fmt.Sprintf("turn %d ended (%s)", d.Turn, strings.TrimSpace(d.State))
			return []proto.Event{at}
		case "created":
			a.forgetStatus(p.Terminal)
			at.Type = proto.EventMeta
			at.Text = "terminal created"
			return []proto.Event{at}
		case "finished", "removed", "lost":
			// The status record dies with the program (docs/M150-C2.md §3): a
			// reused address must not inherit a dead terminal's status.
			a.forgetStatus(p.Terminal)
			at.Type = proto.EventMeta
			at.Text = "terminal " + p.Type
			return []proto.Event{at}
		}
		return nil // types roost has no meaning for are counted, not guessed at

	case "missed":
		// The core says this subscriber fell behind and hands over the world
		// again: {"seq":…,"terminals":[…]} (measured, docs/M186-C5.md §2.3).
		// roost drops its event-sourced statuses and tells the client the stream
		// gapped, which is the same reaction a re-read needs.
		var snap core.Snapshot
		_ = json.Unmarshal(n.Params, &snap)
		a.invalidateStatuses()
		a.seedStatuses(snap)
		return []proto.Event{{
			Type:      proto.EventMeta,
			Text:      core.MethodResubscribed,
			Timestamp: time.Now(),
		}}

	case core.MethodResubscribed:
		var snap core.Snapshot
		_ = json.Unmarshal(n.Params, &snap)
		a.invalidateStatuses()
		a.seedStatuses(snap)
		return []proto.Event{{
			Type:      proto.EventMeta,
			Text:      core.MethodResubscribed,
			Timestamp: time.Now(),
		}}

	case "heartbeat":
		return nil // liveness only: counted, never shown

	default:
		return nil
	}
}

// statusState is the 7501 record's state word, the one field the push path needs.
type statusState struct {
	State string `json:"state"`
}

// observe counts one received notification method. The map is what
// ObservedEvents reports; it is also the honest answer to "what does the core
// actually push", which no schema can give.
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

// ObservedEvents lists every notification method received so far with its count,
// sorted. It is diagnostic only: nothing in roost decides behaviour from it.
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

// fanout delivers to every subscriber without blocking. A full subscriber drops
// the event: the shared subscription must not be held hostage by one slow client.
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

// dropSubscriber removes and closes one subscriber. The map check makes a second
// call (after closeSubscribers) a no-op rather than a double close.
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

// mergeStatus decides the status one listed terminal is reported with, and
// records the list answer when the push has nothing to say about that terminal.
func (a *Adapter) mergeStatus(id string, listed proto.Status) proto.Status {
	if id == "" {
		return listed
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.status == nil {
		a.status = make(map[string]statusCache)
	}
	if c, ok := a.status[id]; ok && c.fromEvent {
		return c.status // the push is newer than this list answer
	}
	a.status[id] = statusCache{status: listed}
	return listed
}

// recordStatus stores a pushed status and returns what roost believed before,
// which is the left half of the "<from>→<to>" text.
func (a *Adapter) recordStatus(id string, st proto.Status) proto.Status {
	if id == "" {
		return proto.StatusUnknown
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.status == nil {
		a.status = make(map[string]statusCache)
	}
	from := proto.StatusUnknown
	if c, ok := a.status[id]; ok {
		from = c.status
	}
	a.status[id] = statusCache{status: st, fromEvent: true}
	return from
}

// seedStatuses records what a subscribe answer (or a `missed` snapshot) said,
// without claiming it came from an event: the snapshot is a list answer with a
// sequence number, so the next list may overwrite it.
func (a *Adapter) seedStatuses(snap core.Snapshot) {
	if len(snap.Terminals) == 0 {
		return
	}
	var terminals []terminal
	if err := json.Unmarshal(snap.Terminals, &terminals); err != nil {
		return
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.status == nil {
		a.status = make(map[string]statusCache)
	}
	for _, t := range terminals {
		if strings.TrimSpace(t.Address) == "" {
			continue
		}
		if c, ok := a.status[t.Address]; ok && c.fromEvent {
			continue // an event newer than this snapshot already won
		}
		a.status[t.Address] = statusCache{status: mapStatus(t)}
	}
}

// invalidateStatuses drops every event-sourced status, so List() re-seeds from
// the core after a re-subscription instead of trusting a value that may predate a
// gap in the stream.
func (a *Adapter) invalidateStatuses() {
	a.wmu.Lock()
	for id, c := range a.status {
		if c.fromEvent {
			delete(a.status, id)
		}
	}
	a.wmu.Unlock()
}

// forgetStatus drops a terminal that no longer exists, so a reused address
// cannot inherit a dead terminal's status.
func (a *Adapter) forgetStatus(id string) {
	if id == "" {
		return
	}
	a.wmu.Lock()
	delete(a.status, id)
	a.wmu.Unlock()
}
