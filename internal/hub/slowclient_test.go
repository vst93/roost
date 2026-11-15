package hub

// A slow client is dropped, and it resumes (M73-S3 blind spot 2).
//
// The drop path is easy to test in-process (`feed.publish` → queue full →
// close) and the resume path is covered by replay_test.go — but the two were
// never seen on the same connection. What a browser actually experiences is:
//
//	read frames 1..2 → stop reading → the hub gives up on it → the stream ends
//	with `: watch closed` → EventSource reconnects with Last-Event-ID: 2 →
//	the frames it never parsed arrive, in order, with no duplicate and no hole.
//
// The middle arrow is the one under test here. It is also what the hub's own
// comment promises ("its connection is dropped, and it resumes from its last id
// when it comes back (which is why the ring exists)").
//
// The connection is a net.Pipe rather than a TCP socket on purpose: loopback
// TCP will happily buffer ~400 KB in the kernel (sndbuf autotunes to 4 MB, so
// even SO_RCVBUF=2048 on the client left 200 frames unblocked — measured), and
// then "slow client" would mean "publish a megabyte". A pipe has no buffer at
// all, which is what a congested link with a full window looks like to the
// handler: the next Write blocks until the client reads again. Same handler,
// same SSE bytes, same reader; only the transport is deterministic.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// pipeListener hands Accept one end of a net.Pipe per connection; the matching
// end is returned to the client's DialContext. No kernel buffers in between.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, errors.New("pipe listener closed")
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

// pipeTransport dials the listener instead of a socket.
func pipeTransport(l *pipeListener) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			server, client := net.Pipe()
			select {
			case l.conns <- server:
				return client, nil
			case <-l.done:
				_ = client.Close()
				return nil, errors.New("pipe listener closed")
			case <-ctx.Done():
				_ = client.Close()
				return nil, ctx.Err()
			}
		},
	}
}

// pipeHub starts a real hub over the pipe listener and returns its base URL
// plus the server (so a test can watch the subscriber set).
func pipeHub(t *testing.T, w Watcher, opt Options) (string, *Server, *pipeListener) {
	t.Helper()
	if opt.Token == "" {
		opt.Token = testToken
	}
	f := &fakeAdapter{sessions: fixtureSessions()}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Watch: w}, opt)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	ln := newPipeListener()
	hs := &http.Server{Handler: s}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() {
		_ = hs.Close()
		_ = ln.Close()
	})
	return "http://pipe", s, ln
}

// sseReader is one client's view of the stream: frames by id, and whether the
// hub said it was closing (`: watch closed`, what a dropped client sees).
type sseReader struct {
	br     *bufio.Reader
	closed bool
}

func openStream(t *testing.T, client *http.Client, srv, lastID string) (*sseReader, func()) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connect status = %d", resp.StatusCode)
	}
	return &sseReader{br: bufio.NewReaderSize(resp.Body, 4096)}, func() { resp.Body.Close() }
}

