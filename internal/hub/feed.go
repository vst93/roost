package hub

// The hub's event feed (M17-H8): one upstream subscription, fanned out to every
// /api/v1/events client, plus a small ring of the most recent frames so a client
// that lost its connection can ask for what it missed.
//
// Before this file each SSE connection opened its own Watch, which had two
// consequences: N clients meant N upstream subscriptions (N herdr resubscribes,
// N hermes event streams), and a reconnecting client had no way to say "give me
// frames 91..97" — the only recovery was a full re-read of the session list.
//
// The wire contract added here (docs/M17-H8.md §2):
//
//	retry: 3000               (reconnect hint, ms)
//	id: 42                    (per connection-monotonic frame id)
//	event: status
//	data: {"type":"status", …}
//
// and on connect the client may send the last id it saw, either as the
// standard `Last-Event-ID` header (a browser's EventSource does this itself) or
// as `?last_id=42` (curl, and any client that cannot set a header).
//
// Continuity is a claim the hub only makes when it can prove it. If the id is
// unknown (a previous hub process), too old (evicted from the ring), or on the
// far side of a feed restart, the client gets a `meta` frame saying so — the
// same frame an adapter sends when it resubscribes, so the client's existing
// reaction (re-read the list) is already the right one.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// DefaultReplay is how many recent frames the hub keeps for resumption. 256
// status frames is a few kilobytes and covers a workspace that went quiet for
// minutes — far past the point where re-reading the list is cheaper anyway.
const DefaultReplay = 256

// subBuffer bounds one client's queue. A client slower than this is not reading
// a status dot stream: its connection is dropped, and it resumes from its last
// id when it comes back (which is why the ring exists).
const subBuffer = 64

// maxSubBuffer keeps one slow client from holding a megabyte of frames.
func subCap(keep int) int {
	switch {
	case keep <= 0:
		return 16
	case keep < subBuffer:
		return keep
	default:
		return subBuffer
	}
}

// frame is one event as it went over the wire: the id a client echoes back, the
// SSE event name, and the JSON body.
type frame struct {
	id   uint64
	typ  string
	data []byte
}

// notResumable is the meta text a client sees when continuity cannot be proven.
// It is deliberately the same word the adapters use (`proto.EventMeta` +
// "resubscribed"), because the client already treats it as "re-read the world".
const notResumable = "resubscribed"

// feed is the hub's single upstream subscription. Zero value is not usable; New
// builds one with newFeed.
type feed struct {
	watch  Watcher
	keep   int
	linger time.Duration

	mu      sync.Mutex
	ring    []frame // oldest first, at most keep entries
	newest  uint64  // id of the newest frame issued; 0 = none yet
	hole    uint64  // ids <= hole may be missing (the producer restarted)
	started bool
	// gen identifies the running producer. Cancelling one and starting the next
	// is not instantaneous from the old goroutine's point of view, so everything
	// a producer does on its way out (the last frame, the cleanup) carries the
	// generation it was started with and is ignored if it is no longer current.
	gen     uint64
	subs    map[uint64]chan frame
	nextSub uint64
	cancel  context.CancelFunc
	// timer is the pending shutdown of a producer whose last client left
	// (nil when nothing is scheduled).
	timer *time.Timer
}

// newFeed wraps an optional Watcher. A nil watcher is not an error: the hub then
// serves a heartbeat-only stream, exactly as it did before a feed existed.
func newFeed(w Watcher, keep int, linger time.Duration) *feed {
	if keep < 0 {
		keep = 0 // explicit "no replay": ids still flow, resumption always gaps
	}
	return &feed{
		watch:  w,
		keep:   keep,
		linger: linger,
		subs:   make(map[uint64]chan frame),
	}
}

// errNoFeed is the reason a heartbeat-only stream gives for having no events.
var errNoFeed = errors.New("this adapter has no push feed")

// subscription is one client's view of the feed.
type subscription struct {
	ch chan frame
	// replay holds the frames the client missed, oldest first, already
	// registered in the ring's id order. They must be written before anything
	// read from ch, because ch may already carry newer frames.
	replay []frame
	// exit unregisters the client. It is safe to call more than once; the
	// handler defers it so a client that leaves mid-write leaves nothing.
	exit func()
}

// subscribe registers a client. lastID is what the client says it already has
// (0 = nothing, a fresh stream). The returned subscription carries the replay
// and, when continuity cannot be proven, one `meta` frame that says so.
func (f *feed) subscribe(lastID uint64) (*subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.started {
		if f.watch == nil {
			return nil, errNoFeed
		}
		// A pending shutdown (the previous last client left) is called off: the
		// feed is about to be used again, and restarting it would punch a hole
		// in the ids this client may want to resume from.
		if f.timer != nil {
			f.timer.Stop()
			f.timer = nil
		}
		// Restarting the producer: ids issued by the previous incarnation can
		// no longer be proven contiguous, so everything up to newest is a hole.
		if f.newest > 0 {
			f.hole = f.newest
		}
		pctx, cancel := context.WithCancel(context.Background())
		ch, err := f.watch.Watch(pctx)
		if err != nil {
			cancel()
			return nil, err
		}
		f.cancel = cancel
		f.started = true
		f.gen++
		go f.produce(pctx, ch, f.gen)
	}

	sub := &subscription{ch: make(chan frame, subCap(f.keep))}

	if lastID != 0 {
		switch {
		case lastID > f.newest, lastID <= f.hole, f.oldestLocked() > lastID+1:
			// Contiguity is lost. Say it in the stream rather than silently
			// serving a hole: the client re-reads the list on this frame.
			if data, err := json.Marshal(proto.Event{Type: proto.EventMeta, Text: notResumable}); err == nil {
				sub.replay = append(sub.replay, frame{id: f.newest, typ: string(proto.EventMeta), data: data})
			}
		}
		for _, fr := range f.ring {
			if fr.id > lastID {
				sub.replay = append(sub.replay, fr)
			}
		}
	}

	f.nextSub++
	key := f.nextSub
	f.subs[key] = sub.ch
	sub.exit = func() { f.unsubscribe(key) }
	return sub, nil
}

