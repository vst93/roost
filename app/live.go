package main

// The hub's push feed (M3-H5): in hub mode the window listens to
// <hub>/api/v1/events instead of asking for the session list again.
//
// The wire format is docs/M6-H3.md §4.1's, unchanged:
//
//	: roost hub events
//	: ping                                   (a comment: a heartbeat, every 15 s)
//	event: status
//	data: {"type":"status","session_id":"w3B:p1","text":"idle→working", …}
//
// This file is the client half of that: one connection, one goroutine, a
// reconnect with exponential backoff, and two callbacks — one per session
// status, one for "the feed came back, re-read everything".
//
// It runs only when the Source is a hub (an *httpSource): the direct local
// read has no feed, and a test's fake Source has none either (D0: the window
// talks to the hub the user configured, and to nothing else).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
)

// The feed's clocks. A dropped connection is retried at 1 s, then 2, 4 … up to
// 30 s: a hub that restarted is picked up in a second, and a hub that is gone
// does not get a request every second for as long as the window is open.
//
// They are variables so a test can watch a reconnect in milliseconds; nothing
// in the app writes them.
var (
	liveBackoffMin = 1 * time.Second
	liveBackoffMax = 30 * time.Second
)

// liveIdle is how long one connection may carry nothing at all — not a frame,
// not even a heartbeat comment — before the window treats it as dead and
// reconnects (M38-B7).
//
// Silence is not an error the transport reports. A half-open connection never
// produces a read error: a laptop that changed Wi-Fi, a NAT that forgot the
// flow, a browser tab the OS put to sleep, a cable pulled out on the far side.
// Without this the feed sat on a socket with nobody on the other end and every
// status dot froze until the window was restarted — the browser smoke test hit
// exactly that (Chromium's offline emulation keeps the request pending, so the
// app never saw an error and never reconnected).
//
// The hub sends `: ping` every Heartbeat (15 s by default), so three of them
// missing is a fact rather than a guess. A hub started with a larger
// `--heartbeat` is reconnected every liveIdle; that is cheap (the reconnect
// carries Last-Event-ID, so the hub replays from its ring and the session list
// is not re-read) and the app has no way to ask a hub for its heartbeat.
//
// It is a variable for the same reason as the backoff: a test sets it to
// milliseconds.
var liveIdle = 45 * time.Second

// liveMaxFrame caps one line of the stream. A status frame is ~200 bytes; a
// megabyte is "not a roost hub" territory, and the cap is what keeps a broken
// stream from growing a buffer without end.
const liveMaxFrame = 1 << 20

// liveHandlers is what the feed reports. They run on the feed's own goroutine,
// so the app hands each one to ui.Post: a signal is written on the main thread
// only.
type liveHandlers struct {
	// Status is one `event: status` frame, as the hub sent it: SessionID names
	// the session, Text is "<from>→<to>" (docs/M6-H3.md §3.2).
	Status func(proto.Event)
	// Refresh is the feed saying it reconnected (`meta` / `resubscribed`):
	// events may have been missed while it was down, so the list is read again.
	Refresh func()
}

// liveFeed is one hub's event stream: it connects, reads frames, and
// reconnects until its context ends.
type liveFeed struct {
	base  string // no trailing slash
	token string
	// apiRoot is where this feed's events live: /api/v1 for the primary agent,
	// /api/v1/agents/{name} for one mounted beside it (M20-H11). A feed belongs
	// to one agent for its whole life — switching agents replaces the feed —
	// so a mounted agent's status frames cannot land on the primary's rows.
	apiRoot string
	client  *http.Client
	on      liveHandlers
	// min and max are the backoff's bounds (liveBackoffMin/Max; a test sets
	// them to milliseconds).
	min, max time.Duration
	// idle is how long a connection may stay silent before it is presumed dead
	// (liveIdle; a test sets it to milliseconds).
	idle time.Duration

	// Stats, for the report and for a log line when something is off. The feed
	// has its own goroutine, so they are read under mu.
	mu       sync.Mutex
	connects int // connections that opened
	ignored  int // frames of a type or shape this client does nothing with
	lastErr  string
	// lastID is the id of the newest frame this client has seen, sent back as
	// Last-Event-ID so a reconnect resumes instead of re-reading (M17-H8).
	// Only the feed's own goroutine touches it.
	lastID string
}

