// Package client is what the window talks to: every configured source behind
// one interface, with its sessions merged into a single list and its notices
// forwarded to whoever is listening.
//
// The window never sees an adapter directly. That is what lets the same window
// serve a direct connection and a hub, and what lets the tests drive it with a
// fake that never touches a network.
package client

import (
	"context"
	"errors"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Conn is one live source.
type Conn struct {
	Source  core.Source
	Adapter adapter.Adapter
	ctx     context.Context
	// Caps is what this connection can do, filled once it has connected.
	Caps core.Cap
	// Err is why it is not usable, empty when it is.
	Err error
	// ConnState is where the connection is in its life.
	State State
	// wake ends a backoff wait early when the app comes back to the foreground
	// or regains a network.
	wake chan struct{}
	// pace resets the list timer to the base cadence after a manual refresh.
	pace chan struct{}
	// list single-flights List calls. A manual refresh, a resume refresh and
	// the periodic poll can otherwise each open a remote list request for the
	// same source at once; the runtime answers all of them with the same rows.
	// It is a pointer so the value copies in Conn snapshots do not copy a mutex.
	list *connListState
}

type connListState struct {
	mu     sync.Mutex
	flight *listFlight
}

type listFlight struct {
	done     chan struct{}
	sessions []core.Session
	err      error
}

// State is a connection's health, which the header and the sidebar show.
type State string

const (
	StateConnecting State = "connecting"
	StateConnected  State = "connected"
	// StateReconnecting is "the link went away and we are trying again". It is
	// separate from StateError because the two need different words: one is a
	// source that is coming back, the other is one that has not answered at all
	// yet. Collapsing them is why a brief network blip looked like a failure.
	StateReconnecting State = "reconnecting"
	StateOffline      State = "offline"
	StateError        State = "error"
)

// Client owns every connection and the merged view of their sessions.
type Client struct {
	mu    sync.Mutex
	conns map[core.SourceID]*Conn
	// sessions is the merged list, most recently updated first.
	sessions []core.Session
	// asks is every pending request, by source and id.
	asks map[core.AskKey]core.Ask
	// subs are the listeners for notices.
	subs    []func(core.Notice)
	changes []func()
	// status is the last error per source, shown in the header.
	status       map[core.SourceID]string
	cancels      map[core.SourceID]context.CancelFunc
	closed       bool
	searchSlots  chan struct{}
	searchClosed chan struct{}
	// Live status is authoritative over list endpoints that only report idle.
	liveStatus map[core.SessionKey]core.Status
	// Live background work, from a runtime's live-work roster: what a session
	// still has running after its turn ended. Kept apart from the status word
	// because both change independently — a turn can start while a background
	// process is alive, and an approval is louder than either.
	liveWork map[core.SessionKey]core.BackgroundWork
	// REST lists can omit model routes and context window usage.
	liveUsage map[core.SessionKey]core.SessionUsage
	// totals is how many sessions each source says its listing holds, which can
	// be more than the rows this client holds: a listing is read in pages, and
	// a filter narrows the rows without narrowing what the service counts.
	totals map[core.SourceID]int
	// rooms is every source's group chats, by source. They are kept apart from
	// sessions on purpose: a room has no status, no draft and no origin, and
	// merging them would make every filter treat them as conversations.
	rooms map[core.SourceID][]core.Room
	// roomErr is why a source's group chats could not be read, when it was a
	// real failure rather than a runtime without groups.
	roomErr map[core.SourceID]error
	// roomTimers coalesce a burst of change events into one re-read per source.
	roomTimers map[core.SourceID]*time.Timer
	// roomsAt records when a source's group chats were last read, so a list
	// tick does not re-read every room's state each time.
	roomsAt map[core.SourceID]time.Time
	// waiting marks connections parked on a reconnect wait, so Wake does not
	// leave stale tokens for connected sources.
	waiting map[core.SourceID]bool
	// lastNotice records the last push notice per source; a recent push relaxes
	// nothing: it restarts the list cadence at its base interval.
	lastNotice map[core.SourceID]time.Time
	// background is true while the window is hidden/minimised: live push streams
	// stay connected, but the periodic reconciliation list runs slower.
	background bool
	// latency holds the latest in-memory round-trip reading per source and the
	// auto-probe schedule. It is never persisted and never polled on a timer.
	latency      map[core.SourceID]*latencyState
	probes       map[core.SourceID]LatencyProbe
	latencyNow   func() time.Time
	latencyAfter func(time.Duration, func()) func() bool
}

// New builds an empty client.
func New() *Client {
	return &Client{
		searchSlots:  make(chan struct{}, searchConcurrency),
		searchClosed: make(chan struct{}),
		conns:        map[core.SourceID]*Conn{},
		asks:         map[core.AskKey]core.Ask{},
		status:       map[core.SourceID]string{},
		cancels:      map[core.SourceID]context.CancelFunc{},
		liveStatus:   map[core.SessionKey]core.Status{},
		liveWork:     map[core.SessionKey]core.BackgroundWork{},
		liveUsage:    map[core.SessionKey]core.SessionUsage{},
		totals:       map[core.SourceID]int{},
		rooms:        map[core.SourceID][]core.Room{},
		roomErr:      map[core.SourceID]error{},
		roomsAt:      map[core.SourceID]time.Time{},
		waiting:      map[core.SourceID]bool{},
		lastNotice:   map[core.SourceID]time.Time{},
		latency:      map[core.SourceID]*latencyState{},
		probes:       map[core.SourceID]LatencyProbe{},
		latencyNow:   time.Now,
		latencyAfter: defaultLatencyAfter,
	}
}

// Factory builds an adapter for a source. It is a function so the app can
// choose between a direct adapter and a hub client without the client package
// knowing either.
type Factory func(core.Source) (adapter.Adapter, error)

// Add connects a source and starts watching it. The connection work happens in
// the background: the window shows the source as connecting, then either its
// sessions or the reason it failed.
func (c *Client) Add(ctx context.Context, src core.Source, build Factory) *Conn {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return &Conn{Source: src, State: StateOffline}
	}
	if old, ok := c.conns[src.ID]; ok {
		c.mu.Unlock()
		return old
	}
	ctx, cancel := context.WithCancel(ctx)
	c.cancels[src.ID] = cancel
	conn := &Conn{Source: src, State: StateConnecting, ctx: ctx, wake: make(chan struct{}, 1), pace: make(chan struct{}, 1), list: &connListState{}}
	c.conns[src.ID] = conn
	c.mu.Unlock()

	a, err := build(src)
	if err != nil {
		// Never connected, so this is an error, not a reconnect.
		c.fail(conn, err, false)
		return conn
	}
	c.mu.Lock()
	if c.closed || c.conns[src.ID] != conn {
		c.mu.Unlock()
		a.Close()
		return conn
	}
	conn.Adapter = a
	conn.Caps = a.Caps()
	c.mu.Unlock()
	go c.run(ctx, conn)
	return conn
}

// Backoff bounds for a source that keeps going away. A runtime that is starting
// up needs a moment; a runtime that is gone for good should not be retried every
// second forever.
const (
	backoffFirst = time.Second
	backoffMax   = 30 * time.Second
	// Remote targets sit behind a network that can be gone for minutes: a
	// longer ceiling avoids paying for a SSH handshake every 30 seconds while
	// a laptop is asleep. A local socket gets a fresh attempt sooner.
	backoffMaxRemote = 2 * time.Minute
	// Only a connection that stayed healthy for a while resets the retry
	// schedule; a source that connects and immediately drops again must climb
	// the ladder rather than hammering the runtime once a second.
	backoffResetAfter = 10 * time.Second
)

// listInterval is how often a connected source is re-listed. It is slower than
// the old 5s because every list is a full request: over SSH or a relay that is
// a round trip the person feels, and push streams already carry the changes
// that matter. Five seconds was chosen when a local socket was the only
// transport; it is too eager for a remote one.
const listInterval = 15 * time.Second

// localListInterval is the cadence for a live local source: a local socket or
// loopback service answers a list cheaply, and its pane cwd, model and context
// change without a push event. History stays on the slower interval because a
// list walks every file on disk.
const localListInterval = 5 * time.Second

func listIntervalFor(src core.Source) time.Duration {
	if src.Remote || src.ViaHub != "" || src.Transport != "" || src.Kind.ReadOnly() {
		return listInterval
	}
	return localListInterval
}

