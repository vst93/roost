package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// fakeWatcher is the push feed without herdr: it hands the hub one channel and
// closes it when the request context is cancelled, which is the contract the
// hub relies on to leave no goroutine behind.
type fakeWatcher struct {
	err  error
	feed chan proto.Event

	mu    sync.Mutex
	calls int
	// done is closed when the watcher's forwarding goroutine returns.
	done chan struct{}
	// ctxDone is closed when Watch saw its context cancelled.
	ctxDone chan struct{}
	// doneOnce/ctxOnce make those two signals survive a producer restart.
	doneOnce sync.Once
	ctxOnce  sync.Once
}

func newFakeWatcher() *fakeWatcher {
	return &fakeWatcher{
		feed:    make(chan proto.Event, 8),
		done:    make(chan struct{}),
		ctxDone: make(chan struct{}),
	}
}

func (w *fakeWatcher) Watch(ctx context.Context) (<-chan proto.Event, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	if w.err != nil {
		return nil, w.err
	}
	out := make(chan proto.Event, 8)
	go func() {
		defer close(out)
		// The hub restarts the producer when a client comes back after the
		// linger window (M17-H8), so Watch runs more than once against this
		// fake; the two signals may only be closed once.
		defer w.doneOnce.Do(func() { close(w.done) })
		defer w.ctxOnce.Do(func() { close(w.ctxDone) })
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-w.feed:
				if !ok {
					return
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// streamLines reads SSE lines from the response body into a channel.
func streamLines(resp *http.Response) (<-chan string, func()) {
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	return lines, func() { resp.Body.Close() }
}

// nextLine returns the next non-empty SSE line, or fails after timeout.
func nextLine(t *testing.T, lines <-chan string, timeout time.Duration) string {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("stream closed (waited %.1fs)", timeout.Seconds())
			}
			if strings.TrimSpace(line) == "" {
				continue
			}
			return line
		case <-deadline:
			t.Fatalf("no SSE line within %s", timeout)
		}
	}
}

// newWatchServer wires the fake watcher into a hub and starts an httptest
// server. It is a separate constructor because Backend.Watch is optional and
// newServer (the M4 helper) deliberately leaves it nil.
func newWatchServer(t *testing.T, w Watcher, opt Options) *httptest.Server {
	t.Helper()
	if opt.Token == "" {
		opt.Token = testToken
	}
	f := &fakeAdapter{sessions: fixtureSessions()}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Watch: w}, opt)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

// --- ① a real event reaches the client in SSE format ---------------------

func TestEventsForwardsWatch(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: 100 * time.Millisecond})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	lines, closeBody := streamLines(resp)
	defer closeBody()

	if got := nextLine(t, lines, 2*time.Second); got != ": roost hub events" {
		t.Fatalf("first line = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "retry: 3000" {
		t.Fatalf("second line = %q, want the reconnect hint (M17-H8)", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != ": ping" {
		t.Fatalf("third line = %q, want the immediate heartbeat", got)
	}

	w.feed <- proto.Event{
		Type:      proto.EventStatus,
		SessionID: "w3B:p1",
		Text:      "idle→working",
	}

	if got := nextLine(t, lines, 2*time.Second); got != "id: 1" {
		t.Fatalf("id line = %q, want the first frame's id (M17-H8)", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "event: status" {
		t.Fatalf("event line = %q", got)
	}
	dataLine := nextLine(t, lines, 2*time.Second)
	if !strings.HasPrefix(dataLine, "data: ") {
		t.Fatalf("data line = %q", dataLine)
	}
	var got proto.Event
	if err := json.Unmarshal([]byte(strings.TrimPrefix(dataLine, "data: ")), &got); err != nil {
		t.Fatalf("data is not JSON: %v (%s)", err, dataLine)
	}
	if got.Type != proto.EventStatus || got.SessionID != "w3B:p1" || got.Text != "idle→working" {
		t.Fatalf("event = %+v", got)
	}

	// The heartbeat keeps running next to the feed.
	if got := nextLine(t, lines, 2*time.Second); got != ": ping" {
		t.Fatalf("after event = %q, want a heartbeat", got)
	}
}

// A second event keeps the stream's framing: one event per frame, blank line
// between frames.
func TestEventsFramePerEvent(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour}) // heartbeat cannot interfere

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	lines, closeBody := streamLines(resp)
	defer closeBody()

	w.feed <- proto.Event{Type: proto.EventMeta, SessionID: "w3B:p1", Text: "pane closed"}
	w.feed <- proto.Event{Type: proto.EventMeta, Text: "resubscribed"}

	// Skip the preamble comment, the retry hint and the immediate ping.
	for i := 0; i < 3; i++ {
		nextLine(t, lines, 2*time.Second)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "id: 1" {
		t.Fatalf("first id = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "event: meta" {
		t.Fatalf("first event = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); !strings.Contains(got, "pane closed") {
		t.Fatalf("first data = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "id: 2" {
		t.Fatalf("second id = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "event: meta" {
		t.Fatalf("second event = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); !strings.Contains(got, "resubscribed") {
		t.Fatalf("second data = %q", got)
	}
}

// --- ② a feed that cannot start is not a broken hub ----------------------

func TestEventsWatchErrorKeepsHeartbeat(t *testing.T) {
	w := newFakeWatcher()
	w.err = errString("herdr: watch needs the socket")
	srv := newWatchServer(t, w, Options{Heartbeat: 50 * time.Millisecond})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	lines, closeBody := streamLines(resp)
	defer closeBody()

	// The reason is visible in the stream, and the heartbeat still arrives.
	if got := nextLine(t, lines, 2*time.Second); !strings.Contains(got, "watch unavailable") {
		t.Fatalf("first line = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "retry: 3000" {
		t.Fatalf("second line = %q, want the reconnect hint", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != ": ping" {
		t.Fatalf("third line = %q", got)
	}
}

// errString is a one-line error for the fake.
type errString string

func (e errString) Error() string { return string(e) }

// --- ③ a disconnected client leaves nothing running ----------------------

func TestEventsClientDisconnectStopsWatcher(t *testing.T) {
	w := newFakeWatcher()
	// Linger: -1 is the "stop at once" setting (M17-H8 made the default 20 s of
	// grace so a reconnecting client can resume; this test is about the case
	// where nobody comes back).
	srv := newWatchServer(t, w, Options{Heartbeat: 50 * time.Millisecond, Linger: -1})

	before := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	lines, closeBody := streamLines(resp)

	// Prove the stream is live before measuring the teardown.
	w.feed <- proto.Event{Type: proto.EventStatus, SessionID: "w3B:p1", Text: "idle→working"}
	for i := 0; i < 4; i++ { // preamble, ping, event:, data:
		nextLine(t, lines, 2*time.Second)
	}

	cancel()
	closeBody()

	select {
	case <-w.ctxDone:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher context was not cancelled on client disconnect")
	}
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher goroutine did not exit")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines did not return to %d (now %d)", before, runtime.NumGoroutine())
}
