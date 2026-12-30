package herdrtui

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestTerminalControlUsesHerdrProtocol22Frames(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  []byte
		want []byte
	}{
		// pixel_mouse stays false. It is not a preference: a client that claims
		// pixels must then send mode-1016 reports with exact geometry, and this
		// one sends cells. Herdr's own client sends false here too.
		{"hello reports cells, not pixels", encodeTerminalHello(80, 24, 8, 16), []byte{0, 22, 80, 24, 8, 16, 0}},
		{"resize reports cells, not pixels", encodeTerminalResize(300, 40, 8, 16), []byte{3, 251, 44, 1, 40, 8, 16, 0}},
		{"input remains raw", encodeTerminalInput([]byte("abc")), []byte{1, 3, 'a', 'b', 'c'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !bytes.Equal(tc.got, tc.want) {
				t.Fatalf("frame = %v, want %v", tc.got, tc.want)
			}
		})
	}
	if got, want := encodeControlTerminal("w1:p1"), []byte{8, 5, 'w', '1', ':', 'p', '1', 0}; !bytes.Equal(got, want) {
		t.Fatalf("control terminal = %v, want %v", got, want)
	}
	if got, want := encodeDetach(), []byte{4}; !bytes.Equal(got, want) {
		t.Fatalf("detach = %v, want %v", got, want)
	}
}

// A pointer report is structured, not encoded: Herdr owns the pane's terminal
// and so owns whether its program takes the mouse. The wire shape below is the
// one Herdr 0.9.5 decodes, measured against a live server.
func TestTerminalPointerFramesMatchHerdrAttachMouse(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  []byte
		want []byte
	}{
		{"press carries a button",
			encodeAttachMouse(TerminalMouseEvent{Kind: MouseDown, Button: MouseLeft, Column: 10, Row: 5}),
			[]byte{16, 0, 0, 0, 10, 5, 0, 0, 1}},
		{"release carries a button",
			encodeAttachMouse(TerminalMouseEvent{Kind: MouseUp, Button: MouseRight, Column: 3, Row: 4}),
			[]byte{16, 1, 1, 0, 3, 4, 0, 0, 1}},
		{"motion carries no button",
			encodeAttachMouse(TerminalMouseEvent{Kind: MouseMoved, Column: 1, Row: 2}),
			[]byte{16, 3, 0, 1, 2, 0, 0, 1}},
		{"modifiers are passed through",
			encodeAttachMouse(TerminalMouseEvent{Kind: MouseDrag, Button: MouseLeft, Column: 1, Row: 2, Modifiers: 5}),
			[]byte{16, 2, 0, 0, 1, 2, 0, 5, 1}},
		{"wheel up is a scroll, not a mouse report",
			encodeAttachScroll(true, 3, 10, 5, 0),
			[]byte{6, 0, 0, 3, 1, 10, 1, 5, 0}},
		{"wheel down",
			encodeAttachScroll(false, 3, 10, 5, 2),
			[]byte{6, 0, 1, 3, 1, 10, 1, 5, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !bytes.Equal(tc.got, tc.want) {
				t.Fatalf("frame = %v, want %v", tc.got, tc.want)
			}
		})
	}
}