// newLiveFeed is the feed for a hub: the same base and token the HTTP source
// uses, so there is one place a hub is addressed.
func newLiveFeed(base, token, apiRoot string, on liveHandlers) *liveFeed {
	if apiRoot == "" {
		apiRoot = "/api/v1"
	}
	return &liveFeed{
		base:    base,
		token:   strings.TrimSpace(token),
		apiRoot: apiRoot,
		client:  &http.Client{}, // no Client.Timeout: the stream is open-ended
		on:      on,
		min:     liveBackoffMin,
		max:     liveBackoffMax,
		idle:    liveIdle,
	}
}

// stats is a snapshot of the feed's counters (connects, ignored frames, the
// last transport error).
func (f *liveFeed) stats() (connects, ignored int, lastErr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connects, f.ignored, f.lastErr
}

// run reads the stream until ctx ends, reconnecting in between. It returns when
// ctx is done — the window closed, or another hub was saved — so the goroutine
// that runs it ends with the connection.
func (f *liveFeed) run(ctx context.Context) {
	delay := f.min
	for {
		start := time.Now()
		frames, err := f.stream(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			f.fail(err)
		}
		// A connection that carried something, or one that simply stayed up, is
		// a hub that is there: the next drop starts the backoff over. One that
		// opens and hangs up at once is a hub in trouble, and keeps backing off.
		if frames > 0 || time.Since(start) >= f.min {
			delay = f.min
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, f.max)
	}
}

// stream opens one connection and reads frames from it until it ends. frames is
// how many complete frames it carried, which is what tells a working connection
// from one that was refused (0 frames, an error at once).
func (f *liveFeed) stream(ctx context.Context) (frames int, err error) {
	// This connection gets its own cancel: the watchdog below uses it to end a
	// read that is never going to return, without touching the feed's own ctx
	// (the goroutine that runs it must survive a dead connection).
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, f.base+f.apiRoot+"/events", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-store")
	if f.token != "" {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}
	// Resume: the hub replays the frames after this id. A hub too old to know
	// the header ignores it and sends a fresh stream, which is what happened
	// before this existed.
	if f.lastID != "" {
		req.Header.Set("Last-Event-ID", f.lastID)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// A rejected token, a wrong address: the reason is the status, and the
		// body is the hub's error envelope. Read a little of it for the log.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, hubMaxErrBody))
		return 0, fmt.Errorf("hub: events %s %s", resp.Status, oneLine(string(body)))
	}
	f.mu.Lock()
	f.connects++
	f.mu.Unlock()

	// The watchdog (M38-B7): a stream that stops talking has to be noticed by
	// this side, because no transport will notice for us. It is reset by every
	// line that arrives — heartbeats included, which is why the hub's `: ping`
	// is not decoration. When it fires, silent is set first so the error this
	// function returns says "no data" instead of a bare "context canceled".
	var silent atomic.Bool
	watchdog := time.AfterFunc(f.idle, func() {
		silent.Store(true)
		cancel()              // abort the request
		_ = resp.Body.Close() // and the body, for a transport that ignores the abort
	})
	defer watchdog.Stop()

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 4096), liveMaxFrame)
	var (
		event string
		data  []byte
		// frameID is the id of the frame being read. It becomes f.lastID only
		// on the blank line that ends the frame (see the "id:" case).
		frameID string
	)
	for sc.Scan() {
		watchdog.Reset(f.idle)
		line := sc.Text()
		switch {
		case line == "":
			// A blank line ends the frame. A stream of comments (the hub's
			// heartbeats) sends none, which is exactly right.
			if frameID != "" {
				f.lastID = frameID
				frameID = ""
			}
			if event != "" {
				f.frame(event, data)
				frames++
			}
			event, data = "", data[:0]
		case strings.HasPrefix(line, ":"):
			// A comment: `: roost hub events`, `: ping`, `: watch unavailable`.
			// Nothing to do with it; its absence is what a dead stream looks
			// like, and that shows up as a read error.
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			d := strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")
			if len(data) > 0 {
				data = append(data, '\n') // SSE: several data lines are one value
			}
			data = append(data, d...)
		case strings.HasPrefix(line, "id:"):
			// The resume point, buffered until the frame that carries it is
			// complete. A frame cut in half — the hub writes `id:` before the
			// body, and a reset can land between them — must not move the
			// resume point past itself: the reconnect would say "I have 7",
			// the hub would replay 8 onwards, and frame 7 would be gone. This
			// is also what the WHATWG EventSource parser does (the id is
			// applied when the event is dispatched, M100-T3).
			//
			// Kept as text: the hub owns the id space, and an id this client
			// cannot read is still one it must not lose.
			if id := strings.TrimSpace(strings.TrimPrefix(line, "id:")); id != "" {
				frameID = id
			}
		case strings.HasPrefix(line, "retry:"):
			// The hub's reconnect hint. This feed has its own backoff (1 s → 30 s,
			// liveBackoffMin/Max), which the app can see and tune; the hint is
			// accepted on the wire and deliberately not obeyed.
		}
	}
	if err := sc.Err(); err != nil {
		if silent.Load() {
			return frames, fmt.Errorf("hub: no data for %s (connection presumed dead)", f.idle)
		}
		return frames, err
	}
	if silent.Load() {
		return frames, fmt.Errorf("hub: no data for %s (connection presumed dead)", f.idle)
	}
	return frames, io.EOF
}