// nextListInterval is the adaptive list cadence. A source with a healthy push
// stream (Watch) only re-lists to reconcile: when a re-list finds nothing new
// the interval doubles up to four times its base, and any change, push notice
// or manual refresh returns it to the base. Poll-only sources keep the base
// cadence because the list is their only source of changes.
func nextListInterval(base, current time.Duration, unchanged, canRelax bool) time.Duration {
	if !unchanged || !canRelax {
		return base
	}
	next := current * 2
	if next < base {
		return base
	}
	ceiling := base * 4
	if next > ceiling {
		return ceiling
	}
	return next
}

// roomRefreshDelay is how long a group-chat change waits for company before the
// list is re-read. It is longer than a display frame because the read is several
// round trips, and shorter than the interval a person would notice.
const roomRefreshDelay = 250 * time.Millisecond

// roomRefreshMinGap bounds how often a burst of group-chat change events can
// re-read every room's state. The runtime signals changes as events; a busy
// room emits a stream of them, and each read is one list call plus one state
// call per room.
const roomRefreshMinGap = time.Second

// roomsReconcileInterval is the background cadence for re-reading a source's
// group chats when no change event arrives. Change events carry the live path;
// this is only the safety net for a missed event.
func roomsReconcileInterval(src core.Source) time.Duration {
	if src.Remote || src.ViaHub != "" || src.Transport != "" {
		return time.Minute
	}
	return 15 * time.Second
}

// run keeps one connection alive: list, watch, and reconnect with backoff when
// the runtime goes away.
func (c *Client) run(ctx context.Context, conn *Conn) {
	backoff := backoffFirst
	// connectedOnce remembers that this source has worked at least once, which
	// is what separates "reconnecting" from "never connected".
	connectedOnce := false
	ceiling := backoffCeilingFor(conn.Source)
	for {
		if ctx.Err() != nil {
			return
		}
		wasConnected := conn.State == StateConnected
		held, err := c.pump(ctx, conn)
		if ctx.Err() != nil {
			return
		}
		healthy := connectionHealthy(true, held)
		if held > 0 || conn.State == StateConnected {
			connectedOnce = true
		}
		if err != nil {
			c.fail(conn, err, connectedOnce && !wasConnected || connectedOnce)
		}
		// Reset only a connection that stayed healthy: a source that connects
		// and dies immediately keeps climbing instead of retrying every second.
		backoff = nextWait(backoff, healthy)
		// A wait that can be told to end: a test drives it, and Close cancels the
		// context that owns it. The delay is jittered so that sources which fail
		// together — the usual case, since they share one network — do not come
		// back in lockstep and pile onto the same runtime.
		c.mu.Lock()
		c.waiting[conn.Source.ID] = true
		c.mu.Unlock()
		cont, woken := waitOutWake(ctx, jitter(backoff), conn.wake)
		c.mu.Lock()
		delete(c.waiting, conn.Source.ID)
		c.mu.Unlock()
		if !cont {
			return
		}
		if woken {
			// A wake means the world changed (foreground, new network): start
			// the schedule over instead of serving the rest of a long backoff.
			backoff = backoffFirst
			ceiling = backoffCeilingFor(conn.Source)
		} else {
			backoff = nextBackoffTo(backoff, ceiling)
		}
	}
}

func connectionHealthy(connected bool, held time.Duration) bool {
	return connected && held >= backoffResetAfter
}

func backoffCeilingFor(src core.Source) time.Duration {
	if src.Remote || src.ViaHub != "" || src.Transport != "" {
		return backoffMaxRemote
	}
	return backoffMax
}

// nextWait is the delay a reconnect attempt should use. A connection that
// stayed healthy before dropping starts again from the shortest wait; a link
// that keeps failing climbs the schedule instead of being retried every
// second.
func nextWait(backoff time.Duration, healthy bool) time.Duration {
	if healthy {
		return backoffFirst
	}
	return backoff
}

// jitter spreads a delay over the second half of its interval. A fixed delay
// makes every source retry at the same instant after a shared outage; a spread
// one keeps them apart without ever waiting longer than the interval itself.
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	half := d / 2
	return half + time.Duration(rand.Int63n(int64(half)+1))
}

// waitOut is the sleep between two attempts, separate from run so it can be
// tested without starting a connection. It returns whether the wait finished
// without the context ending: a cancelled wait is a shutdown, not a reason to
// try again.
func waitOut(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// waitOutWake is waitOut that also ends when wake receives. It reports whether
// to keep going and whether a wake ended the wait.
func waitOutWake(ctx context.Context, d time.Duration, wake <-chan struct{}) (cont, woken bool) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false, false
	case <-wake:
		return true, true
	case <-t.C:
		return true, false
	}
}

// SetBackground slows periodic re-listing while the window is hidden. Push
// streams stay connected, so changes still arrive; the reconciliation poll is
// only reduced. Showing the window again restores the normal cadence.
func (c *Client) SetBackground(background bool) {
	c.mu.Lock()
	if c.closed || c.background == background {
		c.mu.Unlock()
		return
	}
	c.background = background
	if background {
		c.stopLatencyTimersLocked()
	}
	for _, conn := range c.conns {
		if conn.pace != nil {
			select {
			case conn.pace <- struct{}{}:
			default:
			}
		}
	}
	c.mu.Unlock()
}

func (c *Client) backgrounded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.background
}

// listBaseFor is the base cadence for one connection, slowed in the
// background so a hidden window does not keep a remote link busy.
func (c *Client) listBaseFor(conn *Conn) time.Duration {
	base := listIntervalFor(conn.Source)
	if c.backgrounded() {
		base *= 3
	}
	return base
}

// Wake ends the backoff wait of every connection that is waiting to retry, so
// a phone that just came back to the foreground or changed networks retries
// now rather than after the schedule's delay. Connected sources are not given
// a stale token; their list cadence is refreshed separately.
func (c *Client) Wake() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	for id, conn := range c.conns {
		if conn.wake == nil || !c.waiting[id] {
			continue
		}
		select {
		case conn.wake <- struct{}{}:
		default:
		}
	}
	for _, conn := range c.conns {
		if conn.pace != nil {
			select {
			case conn.pace <- struct{}{}:
			default:
			}
		}
	}
}

// nextBackoff is the doubling rule as a function, so its ceiling is one assertion
// rather than an inference from a retry log.
func nextBackoff(d time.Duration) time.Duration {
	return nextBackoffTo(d, backoffMax)
}

func nextBackoffTo(d, ceiling time.Duration) time.Duration {
	if ceiling <= 0 {
		ceiling = backoffMax
	}
	if d >= ceiling {
		return ceiling
	}
	d *= 2
	if d > ceiling {
		return ceiling
	}
	return d
}

// listSessions runs one List for a connection and lets concurrent callers
// share its answer. The in-flight call is owned by the connection, so one
// caller timing out or reconnecting does not cancel another caller's shared
// read; the connection's own context still cancels it on close.
// listTimeout is how long a source may take to answer its first list.
// Remote history reads aggregate another host's stores (or probe files over
// SSH), so phone links need a much longer budget than a regular handshake.
func listTimeout(src core.Source) time.Duration {
	if src.Kind == core.KindHistory || (src.Remote && src.Kind.ReadOnly()) {
		return 90 * time.Second
	}
	return 20 * time.Second
}

