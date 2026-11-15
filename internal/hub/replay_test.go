package hub

// Resumable SSE (M17-H8). The three claims these tests make concrete:
//
//  1. a client that reconnects with the id it last saw gets the frames it
//     missed, and only those;
//  2. when the hub cannot prove continuity (evicted ids, an id from a previous
//     hub process, a producer that was shut down) it says so in the stream with
//     the `meta`/"resubscribed" frame the client already re-reads on;
//  3. two clients share one upstream subscription and therefore the same ids.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// connect opens one SSE stream and returns its non-empty lines plus a close
// function. `last` becomes the Last-Event-ID header ("" = none), `query` the
// ?last_id= parameter.
func connect(t *testing.T, srv string, last, query string) (<-chan string, func()) {
	t.Helper()
	url := srv + "/api/v1/events"
	if query != "" {
		url += "?last_id=" + query
	}
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	if last != "" {
		req.Header.Set("Last-Event-ID", last)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connect status = %d", resp.StatusCode)
	}
	lines, closeBody := streamLines(resp)
	return lines, func() { cancel(); closeBody() }
}

// skipPreamble consumes the comment, the retry hint and the immediate ping.
func skipPreamble(t *testing.T, lines <-chan string) {
	t.Helper()
	for i := 0; i < 3; i++ {
		nextLine(t, lines, 2*time.Second)
	}
}

// expectFrame asserts one complete frame: its id line, event line, data line.
func expectFrame(t *testing.T, lines <-chan string, wantID, wantEvent, wantData string) {
	t.Helper()
	if got := nextLine(t, lines, 2*time.Second); got != "id: "+wantID {
		t.Fatalf("id line = %q, want id: %s", got, wantID)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "event: "+wantEvent {
		t.Fatalf("event line = %q, want event: %s", got, wantEvent)
	}
	if got := nextLine(t, lines, 2*time.Second); !strings.Contains(got, wantData) {
		t.Fatalf("data line = %q, want it to contain %q", got, wantData)
	}
}

func statusEvent(text string) proto.Event {
	return proto.Event{Type: proto.EventStatus, SessionID: "w3B:p1", Text: text}
}

// expectGap asserts that a `meta`/"resubscribed" frame is the next frame the
// client sees, allowing for its id line (the gap frame carries the newest id).
func expectGap(t *testing.T, lines <-chan string) {
	t.Helper()
	for i := 0; i < 2; i++ {
		line := nextLine(t, lines, 2*time.Second)
		if line == "event: meta" {
			if got := nextLine(t, lines, 2*time.Second); !strings.Contains(got, "resubscribed") {
				t.Fatalf("gap data = %q, want the resubscribed text the client re-reads on", got)
			}
			return
		}
		if !strings.HasPrefix(line, "id: ") {
			t.Fatalf("line = %q, want the gap meta frame", line)
		}
	}
	t.Fatal("no meta frame after the id line")
}

// --- ① resume replays exactly the frames the client missed -----------------

func TestEventsResumeReplaysMissed(t *testing.T) {
	w := newFakeWatcher()
	// The default linger keeps the producer alive across the client's drop, so
	// the events published while nobody was listening are still in the ring.
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour})

	lines, closeA := connect(t, srv.URL, "", "")
	skipPreamble(t, lines)
	w.feed <- statusEvent("idle→working")
	expectFrame(t, lines, "1", "status", "idle→working")
	w.feed <- statusEvent("working→done")
	expectFrame(t, lines, "2", "status", "working→done")
	closeA()

	// The client is away for one event; the producer is still running.
	w.feed <- statusEvent("done→idle")
	time.Sleep(50 * time.Millisecond) // let the producer drain into the ring

	lines2, closeB := connect(t, srv.URL, "2", "")
	defer closeB()
	skipPreamble(t, lines2)
	expectFrame(t, lines2, "3", "status", "done→idle")
}

// --- ② an id the hub cannot honour gets an honest gap frame ----------------