// frame handles one complete `event:` / `data:` pair.
//
// `status` moves one session's dot; `meta` with text "resubscribed" is the feed
// saying it came back, which is the one case where the whole list is read again
// (events may have been missed while it was down). Everything else — a pane
// closed, an event type this client does not know, a frame that does not parse
// — is counted and ignored: the transcript and the list are read on demand, and
// a feed this app does not understand must not change what is on screen.
func (f *liveFeed) frame(event string, data []byte) {
	switch proto.EventType(event) {
	case proto.EventStatus:
		var ev proto.Event
		if err := json.Unmarshal(data, &ev); err != nil || ev.SessionID == "" {
			f.ignore()
			return
		}
		if f.on.Status != nil {
			f.on.Status(ev)
		}
	case proto.EventMeta:
		var ev proto.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			f.ignore()
			return
		}
		if strings.EqualFold(strings.TrimSpace(ev.Text), liveResubscribed) {
			if f.on.Refresh != nil {
				f.on.Refresh()
			}
			return
		}
		f.ignore()
	default:
		f.ignore()
	}
}

// liveResubscribed is the transport's own reconnect notice (M6-H3 §2.2).
const liveResubscribed = "resubscribed"

// statusFromEvent is the status a status frame reports. herdr reports the new
// value only and roost's event carries both sides ("idle→working"), so the
// status is what follows the arrow; a frame that is just a status is taken as
// one. Anything unrecognised is Unknown, never a guess (PLAN.md D2), and a
// frame with no text at all is not a status (ok is false).
func statusFromEvent(ev proto.Event) (proto.Status, bool) {
	text := strings.TrimSpace(ev.Text)
	if text == "" {
		return proto.StatusUnknown, false
	}
	if i := strings.LastIndex(text, "→"); i >= 0 {
		text = strings.TrimSpace(text[i+len("→"):])
	}
	switch proto.Status(strings.ToLower(text)) {
	case proto.StatusIdle:
		return proto.StatusIdle, true
	case proto.StatusWorking:
		return proto.StatusWorking, true
	case proto.StatusBlocked:
		return proto.StatusBlocked, true
	case proto.StatusDone:
		return proto.StatusDone, true
	}
	return proto.StatusUnknown, true
}

// ignore counts a frame this client does nothing with.
func (f *liveFeed) ignore() {
	f.mu.Lock()
	f.ignored++
	f.mu.Unlock()
}

// fail remembers why the last connection ended, and logs the first one: a hub
// that is down is a line in the log, not a dialog (the list says the same thing
// in its own words when a read fails).
func (f *liveFeed) fail(err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
		return
	}
	msg := err.Error()
	f.mu.Lock()
	changed := f.lastErr != msg
	f.lastErr = msg
	f.mu.Unlock()
	if changed {
		log.Printf("roost: live events: %s (retrying)", msg)
	}
}