func TestTerminalControlHandshakeResizeAndRelease(t *testing.T) {
	client, server := net.Pipe()
	serverErr := make(chan error, 1)
	go func() {
		defer server.Close()
		readWant := func(want []byte) error {
			got, err := readTerminalFrame(server)
			if err != nil {
				return err
			}
			if !bytes.Equal(got, want) {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err := readWant(encodeTerminalHello(80, 24, 8, 16)); err != nil {
			serverErr <- err
			return
		}
		welcome := []byte{0, terminalProtocolVersion, 1, 0} // Welcome, version, TerminalAnsi, no error
		if err := writeTerminalFrame(server, welcome); err != nil {
			serverErr <- err
			return
		}
		if err := readWant(encodeControlTerminal("w1:p1")); err != nil {
			serverErr <- err
			return
		}
		if err := readWant(encodeTerminalResize(120, 36, 9, 18)); err != nil {
			serverErr <- err
			return
		}
		if err := readWant(encodeDetach()); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()
	control, err := openTerminalControl(context.Background(), func(context.Context) (net.Conn, error) { return client, nil }, "w1:p1", 80, 24, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.resize(120, 36, 9, 18); err != nil {
		t.Fatal(err)
	}
	control.close()
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

// A split screen has several panes live at once: each keeps its own control
// stream, carries its own input, and releasing one leaves the others open.
func TestAdapterResizeTerminalKeepsAStreamPerPane(t *testing.T) {
	serverFor := func(target string, cols, rows, cellWidth, cellHeight int, want [][]byte) (net.Conn, chan error) {
		client, server := net.Pipe()
		done := make(chan error, 1)
		go func() {
			defer server.Close()
			readWant := func(want []byte) error {
				got, err := readTerminalFrame(server)
				if err != nil {
					return err
				}
				if !bytes.Equal(got, want) {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
			if err := readWant(encodeTerminalHello(cols, rows, cellWidth, cellHeight)); err != nil {
				done <- err
				return
			}
			if err := writeTerminalFrame(server, []byte{0, 22, 1, 0}); err != nil {
				done <- err
				return
			}
			if err := readWant(encodeControlTerminal(target)); err != nil {
				done <- err
				return
			}
			if err := readWant(encodeTerminalResize(cols, rows, cellWidth, cellHeight)); err != nil {
				done <- err
				return
			}
			for _, w := range want {
				if err := readWant(w); err != nil {
					done <- err
					return
				}
			}
			if err := readWant(encodeDetach()); err != nil {
				done <- err
				return
			}
			done <- nil
		}()
		return client, done
	}
	p1Client, p1Done := serverFor("w1:p1", 100, 30, 9, 18, [][]byte{encodeTerminalInput([]byte("x"))})
	p2Client, p2Done := serverFor("w1:p2", 48, 30, 9, 18, [][]byte{encodeTerminalInput([]byte("y")), encodeTerminalInput([]byte("z"))})
	dials := 0
	a := New(Config{TerminalDial: func(context.Context) (net.Conn, error) {
		dials++
		if dials == 1 {
			return p1Client, nil
		}
		return p2Client, nil
	}})
	defer a.Close()
	p1, p2 := core.Session{ID: "w1:p1"}, core.Session{ID: "w1:p2"}
	if err := a.ResizeTerminal(context.Background(), p1, 100, 30, 9, 18); err != nil {
		t.Fatal(err)
	}
	if err := a.ResizeTerminal(context.Background(), p2, 48, 30, 9, 18); err != nil {
		t.Fatal(err)
	}
	a.resizeMu.Lock()
	got := len(a.controls)
	a.resizeMu.Unlock()
	if got != 2 {
		t.Fatalf("controls = %d, want one per pane", got)
	}
	if err := a.SendTerminalBytes(context.Background(), p1, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := a.SendTerminalBytes(context.Background(), p2, []byte("y")); err != nil {
		t.Fatal(err)
	}
	a.ReleaseTerminal(p1)
	if err := <-p1Done; err != nil {
		t.Fatalf("first pane stream: %v", err)
	}
	// Releasing the first pane must leave the second pane's stream open.
	if err := a.SendTerminalBytes(context.Background(), p2, []byte("z")); err != nil {
		t.Fatal(err)
	}
	a.resizeMu.Lock()
	left := len(a.controls)
	a.resizeMu.Unlock()
	if left != 1 {
		t.Fatalf("controls after releasing one pane = %d, want 1", left)
	}
	a.ReleaseTerminal(p2)
	if err := <-p2Done; err != nil {
		t.Fatalf("second pane stream: %v", err)
	}
	a.resizeMu.Lock()
	got = len(a.controls)
	a.resizeMu.Unlock()
	if got != 0 {
		t.Fatalf("controls after releasing both panes = %d, want 0", got)
	}
}

// Each pane's control stream feeds its own sinks: a frame for one pane never
// reaches the other pane's view.
func TestTerminalOutputSinksArePerPane(t *testing.T) {
	a := New(Config{})
	defer a.Close()
	makeControl := func() (*terminalControl, net.Conn) {
		client, server := net.Pipe()
		c := &terminalControl{conn: client, done: make(chan struct{})}
		go c.drain()
		return c, server
	}
	c1, s1 := makeControl()
	c2, s2 := makeControl()
	defer s1.Close()
	defer s2.Close()
	a.resizeMu.Lock()
	a.controls = map[string]*terminalControl{"w1:p1": c1, "w1:p2": c2}
	a.resizeMu.Unlock()
	var mu sync.Mutex
	got := map[string]string{}
	sink := func(pane string) func([]byte) {
		return func(frame []byte) {
			mu.Lock()
			got[pane] += string(frame)
			mu.Unlock()
		}
	}
	a.SetTerminalOutput(core.Session{ID: "w1:p1"}, sink("w1:p1"), nil)
	a.SetTerminalOutput(core.Session{ID: "w1:p2"}, sink("w1:p2"), nil)
	writeFrame := func(server net.Conn, text string) {
		t.Helper()
		payload := []byte{1, 7, 80, 24, 1, byte(len(text))}
		payload = append(payload, text...)
		if err := writeTerminalFrame(server, payload); err != nil {
			t.Fatal(err)
		}
	}
	writeFrame(s1, "one")
	writeFrame(s2, "two")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := got["w1:p1"] == "one" && got["w1:p2"] == "two"
		mu.Unlock()
		if ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("pane frame sinks = %v, want one per pane", got)
}

func TestTerminalANSIFrameDecoder(t *testing.T) {
	payload := []byte{1, 7, 80, 24, 1, 3, 'a', 'b', 'c'}
	frame, err := decodeTerminalServerFrame(payload)
	if err != nil || frame.Closed || string(frame.Data) != "abc" {
		t.Fatalf("decoded terminal frame = %q, closed=%v, err=%v", frame.Data, frame.Closed, err)
	}
	if frame, err := decodeTerminalServerFrame([]byte{3, 0}); err != nil || !frame.Closed || frame.Data != nil {
		t.Fatalf("decoded shutdown = %q, closed=%v, err=%v", frame.Data, frame.Closed, err)
	}
	if _, err := decodeTerminalServerFrame([]byte{1, 7, 80, 24, 1, 4, 'a'}); err == nil {
		t.Fatal("accepted truncated terminal ANSI frame")
	}
}

// The pane's mouse mode is the one thing a client cannot read out of the frames:
// they are rendered rows, so the program's own mouse modes never appear in them.
// Herdr says it on the control stream instead, and a terminal that misses it
// treats a click as a selection on a program that wanted the click.
func TestTerminalMouseCaptureIsDecoded(t *testing.T) {
	// ServerMessage::MouseCapture { enabled: true, sgr_pixels: false }
	frame, err := decodeTerminalServerFrame([]byte{8, 1, 0})
	if err != nil {
		t.Fatal(err)
	}
	if !frame.HasMouse || !frame.Mouse {
		t.Fatalf("mouse capture not decoded: %+v", frame)
	}
	frame, err = decodeTerminalServerFrame([]byte{8, 0, 0})
	if err != nil {
		t.Fatal(err)
	}
	if !frame.HasMouse || frame.Mouse {
		t.Fatalf("mouse release not decoded: %+v", frame)
	}
}

func TestTerminalWelcomeRejectsIncompatibleProtocol(t *testing.T) {
	if err := decodeTerminalWelcome([]byte{0, 21, 1, 0}); err == nil {
		t.Fatal("accepted an incompatible Herdr protocol version")
	}
	if err := decodeTerminalWelcome([]byte{0, 22, 0, 0}); err == nil {
		t.Fatal("accepted an unsupported render encoding")
	}
	if err := decodeTerminalWelcome([]byte{0, 22, 1, 1, 3, 'b', 'a', 'd'}); err == nil {
		t.Fatal("accepted a rejected Herdr handshake")
	}
	if err := decodeTerminalWelcome([]byte{0, 22, 1, 0, 9}); err == nil {
		t.Fatal("accepted trailing handshake bytes")
	}
}

func TestClientSocketPathMatchesHerdrConvention(t *testing.T) {
	for _, tc := range []struct {
		api, want string
	}{
		{"/run/herdr.sock", "/run/herdr-client.sock"},
		{"/tmp/custom-api", "/tmp/custom-api-client.sock"},
		// A remote Linux socket keeps POSIX syntax when the client runs on
		// Windows; deriving it must not depend on Windows' filepath rules.
		{`\\server\share\herdr.sock`, `\\server\share\herdr-client.sock`},
		{`C:\Users\u\AppData\Roaming\herdr\herdr.sock`, `C:\Users\u\AppData\Roaming\herdr\herdr-client.sock`},
		{`C:\dir.with.dot\herdr`, `C:\dir.with.dot\herdr-client.sock`},
	} {
		got, ok := ClientSocketPath(tc.api)
		if !ok || got != tc.want {
			t.Fatalf("ClientSocketPath(%q) = %q, %t; want %q", tc.api, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"http://relay", "", "relative/herdr.sock", "C:relative.sock"} {
		if got, ok := ClientSocketPath(bad); ok {
			t.Fatalf("ClientSocketPath(%q) = %q, true; want rejected", bad, got)
		}
	}
}

func TestTerminalControlCloseUnblocksReader(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	c := &terminalControl{conn: client, done: make(chan struct{})}
	go c.drain()
	go func() {
		time.Sleep(5 * time.Millisecond)
		_ = server.Close()
	}()
	c.close()
	select {
	case <-c.done:
	case <-time.After(time.Second):
		t.Fatal("reader did not stop after close")
	}
}

// A control stream that goes quiet without closing is the half-open case: the
// socket is still there, no frame ever arrives, and close() waits on the drain
// loop. The idle deadline is what ends it.
func TestTerminalControlEndsWhenTheStreamGoesSilent(t *testing.T) {
	prev := terminalIdleTimeout
	terminalIdleTimeout = 60 * time.Millisecond
	defer func() { terminalIdleTimeout = prev }()

	client, server := net.Pipe()
	defer server.Close()
	c := &terminalControl{conn: client, done: make(chan struct{})}
	go c.drain()
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		t.Fatal("a silent control stream never ended: the drain loop had no read deadline")
	}
	if c.healthy() {
		t.Fatal("a stream that timed out still reports itself healthy")
	}
}

// close() must not hang behind that same silence.
func TestTerminalControlCloseReturnsOnASilentStream(t *testing.T) {
	prev := terminalIdleTimeout
	terminalIdleTimeout = 60 * time.Millisecond
	defer func() { terminalIdleTimeout = prev }()

	client, server := net.Pipe()
	defer server.Close()
	c := &terminalControl{conn: client, done: make(chan struct{})}
	go c.drain()
	done := make(chan struct{})
	go func() {
		c.close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("close() hung on a silent control stream")
	}
}

// A pooled connection that has been idle past its TTL is closed instead of
// handed out, so a caller never writes into a connection the far end dropped.
func TestPoolDiscardsStaleIdleConnections(t *testing.T) {
	prev := poolIdleTTL
	poolIdleTTL = 20 * time.Millisecond
	defer func() { poolIdleTTL = prev }()

	dials := 0
	p := newPool("test", func(context.Context) (net.Conn, error) {
		dials++
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	})
	c, reused, err := p.get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reused {
		t.Fatal("the first get reused a connection")
	}
	p.put(c)
	time.Sleep(60 * time.Millisecond)
	if _, reused, err = p.get(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reused {
		t.Fatal("a stale idle connection was handed out instead of being replaced")
	}
	if dials != 2 {
		t.Fatalf("dials = %d, want 2 (the stale connection replaced by a fresh dial)", dials)
	}
}

// A connection returned moments ago is still reused: the TTL must not defeat
// pooling for the normal case.
func TestPoolReusesAFreshConnection(t *testing.T) {
	dials := 0
	p := newPool("test", func(context.Context) (net.Conn, error) {
		dials++
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	})
	c, _, err := p.get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p.put(c)
	if _, reused, err := p.get(context.Background()); err != nil {
		t.Fatal(err)
	} else if !reused {
		t.Fatal("a fresh idle connection was not reused")
	}
	if dials != 1 {
		t.Fatalf("dials = %d, want 1", dials)
	}
}

// A Pi pane with no extension reporting still has its context: the pane names its
// session file, and the file records the model and the tokens of every response.
//
// The extension is an optional integration. A window that only knew a context
// occupancy on machines where it was installed was a window where the ring was
// blank on most of them, which is why this reads the file the runtime names.
func TestAPiPaneReadsItsContextFromItsSessionFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	body := `{"type":"session","id":"s","version":3}
{"type":"message","id":"a","parentId":"root","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","model":"test-model","provider":"test-provider","content":[{"type":"text","text":"ok"}],"usage":{"input":1000,"output":200,"cacheRead":5000,"cacheWrite":0,"totalTokens":6200}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	session := core.Session{}
	applyAgentContext(&session, agentEntry{
		Agent:        "pi",
		AgentSession: sessionRef{Kind: "path", Value: path},
	})
	if session.Model != "test-model" || session.Provider != "test-provider" {
		t.Errorf("model = %q/%q, want the file's", session.Model, session.Provider)
	}
	// The window is unknown for a model Pi's own models file does not list, and
	// an unknown window leaves the ring unknown rather than invented.
	if session.ContextUsage != nil && session.ContextUsage.Size <= 0 {
		t.Errorf("context usage has no window: %+v", session.ContextUsage)
	}
}

// A pane with no session file named gets nothing, rather than a guess.
func TestAPiPaneWithoutASessionFileReportsNoContext(t *testing.T) {
	session := core.Session{}
	applyAgentContext(&session, agentEntry{Agent: "pi"})
	if session.ContextUsage != nil || session.Model != "" {
		t.Errorf("a pane with no file reported %+v", session)
	}
}

// A program's copy arrives as ServerMessage::Clipboard on the control stream:
// a base64 payload of the bytes the pane wrote through OSC 52. It is a
// side effect of the pane's PTY, not a rendered row, so it must decode into
// the clipboard sink without disturbing the frame stream.
func TestTerminalClipboardMessageIsDecoded(t *testing.T) {
	// ServerMessage::Clipboard { data: base64("hello world") }, tag 5.
	payload := append([]byte{5, byte(len("aGVsbG8gd29ybGQ="))}, []byte("aGVsbG8gd29ybGQ=")...)
	frame, err := decodeTerminalServerFrame(payload)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Clipboard != "hello world" {
		t.Fatalf("clipboard frame = %q, want %q", frame.Clipboard, "hello world")
	}
	if frame.HasMouse || frame.Closed || len(frame.Data) != 0 {
		t.Fatalf("clipboard frame carried other fields: %+v", frame)
	}
	// An empty payload is no copy, and invalid base64 is dropped rather than
	// killing the stream (herdr's own client ignores it too).
	if frame, err := decodeTerminalServerFrame([]byte{5, 0}); err != nil || frame.Clipboard != "" {
		t.Fatalf("empty clipboard frame = %+v, %v", frame, err)
	}
	if frame, err := decodeTerminalServerFrame([]byte{5, 4, 'n', 'o', '!', '!'}); err != nil || frame.Clipboard != "" {
		t.Fatalf("invalid clipboard frame = %+v, %v", frame, err)
	}
	// A trailing byte means the frame is malformed, not a copy.
	if _, err := decodeTerminalServerFrame([]byte{5, 1, 'a', 9}); err == nil {
		t.Fatal("accepted a clipboard frame with trailing bytes")
	}
}

// The clipboard sink receives writes that arrived before it was attached, and
// live writes after, in order.
func TestTerminalControlDeliversClipboardToLateSink(t *testing.T) {
	client, server := net.Pipe()
	c := &terminalControl{conn: client, done: make(chan struct{})}
	go c.drain()
	defer server.Close()

	writeClipboardFrame := func(text string) {
		t.Helper()
		encoded := base64.StdEncoding.EncodeToString([]byte(text))
		payload := append([]byte{5}, appendBincodeVarint(nil, uint64(len(encoded)))...)
		payload = append(payload, encoded...)
		if err := writeTerminalFrame(server, payload); err != nil {
			t.Fatal(err)
		}
	}
	writeClipboardFrame("first")
	// Wait for the drain to buffer the write before the sink is attached.
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.frameMu.Lock()
		n := len(c.pendingClipboard)
		c.frameMu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("clipboard write was not buffered before the sink attached")
		}
		time.Sleep(time.Millisecond)
	}
	// The sink runs on the drain goroutine, as the app's own sink does.
	var mu sync.Mutex
	var got []string
	c.setClipboard(func(text string) {
		mu.Lock()
		got = append(got, text)
		mu.Unlock()
	})
	writeClipboardFrame("second")
	deadline = time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		snapshot := append([]string(nil), got...)
		mu.Unlock()
		if n >= 2 {
			if snapshot[0] != "first" || snapshot[1] != "second" {
				t.Fatalf("clipboard order = %v, want [first second]", snapshot)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("clipboard sink got %v, want first then second", snapshot)
		}
		time.Sleep(time.Millisecond)
	}
}

// Over SSH or a relay a server-closed pooled connection often surfaces as a
// clean EOF on read rather than EPIPE on write. A read-only call on a reused
// connection must retry on a fresh dial instead of reporting the whole runtime
// unreachable.
func TestPoolRetriesAReusedConnectionClosedByTheServer(t *testing.T) {
	dials := 0
	p := newPool("herdr.sock", func(context.Context) (net.Conn, error) {
		dials++
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			// First connection: read the request, then close without answering,
			// which is what a server that closed an idle connection looks like.
			buf := make([]byte, 1024)
			_, _ = server.Read(buf)
			if dials > 1 {
				_, _ = server.Write([]byte(`{"id":"r1","result":{"panes":[]}}` + "\n"))
			}
		}()
		return client, nil
	})
	ctx := context.Background()
	first, reused, err := p.get(ctx)
	if err != nil || reused {
		t.Fatalf("first get = %v reused=%v", err, reused)
	}
	// Answer nothing on the first connection and hand it back to the pool.
	p.put(first)
	var out struct{ Panes []any }
	if err := p.call(ctx, "pane.list", struct{}{}, &out); err != nil {
		t.Fatalf("call on a reused, server-closed connection failed: %v (dials=%d)", err, dials)
	}
	if dials < 2 {
		t.Fatalf("dials = %d, want a fresh dial after the reused connection closed", dials)
	}
}
