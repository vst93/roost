package main

// The hub's push feed, tested against a real HTTP server that speaks the wire
// format docs/M6-H3.md §4.1 defines (httptest, not a fake client): the frames
// are parsed from bytes, the reconnect is a real connection, and the close is
// the server seeing its request end.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// liveHub is a hub for the feed's tests: a fixed session list, an event stream
// the test scripts, and counters for both.
type liveHub struct {
	*httptest.Server
	// script writes the stream's frames for connection n (1-based), and returns
	// when the connection should end. Its request's context ends with it.
	script func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int)

	mu       sync.Mutex
	reads    int           // GET /api/v1/sessions
	streams  int           // GET /api/v1/events
	opened   chan struct{} // one token per stream that opened
	finished chan struct{} // one token per stream whose request ended
}

func newLiveHub(t *testing.T, sessions []proto.Session, script func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int)) *liveHub {
	t.Helper()
	h := &liveHub{
		script:   script,
		opened:   make(chan struct{}, 32),
		finished: make(chan struct{}, 32),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.reads++
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Sessions []proto.Session `json:"sessions"`
			Count    int             `json:"count"`
		}{sessions, len(sessions)})
	})
	mux.HandleFunc("/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no streaming", http.StatusInternalServerError)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			http.Error(w, `{"error":{"code":"unauthorized"}}`, http.StatusUnauthorized)
			return
		}
		h.mu.Lock()
		h.streams++
		n := h.streams
		h.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// The hub's own preamble: a comment, then a heartbeat.
		_, _ = io.WriteString(w, ": roost hub events\n\n: ping\n\n")
		fl.Flush()
		h.opened <- struct{}{}
		h.script(w, fl, r, n)
		h.finished <- struct{}{}
	})
	h.Server = httptest.NewServer(mux)
	t.Cleanup(h.Close)
	return h
}

// counts is how many session reads and event streams the hub has served.
func (h *liveHub) counts() (reads, streams int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reads, h.streams
}

// writeSSE writes one frame and flushes it.
func writeSSE(w http.ResponseWriter, fl http.Flusher, event, data string) {
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	fl.Flush()
}

// waitFor takes one token from ch, or fails.
func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// waitLive waits for the feed to reach ch, settling the window while it waits.
// Since M97-S14 the feed opens on the posted answer to /api/v1/agents rather
// than during mount, so a test that only blocks on a channel never lets that
// post run — the hub it points at need not even serve the endpoint (a 404 is an
// answer too, and the feed opens on it).
func waitLive(t *testing.T, a *uitest.App, ch <-chan struct{}, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-ch:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		a.Settle()
		time.Sleep(5 * time.Millisecond)
	}
}

// fastBackoff shortens the feed's retry clock for a test, and puts it back.
func fastBackoff(t *testing.T) {
	t.Helper()
	oldMin, oldMax := liveBackoffMin, liveBackoffMax
	liveBackoffMin, liveBackoffMax = 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { liveBackoffMin, liveBackoffMax = oldMin, oldMax })
}

// TestStatusFromEvent: the frame carries both sides of the change ("idle→
// working", docs/M6-H3.md §3.2), so the status is what follows the arrow.
func TestStatusFromEvent(t *testing.T) {
	cases := []struct {
		text string
		want proto.Status
		ok   bool
	}{
		{"idle→working", proto.StatusWorking, true},
		{"blocked→done", proto.StatusDone, true},
		{"working", proto.StatusWorking, true},
		{"  done  ", proto.StatusDone, true},
		{"unknown→blocked", proto.StatusBlocked, true},
		{"", proto.StatusUnknown, false},
		{"→", proto.StatusUnknown, true},
		{"working→nonsense", proto.StatusUnknown, true},
	}
	for _, c := range cases {
		got, ok := statusFromEvent(proto.Event{Text: c.text})
		if got != c.want || ok != c.ok {
			t.Errorf("statusFromEvent(%q) = %q, %v; want %q, %v", c.text, got, ok, c.want, c.ok)
		}
	}
}

