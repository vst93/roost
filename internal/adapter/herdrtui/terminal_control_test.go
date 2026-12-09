package herdrtui

import (
	"bytes"
	"context"
	"io"
	"net"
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
		{"hello enables pixel mouse", encodeTerminalHello(80, 24, 8, 16), []byte{0, 22, 80, 24, 8, 16, 1}},
		{"resize enables pixel mouse", encodeTerminalResize(300, 40, 8, 16), []byte{3, 251, 44, 1, 40, 8, 16, 1}},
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

func TestAdapterResizeTerminalKeepsOneStreamUntilRelease(t *testing.T) {
	client, server := net.Pipe()
	serverErr := make(chan error, 1)
	go func() {
		defer server.Close()
		for _, want := range [][]byte{
			encodeTerminalHello(100, 30, 9, 18),
			encodeControlTerminal("w2:p3"),
			encodeTerminalResize(100, 30, 9, 18),
			encodeDetach(),
		} {
			got, err := readTerminalFrame(server)
			if err != nil {
				serverErr <- err
				return
			}
			if !bytes.Equal(got, want) {
				serverErr <- io.ErrUnexpectedEOF
				return
			}
			if bytes.Equal(want, encodeTerminalHello(100, 30, 9, 18)) {
				if err := writeTerminalFrame(server, []byte{0, 22, 1, 0}); err != nil {
					serverErr <- err
					return
				}
			}
		}
		serverErr <- nil
	}()
	a := New(Config{TerminalDial: func(context.Context) (net.Conn, error) { return client, nil }})
	session := core.Session{ID: "w2:p3"}
	if err := a.ResizeTerminal(context.Background(), session, 100, 30, 9, 18); err != nil {
		t.Fatal(err)
	}
	if a.resizeControl == nil || a.resizeTarget != session.ID {
		t.Fatal("terminal resize stream was not retained")
	}
	a.ReleaseTerminal(session)
	if a.resizeControl != nil || a.resizeTarget != "" {
		t.Fatal("terminal resize stream was not released")
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	_ = a.Close()
}

func TestTerminalANSIFrameDecoder(t *testing.T) {
	payload := []byte{1, 7, 80, 24, 1, 3, 'a', 'b', 'c'}
	got, closed, err := decodeTerminalServerFrame(payload)
	if err != nil || closed || string(got) != "abc" {
		t.Fatalf("decoded terminal frame = %q, closed=%v, err=%v", got, closed, err)
	}
	if got, closed, err := decodeTerminalServerFrame([]byte{3, 0}); err != nil || !closed || got != nil {
		t.Fatalf("decoded shutdown = %q, closed=%v, err=%v", got, closed, err)
	}
	if _, _, err := decodeTerminalServerFrame([]byte{1, 7, 80, 24, 1, 4, 'a'}); err == nil {
		t.Fatal("accepted truncated terminal ANSI frame")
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
	} {
		got, ok := ClientSocketPath(tc.api)
		if !ok || got != tc.want {
			t.Fatalf("ClientSocketPath(%q) = %q, %t; want %q", tc.api, got, ok, tc.want)
		}
	}
	if _, ok := ClientSocketPath("http://relay"); ok {
		t.Fatal("treated a relay URL as a local client socket")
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