// readLine returns the next non-empty line; ok=false at EOF.
func (s *sseReader) readLine() (string, bool) {
	for {
		line, err := s.br.ReadString('\n')
		if err != nil {
			return "", false
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		return line, true
	}
}

// next returns the next complete frame: its id and its data body. ok=false when
// the stream ends — at EOF or because the hub wrote `: watch closed`.
func (s *sseReader) next() (id, data string, ok bool) {
	for {
		line, ok := s.readLine()
		if !ok {
			return "", "", false
		}
		switch {
		case strings.HasPrefix(line, "id: "):
			id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == ": watch closed":
			s.closed = true
			return "", "", false
		}
		if id != "" && data != "" {
			return id, data, true
		}
	}
}

// stormEvent is a uniquely labelled status event: small (a pipe needs no
// pressure to block) but unique, so a hole is visible in the frames themselves
// and not just in the ids.
func stormEvent(n int) proto.Event {
	return proto.Event{
		Type:      proto.EventStatus,
		SessionID: "w3B:p1",
		Text:      fmt.Sprintf("storm-%03d", n),
	}
}

func TestSlowClientIsDroppedThenResumesFromItsLastID(t *testing.T) {
	// More than one queue (subBuffer = 64) on top of the two frames the client
	// read, so the hub must drop it instead of holding the storm for it.
	const storm = 120 // still inside DefaultReplay, so a resume must be contiguous

	w := newFakeWatcher()
	srv, s, ln := pipeHub(t, w, Options{Heartbeat: time.Hour})

	tr := pipeTransport(ln)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}

	stream, closeStream := openStream(t, client, srv, "")
	defer closeStream()

	// The client reads the first two frames, so it *knows* id 2 and would send
	// Last-Event-ID: 2. Everything after this point is unread on its side.
	w.feed <- statusEvent("one")
	w.feed <- statusEvent("two")
	lastSeen := 0
	for lastSeen < 2 {
		id, _, ok := stream.next()
		if !ok {
			t.Fatal("stream ended before the client read its first two frames")
		}
		n, err := strconv.Atoi(id)
		if err != nil {
			t.Fatalf("id line %q is not a number", id)
		}
		lastSeen = n
	}

	// Now it stops reading entirely. The hub must give up on it instead of
	// letting one late client stall the room.
	for i := 0; i < storm; i++ {
		w.feed <- stormEvent(i)
	}

	// The drop is visible from the server side: the subscriber map empties even
	// though the client's connection is still open.
	dropped := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.primary.feed.mu.Lock()
		n := len(s.primary.feed.subs)
		s.primary.feed.mu.Unlock()
		if n == 0 {
			dropped = true
			break
		}
	}
	if !dropped {
		t.Fatal("the late client was never dropped: one slow reader can stall the room")
	}

	// Draining the abandoned connection now shows what a browser parsed before
	// it noticed: a contiguous prefix, then the hub's own closing comment —
	// never a silent truncation.
	var received int
	var ids []int
	for {
		id, _, ok := stream.next()
		if !ok {
			break
		}
		n, err := strconv.Atoi(id)
		if err != nil {
			t.Fatalf("id line %q is not a number", id)
		}
		ids = append(ids, n)
		received = n
	}
	if !stream.closed {
		t.Fatalf("the dropped stream did not end with `: watch closed` (last id read: %d)", received)
	}
	if received >= 2+storm {
		t.Fatalf("client read %d frames, want fewer than the %d published: it was not actually late", received, 2+storm)
	}
	for i, n := range ids {
		if n != i+3 { // ids 3..received, contiguous after the two it read
			t.Fatalf("ids after the drop = %v, want 3..%d contiguous", ids, received)
		}
	}

	// Reconnect exactly as a browser's EventSource does.
	stream2, closeStream2 := openStream(t, client, srv, strconv.Itoa(received))
	defer closeStream2()

	want := storm + 2 - received
	var got []int
	for len(got) < want {
		id, data, ok := stream2.next()
		if !ok {
			t.Fatalf("resumed stream ended after %d frames, want %d", len(got), want)
		}
		n, err := strconv.Atoi(id)
		if err != nil {
			t.Fatalf("id line %q is not a number", id)
		}
		if strings.Contains(data, "resubscribed") {
			t.Fatalf("resume reported a hole after only %d frames; the ring holds %d", received, DefaultReplay)
		}
		wantID := received + len(got) + 1
		if n != wantID {
			t.Fatalf("resumed id %d, want %d (duplicate or hole at position %d)", n, wantID, len(got))
		}
		if text := fmt.Sprintf("storm-%03d", wantID-3); !strings.Contains(data, text) {
			t.Fatalf("id %d carries %q, want it to contain %q", n, shorten(data, 48), text)
		}
		got = append(got, n)
	}

	// And the live stream keeps flowing from where the replay stopped.
	w.feed <- statusEvent("after-resume")
	id, data, ok := stream2.next()
	if !ok {
		t.Fatal("live frame after the replay never arrived")
	}
	if wantID := strconv.Itoa(storm + 3); id != wantID {
		t.Fatalf("live id = %s, want %s", id, wantID)
	}
	if !strings.Contains(data, "after-resume") {
		t.Fatalf("live frame = %q", shorten(data, 64))
	}
}

func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Nothing a client already read may be sent twice. This pins the other half of
// the resume promise — the replayed stream starts at exactly last+1 — and that
// the frame it starts with is the *next* event, not a repeat of the last one.
func TestEventFrameIDsNeverRepeatAcrossReconnects(t *testing.T) {
	w := newFakeWatcher()
	srv, _, ln := pipeHub(t, w, Options{Heartbeat: time.Hour})

	tr := pipeTransport(ln)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}

	w.feed <- statusEvent("a")
	w.feed <- statusEvent("b")
	time.Sleep(100 * time.Millisecond) // let the producer drain into the ring

	first, closeFirst := openStream(t, client, srv, "")
	defer closeFirst()
	id, _, ok := first.next()
	if !ok || id != "1" {
		t.Fatalf("first frame = %q, want id 1", id)
	}

	second, closeSecond := openStream(t, client, srv, id)
	defer closeSecond()
	got, data, ok := second.next()
	if !ok {
		t.Fatal("resumed stream carried nothing")
	}
	if got != "2" {
		t.Fatalf("resumed first id = %s, want 2 (id 1 must not be replayed)", got)
	}
	var ev proto.Event
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		t.Fatalf("replayed data is not an event: %v", err)
	}
	if ev.Text != "b" {
		t.Fatalf("replayed text = %q, want b", ev.Text)
	}
}