// oldestLocked is the id of the oldest frame still in the ring; 0 when the ring
// is empty (nothing has been evicted, so nothing can be missing).
func (f *feed) oldestLocked() uint64 {
	if len(f.ring) == 0 {
		return 0
	}
	return f.ring[0].id
}

// unsubscribe drops one client. When it was the last one the upstream
// subscription is not cancelled immediately but after Linger: the usual reason
// a client leaves is a network blip, and if it comes back within the window the
// producer kept filling the ring, so its resume is contiguous instead of a
// hole. Once the window closes the producer is cancelled for real — a window
// that closed must not leave a herdr resubscribe or a hermes stream running
// behind it (PRINCIPLES rule 8), it just gets a few seconds of grace first.
func (f *feed) unsubscribe(key uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.subs[key]; !ok {
		return
	}
	f.dropLocked(key)
	f.idleLocked()
}

// dropLocked removes one subscriber and closes its channel. Callers hold f.mu,
// which is what makes closing safe against a concurrent publish.
func (f *feed) dropLocked(key uint64) {
	ch, ok := f.subs[key]
	if !ok {
		return
	}
	delete(f.subs, key)
	close(ch)
}

// idleLocked schedules (or performs) the producer shutdown once the last client
// is gone.
func (f *feed) idleLocked() {
	if len(f.subs) > 0 || !f.started {
		return
	}
	switch {
	case f.linger <= 0:
		f.stopLocked()
	case f.timer == nil:
		f.timer = time.AfterFunc(f.linger, f.expire)
	}
}

// expire is the linger timer firing: shut the producer down if nobody came back.
func (f *feed) expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.timer = nil
	if len(f.subs) == 0 && f.started {
		f.stopLocked()
	}
}

// stopLocked ends the producer and records the hole it leaves behind.
func (f *feed) stopLocked() {
	f.started = false
	f.hole = f.newest
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
}

// produce turns the adapter's channel into frames until the feed stops. gen is
// the incarnation that started this goroutine: a producer whose context was
// cancelled races with its own channel closing (both cases of the select below
// become ready), so leaving through the closed channel is normal and must not
// tear down the producer that replaced it.
func (f *feed) produce(ctx context.Context, ch <-chan proto.Event, gen uint64) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				f.finish(gen)
				return
			}
			// An event that cannot be encoded is not sendable, and dropping it
			// cannot be hidden from the ids: the counter does not move.
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			f.publishFrom(gen, frame{typ: oneLine(string(ev.Type)), data: data})
		}
	}
}

// publish assigns an id, appends to the ring, and fans out. A subscriber whose
// queue is full is dropped rather than allowed to stall the others: its client
// reconnects and resumes from the ring.
//
// The fanout happens under f.mu on purpose. Sending is non-blocking (a full
// queue is a drop, not a wait), so the lock is held for a few instructions; but
// closing a subscriber's channel is what makes this safe. If the sends ran
// outside the lock, a client disconnecting in that window (handler defer →
// unsubscribe → close(ch)) would race with `ch <- fr` and the process would die
// with "send on closed channel" — one SSE client leaving at the wrong moment
// taking the hub down with it. Publisher and closer now share the lock.
func (f *feed) publish(fr frame) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.publishLocked(fr)
}

// publishFrom is publish on behalf of one producer: a frame that reaches the
// feed after its producer was cancelled belongs to nobody, and delivering it
// would put an event from the previous incarnation on the successor's ids.
func (f *feed) publishFrom(gen uint64, fr frame) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gen != gen {
		return
	}
	f.publishLocked(fr)
}

// publishLocked is the fanout itself. Callers hold f.mu (see publish).
func (f *feed) publishLocked(fr frame) {
	f.newest++
	fr.id = f.newest
	if f.keep > 0 {
		f.ring = append(f.ring, fr)
		if len(f.ring) > f.keep {
			f.ring = append(f.ring[:0], f.ring[len(f.ring)-f.keep:]...)
		}
	}
	for key, ch := range f.subs {
		select {
		case ch <- fr:
		default:
			// Deleting from the map while ranging it is defined, and the close
			// happens inside the same critical section as the send above.
			f.dropLocked(key)
		}
	}
	// A drop can empty the subscriber set; the producer then owes the same
	// linger-then-stop that an ordinary disconnect gets.
	f.idleLocked()
}

// finish closes every subscriber when the producer ends, so each handler writes
// its `: watch closed` and returns instead of holding a dead stream open. Only
// the current producer may do it: a cancelled one leaving through its closed
// channel would otherwise close the stream of the client that just arrived.
func (f *feed) finish(gen uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gen != gen {
		return
	}
	for key, ch := range f.subs {
		delete(f.subs, key)
		close(ch)
	}
	f.stopLocked()
}

// resumeID reads the client's last id: the Last-Event-ID header a browser sends
// on its own, else ?last_id= (curl and hand-written clients). Anything that does
// not parse is treated as "no id" — a fresh stream, never an error, because a
// stale bookmark from another hub is not the client's mistake.
func resumeID(lastHeader, query string) uint64 {
	if v, err := strconv.ParseUint(lastHeader, 10, 64); err == nil {
		return v
	}
	if v, err := strconv.ParseUint(query, 10, 64); err == nil {
		return v
	}
	return 0
}