func (c *Client) listSessions(ctx context.Context, conn *Conn) ([]core.Session, error) {
	state := conn.list
	if state == nil {
		state = &connListState{}
		conn.list = state
	}
	state.mu.Lock()
	if flight := state.flight; flight != nil {
		state.mu.Unlock()
		select {
		case <-flight.done:
			return flight.sessions, flight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &listFlight{done: make(chan struct{})}
	state.flight = flight
	state.mu.Unlock()

	base := conn.ctx
	if base == nil {
		base = context.Background()
	}
	listCtx, cancel := context.WithTimeout(base, listTimeout(conn.Source))
	sessions, err := conn.Adapter.List(listCtx)
	cancel()

	flight.sessions, flight.err = sessions, err
	state.mu.Lock()
	if state.flight == flight {
		state.flight = nil
	}
	state.mu.Unlock()
	close(flight.done)
	return sessions, err
}

// pump does one connection's lifetime: read the list, then watch until the
// connection ends. It reports how long the connection stayed up after its
// successful list, so the caller can tell a healthy link from a flap.
func (c *Client) pump(ctx context.Context, conn *Conn) (held time.Duration, err error) {
	sessions, err := c.listSessions(ctx, conn)
	if err != nil {
		return 0, err
	}
	connectedAt := time.Now()
	defer func() { held = time.Since(connectedAt) }()
	c.mu.Lock()
	if c.closed || c.conns[conn.Source.ID] != conn {
		c.mu.Unlock()
		return 0, context.Canceled
	}
	conn.State = StateConnected
	conn.Err = nil
	delete(c.status, conn.Source.ID)
	for i := range sessions {
		sessions[i].Source = conn.Source.ID
		sessions[i].Writable = !sessions[i].TerminalOnly && !sessions[i].ReadOnly && conn.Caps.Has(core.CapSend)
	}
	c.recordTotalLocked(conn, len(sessions))
	c.mergeLocked(conn.Source.ID, sessions)
	// Requests that were already waiting when the window opened must show,
	// not only the ones that arrive while it is open.
	if ap, ok := conn.Adapter.(adapter.Approver); ok {
		for _, ask := range ap.Pending() {
			ask.Source = conn.Source.ID
			c.asks[ask.Key()] = ask
			for i := range c.sessions {
				if c.sessions[i].Source == conn.Source.ID && c.sessions[i].ID == ask.Session {
					c.sessions[i].Status = core.StatusBlocked
					c.sessions[i].Pending = c.pendingForLocked(conn.Source.ID, ask.Session)
				}
			}
		}
	}
	c.mu.Unlock()
	c.scheduleLatencyAfterConnect(conn.Source.ID)
	c.stateChanged()
	c.notify(core.Notice{Source: conn.Source.ID})
	// Rooms are read beside the session list instead of before its notice: a
	// slow groups RPC must not hold up opening the first conversation. The
	// room rows appear when their own read lands.
	if _, ok := conn.Adapter.(adapter.RoomReader); ok {
		go func() {
			c.refreshRooms(ctx, conn, true)
			if ctx.Err() == nil {
				c.notify(core.Notice{Source: conn.Source.ID, RoomsChanged: true})
			}
		}()
	}

	// Push streams do not necessarily include sessions created elsewhere. Keep
	// listing alongside Watch; for non-watch sources this also wakes the app
	// to re-read the selected transcript. This loop dies with the client.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var watchDone chan error
	if w, ok := conn.Adapter.(adapter.Watcher); ok && conn.Caps.Has(core.CapWatch) {
		watchDone = make(chan error, 1)
		go func() {
			watchDone <- w.Watch(ctx, func(n core.Notice) {
				if ctx.Err() != nil {
					return
				}
				n.Source = conn.Source.ID
				c.apply(n)
			})
		}()
	}
	base := c.listBaseFor(conn)
	interval := base
	timer := time.NewTimer(interval)
	defer timer.Stop()
	resetTimer := func(d time.Duration) {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
	}
	for {
		select {
		case <-ctx.Done():
			return 0, nil
		case err := <-watchDone:
			if adapter.IsUnsupported(err) {
				// Older Herdr versions do not expose events.subscribe. Keep the
				// existing list refresh path alive for those runtimes.
				watchDone = nil
				base = c.listBaseFor(conn)
				interval = base
				resetTimer(interval)
				continue
			}
			return 0, err
		case <-conn.pace:
			base = c.listBaseFor(conn)
			interval = base
			resetTimer(interval)
		case <-timer.C:
			changed, err := c.refresh(ctx, conn, false, false)
			if err != nil {
				return 0, err
			}
			base = c.listBaseFor(conn)
			relax := watchDone != nil && !c.sourceActive(conn.Source.ID) && !c.recentNotice(conn.Source.ID)
			interval = nextListInterval(base, interval, !changed, relax)
			timer.Reset(interval)
		}
	}
}

// sourceActive reports whether a source has a turn running or a question
// waiting. A screen-backed runtime's transcript can change without the list
// changing, so an active session keeps the base cadence instead of slowing to
// the idle ceiling.
func (c *Client) sourceActive(id core.SourceID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		if s.Source == id && (s.Status.Running() || s.Status == core.StatusBlocked) {
			return true
		}
	}
	return false
}

// recentNotice reports whether a push notice arrived since the last base
// interval, in which case the reconciliation poll must not relax yet.
func (c *Client) recentNotice(id core.SourceID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := c.lastNotice[id]
	if at.IsZero() {
		return false
	}
	conn := c.conns[id]
	if conn == nil {
		return true
	}
	return time.Since(at) < listIntervalFor(conn.Source)
}

// fail records a connection failure and tells the listeners. reconnecting is
// true for a source that has worked before: the person sees "reconnecting"
// instead of an error, because that is what is happening.
func (c *Client) fail(conn *Conn, err error, reconnecting bool) {
	id := conn.Source.ID
	c.mu.Lock()
	if c.closed || c.conns[id] != conn {
		c.mu.Unlock()
		return
	}
	conn.State, conn.Err = StateError, err
	if reconnecting {
		conn.State = StateReconnecting
	}
	var retired []core.Notice
	if conn.Source.Kind == core.KindACP {
		for key, ask := range c.asks {
			if key.Source == id {
				delete(c.asks, key)
				retired = append(retired, core.Notice{Source: id, Session: ask.Session, AskDone: ask.ID})
			}
		}
	}

	for k := range c.liveStatus {
		if k.Source == id {
			delete(c.liveStatus, k)
		}
	}
	for k := range c.liveWork {
		if k.Source == id {
			delete(c.liveWork, k)
		}
	}
	for k := range c.liveUsage {
		if k.Source == id {
			delete(c.liveUsage, k)
		}
	}
	for i := range c.sessions {
		// A read-only history row keeps its cached route and usage through a
		// network blip: the archive is not producing live readings, and those
		// cached values are still the last accurate description of the file.
		if c.sessions[i].Source == id && !c.sessions[i].ReadOnly {
			c.sessions[i].ContextUsage = nil
			c.sessions[i].TokenUsage = nil
		}
	}
	c.status[id] = err.Error()
	c.mu.Unlock()
	c.stateChanged()
	for _, notice := range retired {
		c.notify(notice)
	}
	c.notify(core.Notice{Source: id, Err: err.Error()})
}

// mergeLocked replaces one source's sessions in the merged list.
func (c *Client) mergeLocked(src core.SourceID, sessions []core.Session) {
	for i := range sessions {
		k := core.SessionKey{Source: src, ID: sessions[i].ID}
		if status, ok := c.liveStatus[k]; ok && c.conns[src] != nil && c.conns[src].Caps.Has(core.CapWatch) {
			sessions[i].Status = status
			for _, prev := range c.sessions {
				if prev.Key() == k && prev.Updated.After(sessions[i].Updated) {
					sessions[i].Updated = prev.Updated
					break
				}
			}
		}
		// The roster's count of what is still running outside the turn is
		// live state the listing cannot carry on its own (a listing endpoint
		// reports the turn, not the work it left behind).
		if work, ok := c.liveWork[k]; ok {
			live := work
			sessions[i].Background = &live
		}
		if c.conns[src] != nil && c.conns[src].Caps.Has(core.CapWatch) {
			if work, ok := c.liveWork[k]; ok {
				sessions[i].Status = sessions[i].Status.WithBackground(work)
			}
		}
		if usage, ok := c.liveUsage[k]; ok {
			mergeUsage(&sessions[i], usage)
		}
		if n := c.pendingForLocked(src, sessions[i].ID); n > 0 {
			sessions[i].Pending, sessions[i].Status = n, core.StatusBlocked
		}
	}
	kept := c.sessions[:0]
	for _, s := range c.sessions {
		if s.Source != src {
			kept = append(kept, s)
		}
	}
	c.sessions = append(kept, sessions...)
	sort.SliceStable(c.sessions, func(i, j int) bool {
		return c.sessions[i].Updated.After(c.sessions[j].Updated)
	})
}

// apply folds a runtime notice into the client's state.
func (c *Client) apply(n core.Notice) { c.applyNotice(n, true) }

func (c *Client) applyNotice(n core.Notice, pushed bool) {
	if n.RoomsChanged {
		c.roomsChanged(n.Source)
		return
	}
	c.applyNoticeIf(n, pushed, nil)
}

// roomsChanged re-reads one source's group chats after the runtime says one
// changed.
//
// The runtime can announce several rooms at once, and a burst of changes (a
// round finishing, three members settling) arrives as a run of events. They are
// coalesced into one read per source per 250ms: the read is a full list plus one
// state call per room, and doing that once per event would turn a busy room into
// a request storm. The delay is short enough that a person does not see the lag.
func (c *Client) roomsChanged(id core.SourceID) {
	c.mu.Lock()
	if c.closed || c.conns[id] == nil {
		c.mu.Unlock()
		return
	}
	if c.roomTimers == nil {
		c.roomTimers = map[core.SourceID]*time.Timer{}
	}
	if c.roomTimers[id] != nil {
		c.mu.Unlock()
		return
	}
	conn := c.conns[id]
	delay := roomRefreshDelay
	if last, ok := c.roomsAt[id]; ok {
		if since := time.Since(last); since < roomRefreshMinGap {
			if wait := roomRefreshMinGap - since; wait > delay {
				delay = wait
			}
		}
	}
	c.roomTimers[id] = time.AfterFunc(delay, func() {
		c.mu.Lock()
		delete(c.roomTimers, id)
		live := !c.closed && c.conns[id] == conn
		c.mu.Unlock()
		if !live {
			return
		}
		c.refreshRooms(conn.ctx, conn, true)
		// The notice keeps the flag: the window has to redraw the room rows and
		// re-read the open room's log, and those are its decisions, not this
		// layer's.
		c.notify(core.Notice{Source: id, RoomsChanged: true})
	})
	c.mu.Unlock()
}

// An application-side successful answer may only retire the exact request it
// answered. Compare and fold under one lock; a newer same-ID request survives.
func (c *Client) applyNoticeIf(n core.Notice, pushed bool, answered *core.Ask) bool {
	c.mu.Lock()
	if answered != nil {
		current, ok := c.asks[answered.Key()]
		if c.closed || !ok || !reflect.DeepEqual(current, *answered) {
			c.mu.Unlock()
			return false
		}
	}
	conn := c.conns[n.Source]
	cacheStatus := pushed && conn != nil && conn.Caps.Has(core.CapWatch)
	if n.SessionInfo != nil && conn != nil {
		info := *n.SessionInfo
		info.Source = n.Source
		info.Writable = !info.TerminalOnly && !info.ReadOnly && conn.Caps.Has(core.CapSend)
		info.Pending = c.pendingForLocked(info.Source, info.ID)
		if info.Pending > 0 {
			info.Status = core.StatusBlocked
		}
		found := false
		for i, session := range c.sessions {
			if session.Key() == info.Key() {
				c.sessions[i] = info
				found = true
				break
			}
		}
		if !found {
			c.sessions = append(c.sessions, info)
		}
	}
	if n.AgentSession != nil && n.Session != "" {
		ref := *n.AgentSession
		for i := range c.sessions {
			if c.sessions[i].Source == n.Source && c.sessions[i].ID == n.Session {
				if ref.Value == "" {
					c.sessions[i].AgentSession = nil
				} else {
					c.sessions[i].AgentSession = &ref
				}
				break
			}
		}
	}
	if !pushed {
		delete(c.liveStatus, core.SessionKey{Source: n.Source, ID: n.Session})
	}
	k := core.SessionKey{Source: n.Source, ID: n.Session}
	if cacheStatus && n.Usage != nil && n.Session != "" && !n.Removed {
		// A newly created session can report its route before the next list
		// carries it. Keep the reading even when the row is not in the list yet,
		// so mergeLocked can attach it when the row arrives instead of dropping
		// the first, most useful reading.
		var session core.Session
		for i := range c.sessions {
			if c.sessions[i].Key() == k {
				session = c.sessions[i]
				break
			}
		}
		if live, ok := c.liveUsage[k]; ok {
			mergeUsage(&session, live)
		}
		mergeUsage(&session, *n.Usage)
		for i := range c.sessions {
			if c.sessions[i].Key() == k {
				c.sessions[i] = session
				break
			}
		}
		c.liveUsage[k] = core.SessionUsage{
			Model: session.Model, Provider: session.Provider, Context: session.ContextUsage,
			TokenUsage: session.TokenUsage,
			Reasoning:  core.Reasoning{Level: session.ThinkingEffort, Raw: session.ThinkingRaw},
		}
	}
	if n.Removed {
		delete(c.liveUsage, k)
		delete(c.liveStatus, k)
		delete(c.liveWork, k)
	} else if cacheStatus && n.Status != "" && n.Session != "" {
		c.liveStatus[k] = n.Status
	} else if cacheStatus && n.Event != nil && n.Session != "" && n.Event.Role == core.RoleAssistant && c.liveStatus[k] != core.StatusBlocked {
		c.liveStatus[k] = core.StatusWorking
	}
	// The roster's live work is its own fact, and it outlives the turn: a
	// notice that names it (even an empty count) replaces what this client
	// knew, so a finished job clears the background word on the next read.
	if n.Background != nil && n.Session != "" && !n.Removed {
		if n.Background.Empty() {
			delete(c.liveWork, k)
		} else {
			c.liveWork[k] = *n.Background
		}
	}
	switch {
	case n.Ask != nil:
		ask := *n.Ask
		ask.Source = n.Source
		c.asks[ask.Key()] = ask
		if cacheStatus {
			c.liveStatus[core.SessionKey{Source: n.Source, ID: ask.Session}] = core.StatusBlocked
		}
		for i := range c.sessions {
			if c.sessions[i].Source == n.Source && c.sessions[i].ID == ask.Session {
				c.sessions[i].Status = core.StatusBlocked
				c.sessions[i].Pending = c.pendingForLocked(n.Source, ask.Session)
			}
		}
	case n.AskDone != "":
		for k := range c.asks {
			if k.Source == n.Source && k.ID == n.AskDone {
				ask := c.asks[k]
				delete(c.asks, k)
				if cacheStatus && c.pendingForLocked(n.Source, ask.Session) == 0 {
					c.liveStatus[core.SessionKey{Source: n.Source, ID: ask.Session}] = core.StatusWorking
				}
				for i := range c.sessions {
					if c.sessions[i].Source == n.Source && c.sessions[i].ID == ask.Session {
						c.sessions[i].Pending = c.pendingForLocked(n.Source, ask.Session)
						if c.sessions[i].Pending == 0 && c.sessions[i].Status == core.StatusBlocked {
							c.sessions[i].Status = core.StatusWorking
						}
					}
				}
			}
		}
	case n.Status != "" || n.Background != nil:
		for i := range c.sessions {
			if c.sessions[i].Source != n.Source || c.sessions[i].ID != n.Session {
				continue
			}
			st := n.Status
			if st == "" {
				st = c.sessions[i].Status
			}
			if work, ok := c.liveWork[k]; ok {
				c.sessions[i].Background = &work
				st = st.WithBackground(work)
			} else {
				c.sessions[i].Background = nil
			}
			if st != "" {
				c.sessions[i].Status = st
				c.sessions[i].Updated = time.Now()
			}
		}
	case n.Removed:
		kept := c.sessions[:0]
		for _, s := range c.sessions {
			if !(s.Source == n.Source && s.ID == n.Session) {
				kept = append(kept, s)
			}
		}
		c.sessions = kept
	}
	if n.Event != nil {
		for i := range c.sessions {
			if c.sessions[i].Source == n.Source && c.sessions[i].ID == n.Session {
				c.sessions[i].Updated = time.Now()
				if n.Status == "" && n.Event.Role == core.RoleAssistant {
					if c.sessions[i].Status == core.StatusIdle || c.sessions[i].Status == core.StatusDone {
						c.sessions[i].Status = core.StatusWorking
					}
				}
				if n.Event.Streaming || n.Status == core.StatusDone {
					if n.Status == core.StatusDone {
						c.sessions[i].Status = core.StatusDone
					}
				}
			}
		}
	}
	if pushed && n.Source != "" {
		if c.lastNotice == nil {
			c.lastNotice = map[core.SourceID]time.Time{}
		}
		c.lastNotice[n.Source] = time.Now()
	}
	c.mu.Unlock()
	c.notify(n)
	return true
}

func mergeUsage(session *core.Session, usage core.SessionUsage) {
	if usage.Model != "" && usage.Model != session.Model {
		session.Model, session.Provider, session.ContextUsage = usage.Model, "", nil
	}
	if usage.Provider != "" && usage.Provider != session.Provider {
		if session.Provider != "" {
			session.ContextUsage = nil
		}
		session.Provider = usage.Provider
	}
	if usage.Context != nil {
		session.ContextUsage = usage.Context
	}
	if usage.TokenUsage != nil {
		session.TokenUsage = usage.TokenUsage
	}
	if usage.Reasoning.Raw != "" || usage.Reasoning.Level != "" {
		session.ThinkingEffort, session.ThinkingRaw = usage.Reasoning.Level, usage.Reasoning.Raw
	}
}

func (c *Client) pendingForLocked(src core.SourceID, session string) int {
	n := 0
	for _, ask := range c.asks {
		if ask.Source == src && ask.Session == session {
			n++
		}
	}
	return n
}

// Subscribe adds a listener for notices. It is called on the goroutine that
// produced the notice, so a listener must not block: the window's listener
// wakes its main loop and returns.
func (c *Client) Subscribe(fn func(core.Notice)) {
	c.mu.Lock()
	c.subs = append(c.subs, fn)
	c.mu.Unlock()
}

// OnStateChange calls fn whenever a connection's state changes. It is what the
// window follows to show a source going offline or coming back; fn runs on the
// goroutine that changed the state.
func (c *Client) OnStateChange(fn func()) {
	c.mu.Lock()
	c.changes = append(c.changes, fn)
	c.mu.Unlock()
}

// stateChanged tells the listeners a connection's state moved.
func (c *Client) stateChanged() {
	c.mu.Lock()
	fs := append([]func(){}, c.changes...)
	c.mu.Unlock()
	for _, fn := range fs {
		fn()
	}
}

func (c *Client) notify(n core.Notice) {
	c.mu.Lock()
	subs := append([]func(core.Notice){}, c.subs...)
	c.mu.Unlock()
	for _, fn := range subs {
		fn(n)
	}
}

// Apply folds a notice the window produced itself, as a stop it asked for, into
// the client's state, and tells the listeners: an action the person took is a
// change like any other.
func (c *Client) Apply(n core.Notice) { c.applyNotice(n, false) }

// Sessions returns the merged list.
func (c *Client) Sessions() []core.Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]core.Session(nil), c.sessions...)
}