// TestLiveFeedReadsFrames is the parser: a status frame, a meta frame and an
// unknown type, over a real HTTP stream.
func TestLiveFeedReadsFrames(t *testing.T) {
	statuses := make(chan proto.Event, 4)
	refreshes := make(chan struct{}, 4)
	release := make(chan struct{})

	hub := newLiveHub(t, nil, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, _ int) {
		writeSSE(w, fl, "status", `{"type":"status","session_id":"s1","text":"idle→working"}`)
		writeSSE(w, fl, "meta", `{"type":"meta","text":"pane closed","session_id":"s1"}`)
		writeSSE(w, fl, "pane.focused", `{"pane_id":"s1"}`) // a type this client ignores
		writeSSE(w, fl, "meta", `{"type":"meta","text":"resubscribed"}`)
		<-release
	})
	feed := newLiveFeed(hub.URL, "tok", "/api/v1", liveHandlers{
		Status:  func(ev proto.Event) { statuses <- ev },
		Refresh: func() { refreshes <- struct{}{} },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); feed.run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case ev := <-statuses:
		if ev.SessionID != "s1" {
			t.Errorf("status session = %q, want s1", ev.SessionID)
		}
		if st, ok := statusFromEvent(ev); !ok || st != proto.StatusWorking {
			t.Errorf("status = %q, %v; want working", st, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no status frame arrived")
	}
	select {
	case <-refreshes:
	case <-time.After(5 * time.Second):
		t.Fatal("the resubscribed frame did not ask for a refresh")
	}
	// The two ignored frames (a pane-closed meta and an unknown type) are
	// counted, not acted on.
	if _, ignored, _ := feed.stats(); ignored != 2 {
		t.Errorf("ignored = %d frames, want 2", ignored)
	}
	close(release)
}

// TestLiveFeedReconnects: the stream ends, and the feed comes back — the second
// connection's frames arrive on the same handlers, after a resubscribed notice
// that asks for the list to be read again.
func TestLiveFeedReconnects(t *testing.T) {
	fastBackoff(t)
	statuses := make(chan string, 4)
	refreshes := make(chan struct{}, 4)

	hub := newLiveHub(t, nil, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int) {
		switch n {
		case 1:
			writeSSE(w, fl, "status", `{"type":"status","session_id":"s1","text":"idle→working"}`)
			return // the hub hangs up
		default:
			writeSSE(w, fl, "meta", `{"type":"meta","text":"resubscribed"}`)
			writeSSE(w, fl, "status", `{"type":"status","session_id":"s1","text":"working→done"}`)
			<-r.Context().Done() // stay open until the test ends
		}
	})
	feed := newLiveFeed(hub.URL, "tok", "/api/v1", liveHandlers{
		Status:  func(ev proto.Event) { statuses <- ev.Text },
		Refresh: func() { refreshes <- struct{}{} },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); feed.run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	want := []string{"idle→working", "working→done"}
	for i, w := range want {
		select {
		case got := <-statuses:
			if got != w {
				t.Fatalf("status %d = %q, want %q", i, got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no status %d arrived (the feed did not reconnect)", i)
		}
	}
	select {
	case <-refreshes:
	case <-time.After(5 * time.Second):
		t.Fatal("the reconnected stream did not ask for a refresh")
	}
	if _, streams := hub.counts(); streams < 2 {
		t.Errorf("the hub served %d streams, want at least 2", streams)
	}
}

// writeSSEid writes one frame with an id line, the shape a hub that supports
// resumption sends (M17-H8).
func writeSSEid(w http.ResponseWriter, fl http.Flusher, id, event, data string) {
	fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", id, event, data)
	fl.Flush()
}

// TestLiveFeedResumesFromLastID: the ids on the wire are what the next
// connection asks for, and the replayed frame lands as a normal event. This is
// the client half of M17-H8 — without it the hub's ring would only ever be read
// by curl.
func TestLiveFeedResumesFromLastID(t *testing.T) {
	fastBackoff(t)
	statuses := make(chan string, 4)
	lastIDs := make(chan string, 4)

	hub := newLiveHub(t, nil, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int) {
		lastIDs <- r.Header.Get("Last-Event-ID")
		switch n {
		case 1:
			writeSSEid(w, fl, "7", "status", `{"type":"status","session_id":"s1","text":"idle→working"}`)
			return // the hub hangs up: the client reconnects
		default:
			// What the hub replays for a client that asked from 7.
			writeSSEid(w, fl, "8", "status", `{"type":"status","session_id":"s1","text":"working→done"}`)
			<-r.Context().Done()
		}
	})
	feed := newLiveFeed(hub.URL, "tok", "/api/v1", liveHandlers{
		Status: func(ev proto.Event) { statuses <- ev.Text },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); feed.run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	for _, want := range []string{"idle→working", "working→done"} {
		select {
		case got := <-statuses:
			if got != want {
				t.Fatalf("status = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no status %q arrived", want)
		}
	}

	// First connection: no id yet. Second: the newest id it saw.
	if got := <-lastIDs; got != "" {
		t.Fatalf("first connection sent Last-Event-ID %q, want none", got)
	}
	if got := <-lastIDs; got != "7" {
		t.Fatalf("reconnect sent Last-Event-ID %q, want 7", got)
	}
}

// TestALostFrameIsNotSkippedByItsOwnID is the reason the resume point is applied
// when a frame is dispatched, not when its id line arrives.
//
// The hub writes one frame as `id: 7\nevent: …\ndata: {…}\n\n` and flushes; a
// socket reset under the browser can cut that write between the id line and the
// blank line that ends the frame. A client that stores the id on sight has then
// moved its resume point past a frame it never delivered — the next connection
// says "I have 7", the hub replays 8 onwards, and the frame that was cut in
// half is gone from the screen with nothing to show for it.
//
// This is what the WHATWG EventSource parser does (the id is applied when the
// event is dispatched), and it is what the browser smoke test's socket-reset
// section was intermittently catching: a request that landed during the blackout
// never reached the panel (M100-T3).
func TestALostFrameIsNotSkippedByItsOwnID(t *testing.T) {
	fastBackoff(t)
	statuses := make(chan string, 4)
	var mu sync.Mutex
	var lastIDs []string

	hub := newLiveHub(t, nil, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int) {
		asked := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
		mu.Lock()
		lastIDs = append(lastIDs, asked)
		mu.Unlock()
		switch n {
		case 1:
			writeSSEid(w, fl, "6", "status", `{"type":"status","session_id":"s1","text":"idle→working"}`)
			// Frame 7, cut in half by a reset: id line, part of the body, no
			// blank line, and the connection gone.
			fmt.Fprint(w, "id: 7\nevent: status\ndata: {\"type\":\"status\",\"session_id\":\"s1\",\"tex")
			fl.Flush()
			return
		}
		// The real hub replays only what comes *after* the id it was given
		// ("give me what I missed"), so a client that over-claims gets nothing —
		// which is how a frame goes missing on screen.
		switch asked {
		case "":
			return // an over-claiming client's first retry, asked from nowhere
		case "6":
			writeSSEid(w, fl, "7", "status", `{"type":"status","session_id":"s1","text":"blocked→done"}`)
		}
		<-r.Context().Done()
	})
	feed := newLiveFeed(hub.URL, "tok", "/api/v1", liveHandlers{
		Status: func(ev proto.Event) { statuses <- ev.Text },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); feed.run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	for _, want := range []string{"idle→working", "blocked→done"} {
		select {
		case got := <-statuses:
			if got != want {
				t.Fatalf("status = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			mu.Lock()
			asked := append([]string(nil), lastIDs...)
			mu.Unlock()
			t.Fatalf("no status %q arrived: the frame cut in half was skipped by its own id (connections asked from %q)", want, asked)
		}
	}
	mu.Lock()
	asked := append([]string(nil), lastIDs...)
	mu.Unlock()
	if len(asked) < 2 || asked[0] != "" {
		t.Fatalf("first connection sent Last-Event-ID %q, want none (all: %q)", asked[0:min(1, len(asked))], asked)
	}
	if asked[1] != "6" {
		t.Fatalf("reconnect sent Last-Event-ID %q, want 6 (the last frame it actually delivered, not the one it only half-read)", asked[1])
	}
}

// TestAppLiveStatusUpdatesInPlace is the point of the round at the UI level: a
// pushed status moves that session's dot, without the list being read again and
// without the selected session or its transcript being disturbed.
func TestAppLiveStatusUpdatesInPlace(t *testing.T) {
	goOn := make(chan struct{})
	at := time.Now().Add(-time.Minute)
	hub := newLiveHub(t, []proto.Session{
		{ID: "s1", Agent: "herdr", Title: "Fix the build", Status: proto.StatusBlocked, UpdatedAt: &at},
		{ID: "s2", Agent: "herdr", Title: "Ship it", Status: proto.StatusWorking, UpdatedAt: &at},
	}, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, _ int) {
		<-goOn // hold the frame until the test has read the first screen
		writeSSE(w, fl, "status", `{"type":"status","session_id":"s1","text":"blocked→done"}`)
		<-r.Context().Done()
	})

	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(appConfig{src: newHTTPSource(hubConfig{URL: hub.URL, Token: "tok"})})
		return s.view()
	}, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	a.Expect("Needs you", "Fix the build", "Working", "Ship it")
	a.Tap("Fix the build") // the selected row, and its transcript read
	a.WaitFor("Fix the build")
	waitFor(t, hub.opened, "the feed's connection")
	readsBefore, _ := hub.counts()

	close(goOn)
	// The dot moved: s1 is Done now, so its group is Done and "Needs you" is
	// gone — and no session list was read to make that happen.
	a.WaitFor("Done")
	a.ExpectNo("Needs you")
	a.Expect("Fix the build") // still on screen, still selected
	if got := s.selected.Peek(); got != "s1" {
		t.Errorf("selection = %q, want s1 (a pushed status must not clear it)", got)
	}
	if got := s.sessions.Peek()[0].Status; got != proto.StatusDone {
		t.Errorf("s1 status = %q, want done", got)
	}
	if reads, _ := hub.counts(); reads != readsBefore {
		t.Errorf("the list was read %d times, want %d: a status frame updates in place", reads, readsBefore)
	}
}

// TestAppLiveResubscribedRefreshes: the feed's reconnect notice is the one
// event that reads the list again, because events may have been missed while it
// was down.
func TestAppLiveResubscribedRefreshes(t *testing.T) {
	fastBackoff(t)
	at := time.Now().Add(-time.Minute)
	goOn := make(chan struct{})
	hub := newLiveHub(t, []proto.Session{
		{ID: "s1", Agent: "herdr", Title: "Fix the build", Status: proto.StatusWorking, UpdatedAt: &at},
	}, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int) {
		if n == 1 {
			return // the hub hangs up at once: the feed reconnects
		}
		<-goOn
		writeSSE(w, fl, "meta", `{"type":"meta","text":"resubscribed"}`)
		<-r.Context().Done()
	})

	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(appConfig{src: newHTTPSource(hubConfig{URL: hub.URL, Token: "tok"})})
		return s.view()
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("1 session")
	waitFor(t, hub.opened, "the feed's first connection")
	reads, _ := hub.counts()

	close(goOn)
	a.Until("the list to be read again", func() bool {
		n, _ := hub.counts()
		return n > reads
	})
	if got := len(s.sessions.Peek()); got != 1 {
		t.Errorf("sessions after the refresh = %d, want 1", got)
	}
}

// TestAppLiveReconnectsAfterSilence: a stream that simply stops talking is dead
// even though the transport never says so (M38-B7). A half-open connection — a
// laptop that changed networks, a NAT that dropped the flow — produces no error
// and no EOF, so without the idle watchdog the feed would sit on it forever and
// every status dot would freeze. The hub's heartbeat is the only thing that can
// tell "quiet" from "gone", so its absence has to be a decision this side
// makes; and the reconnect has to resume from Last-Event-ID, not start over.
func TestAppLiveReconnectsAfterSilence(t *testing.T) {
	fastBackoff(t)
	oldIdle := liveIdle
	liveIdle = 80 * time.Millisecond
	t.Cleanup(func() { liveIdle = oldIdle })

	resumed := make(chan string, 8)
	hub := newLiveHub(t, []proto.Session{
		{ID: "s1", Agent: "herdr", Title: "Fix the build", Status: proto.StatusIdle},
	}, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, n int) {
		resumed <- r.Header.Get("Last-Event-ID")
		if n == 1 {
			// One frame with a known id, then silence: no frames and, crucially,
			// no `: ping` either. That is a connection nobody is on the other end
			// of, which is what the watchdog exists to notice.
			_, _ = io.WriteString(w, "id: 7\nevent: status\ndata: {\"type\":\"status\",\"session_id\":\"s1\",\"text\":\"idle→working\"}\n\n")
			fl.Flush()
		}
		<-r.Context().Done()
	})

	feed := newLiveFeed(hub.URL, "tok", "/api/v1", liveHandlers{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); feed.run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, hub.opened, "the feed's first connection")
	if got := <-resumed; got != "" {
		t.Errorf("first connection's Last-Event-ID = %q, want none", got)
	}
	// The watchdog (80 ms of silence) plus the backoff has to bring it back.
	waitFor(t, hub.opened, "a reconnect after the stream went silent")
	if got := <-resumed; got != "7" {
		t.Errorf("reconnect's Last-Event-ID = %q, want 7 (resume, not a fresh stream)", got)
	}
	if _, streams := hub.counts(); streams < 2 {
		t.Errorf("event streams served = %d, want at least 2", streams)
	}
}

// TestAppLiveStopsWithTheWindow: closing the window closes the connection — the
// hub sees its request end, and the feed's goroutine is gone (which is what
// -race and the goroutine count in a long run would notice otherwise).
func TestAppLiveStopsWithTheWindow(t *testing.T) {
	hub := newLiveHub(t, []proto.Session{
		{ID: "s1", Agent: "herdr", Title: "Fix the build", Status: proto.StatusWorking},
	}, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, _ int) {
		<-r.Context().Done()
	})
	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(appConfig{src: newHTTPSource(hubConfig{URL: hub.URL, Token: "tok"})})
		return s.view()
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("1 session")
	waitLive(t, a, hub.opened, "the feed's connection")
	stopped := s.liveStopped()

	a.Root.Dispose() // the window going, as asuka's quit does
	waitFor(t, stopped, "the feed's goroutine to end")
	waitFor(t, hub.finished, "the hub to see the request end")
}

// TestAppLiveFollowsTheHub is the switch: saving another hub closes the old
// connection (the hub sees it, and the old goroutine ends) and opens the new
// one. One window, one hub, one feed.
func TestAppLiveFollowsTheHub(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	hubA := newLiveHub(t, []proto.Session{
		{ID: "a1", Agent: "herdr", Title: "From A", Status: proto.StatusWorking, UpdatedAt: &at},
	}, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, _ int) {
		<-r.Context().Done()
	})
	hubB := newLiveHub(t, []proto.Session{
		{ID: "b1", Agent: "herdr", Title: "From B", Status: proto.StatusWorking, UpdatedAt: &at},
	}, func(w http.ResponseWriter, fl http.Flusher, r *http.Request, _ int) {
		<-r.Context().Done()
	})

	cfg := webConfig(getenvFrom(nil), &fakeStore{})
	cfg.settings.Hub = endpoint{URL: hubA.URL, Token: "tok"}
	cfg.src = newHTTPSource(cfg.settings.Hub)
	cfg.channel = channelHub
	cfg.endpoint = hubA.URL

	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(cfg)
		return s.view()
	}, uitest.Platform(ui.PlatformWeb))
	a.WaitFor("From A")
	waitLive(t, a, hubA.opened, "hub A's connection")
	oldFeed := s.liveStopped()

	// The user points the window at another hub, through the settings panel.
	a.Tap(settingsLabel)
	a.Type(hubURLLabel, hubB.URL)
	a.Tap(saveLabel)

	waitFor(t, hubA.finished, "hub A to see its request end")
	waitFor(t, oldFeed, "the old feed's goroutine to end")
	waitLive(t, a, hubB.opened, "hub B's connection")
	a.WaitFor("From B")
	if got := s.selected.Peek(); got != "" {
		t.Errorf("selection after a hub switch = %q, want none", got)
	}
}

// TestAppLocalModeHasNoFeed is D0's other half: the direct read (and a test's
// fake Source) starts no connection at all.
func TestAppLocalModeHasNoFeed(t *testing.T) {
	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(appConfig{src: fixture()})
		return s.view()
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	if s.liveFeed != nil || s.liveStopped() != nil {
		t.Fatal("a local source started a push feed")
	}
}