// oneLine flattens a body for a log line: a hub's error envelope is one short
// JSON object, and a newline in it would split the line.
func oneLine(s string) string {
	s = strings.TrimSpace(s)
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

// ── the window's side ──────────────────────────────────────────────────────

// startLive connects the window to its hub's feed, replacing one already
// running. A Source with no feed — the local service read, a test's fake —
// starts nothing: the window talks to the hub the user configured, and to no
// other process (D0).
//
// It runs on the main thread, before the first list load. The connection itself
// is a goroutine, and it ends when stopLive cancels it: a window that closes, or
// a hub that is replaced, leaves nothing behind.
func (s *state) startLive() {
	s.stopLive() // which makes anything the old feed posted stale
	src, ok := s.source().(*httpSource)
	if !ok || src == nil {
		return
	}
	// M96-S13: a channel the hub said does not push gets no connection. This is
	// checked here (and not only where the answer lands) so that the rule is one
	// place: nothing in the window may open a stream an adapter cannot feed.
	// Since M97-S14 the answer is also what lets a feed start at all (below), so
	// on the startup path this guard is the second half of one decision rather
	// than a late correction of a stream already opened.
	if s.pushOff != nil && s.pushOff.Peek() {
		s.liveWanted = false
		log.Printf("roost: no live events %s%s/events: this channel does not push", src.base, src.apiRoot())
		return
	}
	// M97-S14: and a feed is not opened until the hub has answered
	// /api/v1/agents. The answer decides whether there is anything on the other
	// end of it (the `watch` bit above), so opening first and closing later costs
	// a request that was knowably pointless. loadAgents runs right after this
	// start at both call sites, and applyAgentCaps opens the feed when the answer
	// lands — including when the answer is a failure, which is how a hub older
	// than M19-H10 keeps its feed.
	if !s.agentsSettled {
		s.liveWanted = true
		log.Printf("roost: live events %s%s/events: waiting for the hub to say which agent it serves", src.base, src.apiRoot())
		return
	}
	s.liveWanted = false
	gen := s.liveGen
	ctx, cancel := context.WithCancel(context.Background())
	feed := newLiveFeed(src.base, src.token, src.apiRoot(), liveHandlers{
		Status: func(ev proto.Event) {
			// The feed's goroutine: the signal is written on the main thread.
			ui.Post(func() {
				if s.liveGen == gen {
					s.applyLiveStatus(ev)
				}
			})
		},
		Refresh: func() {
			ui.Post(func() {
				if s.liveGen == gen {
					s.loadSessions()
				}
			})
		},
	})
	done := make(chan struct{})
	s.liveMu.Lock()
	s.liveCancel, s.liveDone, s.liveFeed = cancel, done, feed
	s.liveMu.Unlock()
	log.Printf("roost: live events %s%s/events", src.base, src.apiRoot())
	go func() {
		defer close(done)
		feed.run(ctx)
	}()
}

// stopLive closes the feed, if one is running: the connection goes, and the
// goroutine behind it ends. It does not wait — the main thread must not block on
// a socket — but the feed's goroutine returns as soon as the request is
// cancelled, and liveStopped is how a test waits for exactly that.
func (s *state) stopLive() {
	s.liveMu.Lock()
	cancel := s.liveCancel
	s.liveCancel = nil
	s.liveMu.Unlock()
	// A feed that was still being held back is not wanted any more either: the
	// caller is replacing or ending this channel (M97-S14).
	s.liveWanted = false
	// A frame the feed already posted is the old feed's: it must not land in the
	// list a new hub is loading (the same rule as listGen's, for the same
	// reason).
	s.liveGen++
	if cancel != nil {
		cancel()
	}
}

// liveStopped is the channel that closes when the feed's goroutine has ended
// (nil when no feed ever ran).
func (s *state) liveStopped() <-chan struct{} {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	return s.liveDone
}

// applyLiveStatus moves one session's dot to the status a pushed frame reports.
//
// It is deliberately not a refresh: the list is copied, one element is changed,
// and the copy is set. Everything else on screen — the selected row, the
// transcript, where the list is scrolled — belongs to other signals and is not
// touched, and the list's rows are keyed by session id, so the row that changed
// is the only one that is drawn again.
func (s *state) applyLiveStatus(ev proto.Event) {
	// A status frame carrying a request id is the agent's own "I am blocked on
	// you" — hermes' approval/clarify arrive as that status event with the id an
	// answer must carry (docs/M7-H1.md §3). This is how a request that lands
	// while the window is idle gets the panel (M21-A1); no timer asks.
	if ev.RequestID != "" {
		s.loadApprovals()
	}
	status, ok := statusFromEvent(ev)
	if !ok || ev.SessionID == "" {
		return
	}
	cur := s.sessions.Peek()
	for i := range cur {
		if cur[i].ID != ev.SessionID {
			continue
		}
		if cur[i].Status == status {
			return // nothing to change: no redraw
		}
		next := make([]proto.Session, len(cur))
		copy(next, cur)
		next[i].Status = status
		s.sessions.Set(next)
		log.Printf("roost: live status %s %s", ev.SessionID, status)
		return
	}
	// A session the list does not have (yet): the next list read has it. Nothing
	// is invented here.
}