// SessionsOf returns one source's rows, newest first, as the sidebar shows
// them.
func (c *Client) SessionsOf(id core.SourceID) []core.Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []core.Session
	for _, session := range c.sessions {
		if session.Source == id {
			out = append(out, session)
		}
	}
	return out
}

// SeedSessions puts a source's local-cached rows in place while its connection
// is still starting. They are visible immediately and replaced by the first
// successful List, so a cold start does not paint an empty sidebar while SSH
// or a relay authenticates.
func (c *Client) SeedSessions(id core.SourceID, sessions []core.Session) {
	if len(sessions) == 0 {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	cached := make([]core.Session, len(sessions))
	for i, s := range sessions {
		s.Source = id
		cached[i] = s
	}
	c.mergeLocked(id, cached)
	c.mu.Unlock()
	c.stateChanged()
}

// Session finds one session.
func (c *Client) Session(k core.SessionKey) (core.Session, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		if s.Source == k.Source && s.ID == k.ID {
			return s, true
		}
	}
	return core.Session{}, false
}

// Asks returns every pending request, oldest first.
func (c *Client) Asks() []core.Ask {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]core.Ask, 0, len(c.asks))
	for _, a := range c.asks {
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// AsksFor returns the pending requests of one session.
func (c *Client) AsksFor(k core.SessionKey) []core.Ask {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []core.Ask
	for _, a := range c.asks {
		if a.Source == k.Source && a.Session == k.ID {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Conn returns a source's connection.
func (c *Client) Conn(id core.SourceID) (*Conn, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	conn, ok := c.conns[id]
	if !ok || c.closed {
		return nil, false
	}
	snapshot := *conn
	return &snapshot, true
}

// Conns returns every connection.
func (c *Client) Conns() []*Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	out := make([]*Conn, 0, len(c.conns))
	for _, conn := range c.conns {
		snapshot := *conn
		out = append(out, &snapshot)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Source.Name < out[j].Source.Name })
	return out
}

// Status returns the last error per source.
func (c *Client) Status() map[core.SourceID]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[core.SourceID]string, len(c.status))
	for k, v := range c.status {
		out[k] = v
	}
	return out
}