// Evicted: the ring kept only the two newest frames, so a client asking from 1
// gets the gap frame plus what is left — never a silent hole.
func TestEventsResumeEvictedIDGaps(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour, Replay: 2})

	lines, closeA := connect(t, srv.URL, "", "")
	skipPreamble(t, lines)
	for i, text := range []string{"a", "b", "c", "d", "e"} {
		w.feed <- statusEvent(text)
		expectFrame(t, lines, itoa(i+1), "status", text)
	}
	closeA()

	lines2, closeB := connect(t, srv.URL, "1", "")
	defer closeB()
	skipPreamble(t, lines2)
	// The ring holds 4 and 5; 1..3 are gone, so the first frame is the signal.
	expectGap(t, lines2)
	expectFrame(t, lines2, "4", "status", "d")
	expectFrame(t, lines2, "5", "status", "e")
}

// Ahead: the id belongs to a previous hub process (ids restart at 1), so the
// hub cannot replay it and must say so instead of pretending it is caught up.
func TestEventsResumeIDFromAnotherProcessGaps(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour})

	lines, closeA := connect(t, srv.URL, "", "")
	skipPreamble(t, lines)
	w.feed <- statusEvent("idle→working")
	expectFrame(t, lines, "1", "status", "idle→working")
	closeA()

	// ?last_id= is the query form: the same path a hand-written client uses.
	lines2, closeB := connect(t, srv.URL, "", "99")
	defer closeB()
	skipPreamble(t, lines2)
	expectGap(t, lines2)
}

// Stopped: with Linger -1 the producer really is gone while the client is away,
// so events may have been missed and the first answer is the gap frame.
func TestEventsResumeAfterFeedStoppedGaps(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour, Linger: -1})

	lines, closeA := connect(t, srv.URL, "", "")
	skipPreamble(t, lines)
	w.feed <- statusEvent("idle→working")
	expectFrame(t, lines, "1", "status", "idle→working")
	closeA()
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		t.Fatal("producer did not stop with Linger -1")
	}

	lines2, closeB := connect(t, srv.URL, "1", "")
	defer closeB()
	skipPreamble(t, lines2)
	expectGap(t, lines2)
}

// A malformed id is not an error: it is "no id", i.e. a fresh stream.
func TestEventsResumeIgnoresMalformedID(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour})

	lines, closeA := connect(t, srv.URL, "not-a-number", "%%%")
	defer closeA()
	if got := nextLine(t, lines, 2*time.Second); got != ": roost hub events" {
		t.Fatalf("first line = %q", got)
	}
	skipPreambleTail(t, lines)
	w.feed <- statusEvent("idle→working")
	expectFrame(t, lines, "1", "status", "idle→working")
}

// skipPreambleTail consumes the retry hint and the ping, after the comment.
func skipPreambleTail(t *testing.T, lines <-chan string) {
	t.Helper()
	for i := 0; i < 2; i++ {
		nextLine(t, lines, 2*time.Second)
	}
}

// --- ③ one upstream subscription, one id space ----------------------------

func TestEventsTwoClientsShareIDs(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour})

	a, closeA := connect(t, srv.URL, "", "")
	defer closeA()
	skipPreamble(t, a)
	b, closeB := connect(t, srv.URL, "", "")
	defer closeB()
	skipPreamble(t, b)

	w.feed <- statusEvent("idle→working")
	expectFrame(t, a, "1", "status", "idle→working")
	expectFrame(t, b, "1", "status", "idle→working")

	w.mu.Lock()
	calls := w.calls
	w.mu.Unlock()
	if calls != 1 {
		t.Fatalf("Watch called %d times, want 1 shared subscription", calls)
	}
}

// The retry hint is on the wire, in milliseconds, as the SSE spec wants it.
func TestEventsRetryHint(t *testing.T) {
	w := newFakeWatcher()
	srv := newWatchServer(t, w, Options{Heartbeat: time.Hour, Retry: 1500 * time.Millisecond})
	lines, closeA := connect(t, srv.URL, "", "")
	defer closeA()
	if got := nextLine(t, lines, 2*time.Second); got != ": roost hub events" {
		t.Fatalf("first line = %q", got)
	}
	if got := nextLine(t, lines, 2*time.Second); got != "retry: 1500" {
		t.Fatalf("retry line = %q", got)
	}
}

// itoa is a tiny helper so the loop above reads as ids, not Sprintf calls.
func itoa(n int) string {
	const digits = "0123456789"
	if n < 10 {
		return digits[n : n+1]
	}
	return itoa(n/10) + digits[n%10:n%10+1]
}