// Transcript reads a session's events through its own source.
func (c *Client) Transcript(ctx context.Context, k core.SessionKey, limit int) ([]core.Event, error) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return nil, &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	return conn.Adapter.Transcript(ctx, k.ID, limit)
}

// TranscriptPage reads a page of events before cursor, falling back to full
// Transcript slice pagination when the adapter does not implement TranscriptPager.
func (c *Client) TranscriptPage(ctx context.Context, k core.SessionKey, before string, limit int) (adapter.TranscriptPage, error) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return adapter.TranscriptPage{}, &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	if pager, ok := conn.Adapter.(adapter.TranscriptPager); ok {
		return pager.TranscriptPage(ctx, k.ID, before, limit)
	}
	evs, err := conn.Adapter.Transcript(ctx, k.ID, 0)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	if before != "" {
		cut := -1
		for i, ev := range evs {
			if ev.ID == before {
				cut = i
				break
			}
		}
		if cut < 0 {
			return adapter.TranscriptPage{}, nil
		}
		evs = evs[:cut]
	}
	if limit <= 0 || len(evs) <= limit {
		page := adapter.TranscriptPage{Events: evs, HasMore: false}
		if u, ok := core.AggregateTokenUsage(evs, nil); ok {
			page.TokenUsage = &u
		}
		return page, nil
	}
	start := len(evs) - limit
	page := evs[start:]
	cursor := ""
	if len(page) > 0 {
		cursor = page[0].ID
	}
	out := adapter.TranscriptPage{Events: page, HasMore: start > 0, Cursor: cursor}
	if u, ok := core.AggregateTokenUsage(evs, nil); ok {
		out.TokenUsage = &u
	}
	return out, nil
}

// Send delivers a reply through its source.
func (c *Client) Send(ctx context.Context, k core.SessionKey, text string) error {
	return c.SendWithAttachments(ctx, k, text, nil)
}

// SendWithAttachments submits a prompt together with its files and images.
func (c *Client) SendWithAttachments(ctx context.Context, k core.SessionKey, text string, attachments []core.Attachment) error {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	s, ok := conn.Adapter.(adapter.Sender)
	if !ok {
		return &adapter.Unsupported{What: "send"}
	}
	return s.Send(ctx, core.SendRequest{Session: k.ID, Text: text, Attachments: attachments})
}

// FetchAttachment reads a file staged on the host that runs a source's
// runtime, so an attachment whose path lives there can be previewed here.
func (c *Client) FetchAttachment(ctx context.Context, source core.SourceID, path string, maxBytes int64) ([]byte, error) {
	conn, ok := c.Conn(source)
	if !ok || conn.Adapter == nil {
		return nil, &adapter.Unavailable{Err: errors.New("no connection for " + string(source))}
	}
	fetcher, ok := conn.Adapter.(adapter.AttachmentFetcher)
	if !ok {
		return nil, &adapter.Unsupported{What: "attachment fetch"}
	}
	return fetcher.FetchAttachment(ctx, path, maxBytes)
}

// Commands reads the session's advertised slash command catalog.
func (c *Client) Commands(ctx context.Context, s core.Session) ([]core.Command, error) {
	conn, ok := c.Conn(s.Source)
	if !ok || conn.Adapter == nil {
		return nil, &adapter.Unavailable{Err: errors.New("no connection for " + string(s.Source))}
	}
	lister, ok := conn.Adapter.(adapter.CommandLister)
	if !ok {
		return nil, &adapter.Unsupported{What: "commands"}
	}
	return lister.Commands(ctx, s)
}

// Models reads the models the session's runtime offers.
func (c *Client) Models(ctx context.Context, s core.Session) ([]core.ModelOption, error) {
	conn, ok := c.Conn(s.Source)
	if !ok || conn.Adapter == nil {
		return nil, &adapter.Unavailable{Err: errors.New("no connection for " + string(s.Source))}
	}
	manager, ok := conn.Adapter.(adapter.ModelManager)
	if !ok {
		return nil, &adapter.Unsupported{What: "models"}
	}
	return manager.Models(ctx, s)
}

// SetModel switches the session's model in place.
func (c *Client) SetModel(ctx context.Context, s core.Session, modelID string) error {
	conn, ok := c.Conn(s.Source)
	if !ok || conn.Adapter == nil {
		return &adapter.Unavailable{Err: errors.New("no connection for " + string(s.Source))}
	}
	manager, ok := conn.Adapter.(adapter.ModelManager)
	if !ok {
		return &adapter.Unsupported{What: "model switch"}
	}
	return manager.SetModel(ctx, s, modelID)
}

// Efforts reads the reasoning depths the session's runtime offers.
func (c *Client) Efforts(ctx context.Context, s core.Session) ([]core.EffortOption, error) {
	conn, ok := c.Conn(s.Source)
	if !ok || conn.Adapter == nil {
		return nil, &adapter.Unavailable{Err: errors.New("no connection for " + string(s.Source))}
	}
	manager, ok := conn.Adapter.(adapter.EffortManager)
	if !ok {
		return nil, &adapter.Unsupported{What: "efforts"}
	}
	return manager.Efforts(ctx, s)
}

// SetEffort switches the session's reasoning depth in place.
func (c *Client) SetEffort(ctx context.Context, s core.Session, effortID string) error {
	conn, ok := c.Conn(s.Source)
	if !ok || conn.Adapter == nil {
		return &adapter.Unavailable{Err: errors.New("no connection for " + string(s.Source))}
	}
	manager, ok := conn.Adapter.(adapter.EffortManager)
	if !ok {
		return &adapter.Unsupported{What: "effort switch"}
	}
	return manager.SetEffort(ctx, s, effortID)
}

// RenameSession sets the runtime's own name for one session: a herdr pane
// label or a hermes conversation title. An empty title clears a manual name.
func (c *Client) RenameSession(ctx context.Context, session core.Session, title string) error {
	conn, ok := c.Conn(session.Source)
	if !ok || conn.Adapter == nil {
		return &adapter.Unavailable{Err: errors.New("no connection for " + string(session.Source))}
	}
	renamer, ok := conn.Adapter.(adapter.SessionRenamer)
	if !ok {
		return &adapter.Unsupported{What: "session rename"}
	}
	return renamer.RenameSession(ctx, session, title)
}

// Interrupt stops a turn.
func (c *Client) Interrupt(ctx context.Context, k core.SessionKey) error {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	i, ok := conn.Adapter.(adapter.Interrupter)
	if !ok {
		return &adapter.Unsupported{What: "interrupt"}
	}
	return i.Interrupt(ctx, k.ID)
}

// Answer answers a pending request.
func (c *Client) Answer(ctx context.Context, k core.AskKey, choice string, answers map[string]string, secret string) error {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	ap, ok := conn.Adapter.(adapter.Approver)
	if !ok {
		return &adapter.Unsupported{What: "approve"}
	}
	return ap.Answer(ctx, k, choice, answers, secret)
}

// Expand fetches a truncated tool body.
func (c *Client) Expand(ctx context.Context, k core.SessionKey, eventID string) (string, error) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return "", &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	e, ok := conn.Adapter.(adapter.Expander)
	if !ok {
		return "", &adapter.Unsupported{What: "expand"}
	}
	return e.Expand(ctx, k.ID, eventID)
}

// Create starts a session on one source.
func (c *Client) Create(ctx context.Context, src core.SourceID, opts adapter.CreateOptions) (core.Session, error) {
	conn, ok := c.Conn(src)
	if !ok || conn.Adapter == nil {
		return core.Session{}, &adapter.Unavailable{Err: errors.New("no connection for " + string(src))}
	}
	cr, ok := conn.Adapter.(adapter.Creator)
	if !ok {
		return core.Session{}, &adapter.Unsupported{What: "new session"}
	}
	s, err := cr.Create(ctx, opts)
	if err != nil {
		return core.Session{}, err
	}
	s.Source = src
	return s, nil
}

// Creatable lists the sources that can start a session, which is what the New
// session entry offers.
func (c *Client) Creatable() []core.Source {
	var out []core.Source
	for _, conn := range c.Conns() {
		if conn.State == StateConnected && conn.Caps.Has(core.CapNew) {
			out = append(out, conn.Source)
		}
	}
	return out
}

// Refresh re-lists one source, which is what the Refresh button does.
func (c *Client) Refresh(ctx context.Context, id core.SourceID) error {
	c.mu.Lock()
	conn := c.conns[id]
	ok := !c.closed && conn != nil && conn.Adapter != nil
	c.mu.Unlock()
	if !ok {
		return errors.New("no connection")
	}
	_, err := c.refresh(ctx, conn, true, true)
	if err == nil && conn.pace != nil {
		select {
		case conn.pace <- struct{}{}:
		default:
		}
	}
	return err
}

// Reconcile re-lists one source without forcing a transcript reload when the
// list is identical. Background resyncs after a command or a terminal visit use
// this so an unchanged poll does not start a redundant read or notice.
func (c *Client) Reconcile(ctx context.Context, id core.SourceID) error {
	c.mu.Lock()
	conn := c.conns[id]
	ok := !c.closed && conn != nil && conn.Adapter != nil
	c.mu.Unlock()
	if !ok {
		return errors.New("no connection")
	}
	_, err := c.refresh(ctx, conn, false, false)
	return err
}

// ListHasMore reports whether a paged source has older rows left to load.
func (c *Client) ListHasMore(id core.SourceID) bool {
	conn, ok := c.Conn(id)
	if !ok {
		return false
	}
	pager, ok := conn.Adapter.(adapter.ListPager)
	return ok && pager.ListHasMore()
}

// LoadMore widens a paged source's listing by one step and merges the rows
// into the client, the way a refresh does, so the sidebar extends in place.
func (c *Client) LoadMore(ctx context.Context, id core.SourceID) (bool, error) {
	c.mu.Lock()
	conn := c.conns[id]
	ok := !c.closed && conn != nil && conn.Adapter != nil
	c.mu.Unlock()
	if !ok {
		return false, errors.New("no connection")
	}
	pager, ok := conn.Adapter.(adapter.ListPager)
	if !ok || !pager.ListHasMore() {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout(conn.Source))
	defer cancel()
	stop := context.AfterFunc(conn.ctx, cancel)
	defer stop()
	sessions, err := pager.ListMore(ctx)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	if c.closed || c.conns[id] != conn {
		c.mu.Unlock()
		return false, context.Canceled
	}
	for i := range sessions {
		sessions[i].Source = id
		sessions[i].Writable = false
	}
	c.recordTotalLocked(conn, len(sessions))
	c.mergeLocked(id, sessions)
	c.mu.Unlock()
	c.notify(core.Notice{Source: id})
	return true, nil
}

// ForgetSessionFile asks a runtime-backed source to re-resolve a pane's
// session file on the next transcript read (for /new or /clear typed in a
// terminal).
func (c *Client) ForgetSessionFile(k core.SessionKey) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.State != StateConnected {
		return
	}
	if refresher, ok := conn.Adapter.(adapter.SessionFileRefresher); ok {
		refresher.ForgetSessionFile(k.ID)
	}
}

// refresh re-lists a source and reports whether its sessions changed. force
// marks a user-initiated refresh (the window should reload the open transcript
// even when the list is identical) and rooms forces the slower room read.
func (c *Client) refresh(ctx context.Context, conn *Conn, force, rooms bool) (bool, error) {
	id := conn.Source.ID
	ctx, cancel := context.WithTimeout(ctx, listTimeout(conn.Source))
	defer cancel()
	stop := context.AfterFunc(conn.ctx, cancel)
	defer stop()
	sessions, err := c.listSessions(ctx, conn)
	if err != nil {
		if ctx.Err() != context.Canceled {
			// A refresh of an established connection is a reconnect: the
			// source has worked, and it is the link that went away.
			c.fail(conn, err, conn.State == StateConnected)
		}
		return false, err
	}
	c.mu.Lock()
	if c.closed || c.conns[id] != conn {
		c.mu.Unlock()
		return false, context.Canceled
	}
	before := c.sourceSessionsLocked(id)
	wasConnected := conn.State == StateConnected
	conn.State, conn.Err = StateConnected, nil
	delete(c.status, id)
	for i := range sessions {
		sessions[i].Source = id
		sessions[i].Writable = !sessions[i].TerminalOnly && !sessions[i].ReadOnly && conn.Caps.Has(core.CapSend)
		if pending := c.pendingForLocked(id, sessions[i].ID); pending > 0 {
			sessions[i].Pending = pending
			sessions[i].Status = core.StatusBlocked
		}
	}
	c.recordTotalLocked(conn, len(sessions))
	c.mergeLocked(id, sessions)
	after := c.sourceSessionsLocked(id)
	changed := !reflect.DeepEqual(before, after)
	if force {
		c.lastNotice[id] = time.Now()
	}
	c.mu.Unlock()
	if !wasConnected {
		c.scheduleLatencyAfterConnect(id)
	}
	c.refreshRooms(ctx, conn, force || rooms)
	// An identical list is not proof the open transcript is unchanged while a
	// turn is still running: a file-backed agent appends intermediate replies and
	// tool rows without changing any session field. Keeping the notice marked
	// changed makes the window reload the transcript on the active cadence
	// instead of waiting for the final working -> done status edge.
	if force || changed || c.sourceActive(id) {
		c.notify(core.Notice{Source: id})
	} else {
		c.notify(core.Notice{Source: id, Unchanged: true})
	}
	return changed, nil
}

func (c *Client) sourceSessionsLocked(id core.SourceID) []core.Session {
	var out []core.Session
	for _, s := range c.sessions {
		if s.Source == id {
			out = append(out, s)
		}
	}
	return out
}

// refreshRooms re-reads one source's group chats.
//
// It runs after the session list because the two are independent: a room is
// not a session, and a runtime that has no rooms is not a runtime that failed.
// A connection without RoomReader, or one whose runtime refuses the groups
// methods, simply keeps no rooms, and the sidebar draws no room section.
func (c *Client) refreshRooms(ctx context.Context, conn *Conn, force bool) {
	reader, ok := conn.Adapter.(adapter.RoomReader)
	if !ok {
		return
	}
	id := conn.Source.ID
	c.mu.Lock()
	if !force {
		if last := c.roomsAt[id]; !last.IsZero() && time.Since(last) < roomsReconcileInterval(conn.Source) {
			c.mu.Unlock()
			return
		}
	}
	// Record the attempt, not just the success, so a failing room read is on
	// the same cadence instead of hammering the gateway every list tick.
	c.roomsAt[id] = time.Now()
	c.mu.Unlock()
	rooms, err := reader.Rooms(ctx)
	// Unsupported is "this runtime has no groups", which is not a failure: the
	// section is absent, and nothing is reported to the person. A cancelled read
	// says nothing either way.
	if adapter.IsUnsupported(err) || ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.conns[conn.Source.ID] != conn {
		return
	}
	if err != nil {
		// A real failure is kept out of the connection's health — the session
		// list is fine — and is what the line under the room section says. It is
		// not permission to forget the rooms: a failed read is not a disbanded
		// room, so an empty answer leaves the last known ones in place.
		//
		// The line is only worth drawing when nothing came back at all. A read
		// that answered for some rooms is degraded, not unavailable, and saying
		// "unavailable" over a section that is drawing rooms would be a lie the
		// person can see through.
		if len(rooms) == 0 {
			c.roomErr[conn.Source.ID] = err
			return
		}
		// A partial answer still carries the state of every room that answered,
		// which is the half that would otherwise be lost.
	} else {
		// A read that worked is what retires the last failure: the line describes
		// a state, and the state has ended.
		delete(c.roomErr, conn.Source.ID)
	}
	for i := range rooms {
		rooms[i].Source = conn.Source.ID
	}
	c.rooms[conn.Source.ID] = rooms
}

// Rooms returns every source's group chats, newest activity first.
func (c *Client) Rooms() []core.Room {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	var out []core.Room
	for _, rooms := range c.rooms {
		out = append(out, rooms...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

// Room finds one room by its session-shaped key.
func (c *Client) Room(k core.SessionKey) (core.Room, bool) {
	id, ok := core.RoomIDOf(k)
	if !ok {
		return core.Room{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.rooms[k.Source] {
		if r.ID == id {
			return r, true
		}
	}
	return core.Room{}, false
}

// RoomTranscript reads a room's conversation through the connection that hosts
// it, on the same path a session transcript takes.
func (c *Client) RoomTranscript(ctx context.Context, k core.SessionKey, limit int) (adapter.TranscriptPage, error) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return adapter.TranscriptPage{}, &adapter.Unavailable{Err: errors.New("no connection for " + string(k.Source))}
	}
	reader, ok := conn.Adapter.(adapter.RoomReader)
	if !ok {
		return adapter.TranscriptPage{}, &adapter.Unsupported{What: "group chats"}
	}
	return reader.RoomTranscript(ctx, k, limit)
}

// RoomErr is why a source's group chats could not be read, when that was a real
// failure rather than a runtime without groups. It is kept apart from the
// connection's own error because the session list can be perfectly healthy while
// the groups read fails, and the sidebar has to be able to say the one without
// claiming the other.
func (c *Client) RoomErr(id core.SourceID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	return c.roomErr[id]
}

// recordTotalLocked keeps a source's own count of its listing when it has one.
// A source that reads in pages reports a total larger than the rows it returned,
// and the sidebar's count must say that number rather than the page's length.
func (c *Client) recordTotalLocked(conn *Conn, listed int) {
	if reporter, ok := conn.Adapter.(adapter.ListReporter); ok {
		if n := reporter.ListTotal(); n > 0 {
			c.totals[conn.Source.ID] = n
			return
		}
	}
	c.totals[conn.Source.ID] = listed
}

// ListTotalOf reports how many sessions one source says its listing holds, and
// whether it said anything at all. It is what the sidebar's heading counts: the
// source's own number, not the rows this window happens to have read.
func (c *Client) ListTotalOf(id core.SourceID) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.totals[id]
	return n, ok && n > 0
}

// Remove detaches one source, cancelling its poll loop and closing its
// adapter. The window uses this when a sidebar module is hidden so its
// adapter stops reading files, polling or holding a socket.
func (c *Client) Remove(id core.SourceID) {
	c.remove(id, false)
}

// RemoveHistory detaches a read-only source without interrupting live runtimes.
func (c *Client) RemoveHistory(id core.SourceID) {
	c.remove(id, true)
}

func (c *Client) remove(id core.SourceID, readOnlyOnly bool) {
	c.mu.Lock()
	conn := c.conns[id]
	if c.closed || conn == nil || (readOnlyOnly && !conn.Source.Kind.ReadOnly()) {
		c.mu.Unlock()
		return
	}
	c.cancels[id]()
	delete(c.cancels, id)
	delete(c.conns, id)
	delete(c.status, id)
	delete(c.totals, id)
	delete(c.rooms, id)
	delete(c.roomErr, id)
	delete(c.roomsAt, id)
	delete(c.waiting, id)
	delete(c.lastNotice, id)
	if st := c.latency[id]; st != nil {
		if st.timerStop != nil {
			st.timerStop()
			st.timerStop = nil
		}
		st.timerGen++
	}
	delete(c.latency, id)
	delete(c.probes, id)
	c.mergeLocked(id, nil)
	a := conn.Adapter
	c.mu.Unlock()
	if a != nil {
		_ = a.Close()
	}
	c.notify(core.Notice{Source: id})
}

// Close releases every connection.
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.searchClosed)
	c.stopLatencyTimersLocked()
	for _, cancel := range c.cancels {
		cancel()
	}
	var adapters []adapter.Adapter
	for _, conn := range c.conns {
		if conn.Adapter != nil {
			adapters = append(adapters, conn.Adapter)
		}
	}
	c.mu.Unlock()
	for _, a := range adapters {
		a.Close()
	}
}

// SplitKey splits the "source\x00id" form Search returns.
func SplitKey(s string) (core.SourceID, string) {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return core.SourceID(s[:i]), s[i+1:]
	}
	return "", s
}

// ReadScreen is deliberately separate from Transcript: terminal capability
// alone is not a license to show history or create a local shell instead.
func (c *Client) ReadScreen(ctx context.Context, k core.SessionKey) (adapter.Screen, error) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.State != StateConnected {
		return adapter.Screen{}, &adapter.Unavailable{Err: errors.New("source is not connected")}
	}
	reader, ok := conn.Adapter.(adapter.ScreenReader)
	if !ok || !conn.Caps.Has(core.CapTerminal) {
		return adapter.Screen{}, &adapter.Unsupported{What: "original terminal screen"}
	}
	if _, ok := c.Session(k); !ok {
		return adapter.Screen{}, &adapter.NoSession{ID: k.ID}
	}
	var screen adapter.Screen
	var err error
	if fresh, ok := conn.Adapter.(adapter.ScreenFreshReader); ok {
		screen, err = fresh.ReadScreenFresh(ctx, k.ID)
	} else {
		screen, err = reader.ReadScreen(ctx, k.ID)
	}
	if err != nil {
		return adapter.Screen{}, err
	}
	if screen.Target != k.ID {
		return adapter.Screen{}, errors.New("screen target mismatch")
	}
	return screen, nil
}

// Layout reads the geometry of the tab holding a session. A runtime that cannot
// report a layout answers Unsupported, and the window falls back to showing one
// pane.
func (c *Client) Layout(ctx context.Context, k core.SessionKey) (adapter.Layout, error) {
	conn, ok := c.Conn(k.Source)
	if !ok || conn.State != StateConnected {
		return adapter.Layout{}, &adapter.Unavailable{Err: errors.New("source is not connected")}
	}
	layouter, ok := conn.Adapter.(adapter.Layouter)
	if !ok {
		return adapter.Layout{}, &adapter.Unsupported{What: "pane layout"}
	}
	s, ok := c.Session(k)
	if !ok {
		return adapter.Layout{}, &adapter.NoSession{ID: k.ID}
	}
	return layouter.Layout(ctx, s)
}

// ResizeSplit asks the runtime to move the divider beside a pane, growing or
// shrinking it by amount. The returned layout is the tab's new geometry.
func (c *Client) ResizeSplit(ctx context.Context, expected core.Session, direction adapter.SplitResizeDirection, amount float64) (adapter.Layout, error) {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return adapter.Layout{}, err
	}
	resizer, ok := conn.Adapter.(adapter.SplitResizer)
	if !ok {
		return adapter.Layout{}, &adapter.Unsupported{What: "pane resize"}
	}
	return resizer.ResizeSplit(ctx, s, direction, amount)
}

func (c *Client) terminalTarget(expected core.Session) (*Conn, core.Session, error) {
	conn, ok := c.Conn(expected.Source)
	if !ok || conn.State != StateConnected {
		return nil, core.Session{}, &adapter.Unavailable{Err: errors.New("source is not connected")}
	}
	s, ok := c.Session(expected.Key())
	if !ok || s.Workspace != expected.Workspace || s.Tab != expected.Tab || s.TerminalID != expected.TerminalID {
		return nil, core.Session{}, &adapter.NoSession{ID: expected.ID}
	}
	return conn, s, nil
}

// SendTerminalInput verifies the selected pane against the current inventory.
func (c *Client) SendTerminalInput(ctx context.Context, expected core.Session, text string) error {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return err
	}
	input, ok := conn.Adapter.(adapter.TerminalInput)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return &adapter.Unsupported{What: "terminal input"}
	}
	return input.SendTerminalInput(ctx, s, text)
}

// SendTerminalKeys writes one keyboard event to a verified pane.
func (c *Client) SendTerminalKeys(ctx context.Context, expected core.Session, text string, keys ...string) error {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return err
	}
	input, ok := conn.Adapter.(adapter.TerminalKeys)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return &adapter.Unsupported{What: "terminal keyboard"}
	}
	return input.SendTerminalKeys(ctx, s, text, keys...)
}

// SendTerminalBytes forwards the native terminal's encoded keyboard or mouse
// input to a verified pane without reinterpreting the byte sequence.
func (c *Client) SendTerminalBytes(ctx context.Context, expected core.Session, data []byte) error {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return err
	}
	input, ok := conn.Adapter.(adapter.TerminalByteSender)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return &adapter.Unsupported{What: "terminal byte input"}
	}
	return input.SendTerminalBytes(ctx, s, data)
}

// SetTerminalOutput attaches the native terminal's ANSI frame sink to a
// verified pane. The adapter invokes it from its transport reader.
func (c *Client) SetTerminalOutput(expected core.Session, onFrame func([]byte), onClose func(error)) {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return
	}
	if sink, ok := conn.Adapter.(adapter.TerminalOutputSink); ok && conn.Caps.Has(core.CapTerminal) {
		sink.SetTerminalOutput(s, onFrame, onClose)
	}
}

// SendTerminalPointer forwards one structured pointer report to a verified pane.
// The runtime encodes it for the mouse mode its program asked for, so a click on
// a program that takes the mouse reaches the program and a click on one that
// does not stays a selection here.
func (c *Client) SendTerminalPointer(ctx context.Context, expected core.Session, ev adapter.PointerEvent) error {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return err
	}
	pointer, ok := conn.Adapter.(adapter.TerminalPointer)
	if !ok || !conn.Caps.Has(core.CapTerminal) {
		return &adapter.Unsupported{What: "terminal pointer input"}
	}
	return pointer.SendTerminalPointer(ctx, s, ev)
}

// SetTerminalMouse attaches the native terminal's sink for whether the pane's
// program takes the mouse. The adapter invokes it from its transport reader.
func (c *Client) SetTerminalMouse(expected core.Session, onMouse func(bool)) {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return
	}
	if reporter, ok := conn.Adapter.(adapter.TerminalMouseReporter); ok && conn.Caps.Has(core.CapTerminal) {
		reporter.SetTerminalMouse(s, onMouse)
	}
}

// SetTerminalClipboard attaches the sink for OSC 52 clipboard writes the
// runtime forwards from the controlled pane. The adapter invokes it from its
// transport reader.
func (c *Client) SetTerminalClipboard(expected core.Session, onCopy func(string)) {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return
	}
	if reporter, ok := conn.Adapter.(adapter.TerminalClipboardReporter); ok && conn.Caps.Has(core.CapTerminal) {
		reporter.SetTerminalClipboard(s, onCopy)
	}
}

// ForegroundProgram reports the program the terminal's pane runs, for the
// adapters that can say. An adapter that cannot reports "".
func (c *Client) ForegroundProgram(ctx context.Context, expected core.Session) string {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return ""
	}
	fg, ok := conn.Adapter.(adapter.TerminalForeground)
	if !ok || !conn.Caps.Has(core.CapTerminal) {
		return ""
	}
	program, err := fg.ForegroundProgram(ctx, s)
	if err != nil {
		return ""
	}
	return program
}

// ReadTerminalSelection reads the text of a range of the terminal's buffer. A
// caller that gets Unsupported has to fall back on what it rendered itself.
func (c *Client) ReadTerminalSelection(ctx context.Context, expected core.Session, anchorRow, anchorCol, cursorRow, cursorCol int) (string, error) {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return "", err
	}
	reader, ok := conn.Adapter.(adapter.TerminalSelectionReader)
	if !ok || !conn.Caps.Has(core.CapTerminal) {
		return "", &adapter.Unsupported{What: "reading a terminal selection"}
	}
	return reader.ReadTerminalSelection(ctx, s, anchorRow, anchorCol, cursorRow, cursorCol)
}

// ResizeTerminal reports the native terminal grid size to an adapter that can
// keep the remote PTY geometry synchronized with its actual view.
func (c *Client) ResizeTerminal(ctx context.Context, expected core.Session, cols, rows, cellWidth, cellHeight int) error {
	conn, s, err := c.terminalTarget(expected)
	if err != nil {
		return err
	}
	resizer, ok := conn.Adapter.(adapter.TerminalResizer)
	if !ok || !conn.Caps.Has(core.CapTerminal) {
		return &adapter.Unsupported{What: "terminal resize"}
	}
	return resizer.ResizeTerminal(ctx, s, cols, rows, cellWidth, cellHeight)
}

// ReleaseTerminal releases a remote terminal control stream, if the source
// provides one. It does not require the pane to remain in the current list.
func (c *Client) ReleaseTerminal(expected core.Session) {
	conn, ok := c.Conn(expected.Source)
	if !ok {
		return
	}
	if resizer, ok := conn.Adapter.(adapter.TerminalResizer); ok {
		resizer.ReleaseTerminal(expected)
	}
}
