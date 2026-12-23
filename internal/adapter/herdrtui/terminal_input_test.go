package herdrtui

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// Typing is the one thing a terminal cannot do slowly. The control stream that
// carries those bytes is opened by the resize handshake, a round trip behind the
// keystroke that opened the terminal — so the first bytes a person types arrive
// before there is anywhere to send them. They are held and delivered in order,
// not refused.

// gatedDial hands out one pipe and holds the server end, so a test can decide
// when the handshake completes.
type gatedDial struct {
	client net.Conn
	server net.Conn
}

func newGatedDial(t *testing.T) *gatedDial {
	t.Helper()
	client, server := net.Pipe()
	return &gatedDial{client: client, server: server}
}

func (g *gatedDial) dial(context.Context) (net.Conn, error) { return g.client, nil }

// answer plays the server half of the handshake: read the hello, answer the
// welcome, then read the control and resize frames, then whatever input the
// client sends.
func (g *gatedDial) answer(t *testing.T, want [][]byte) chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		defer g.server.Close()
		if _, err := readTerminalFrame(g.server); err != nil {
			done <- err
			return
		}
		if err := writeTerminalFrame(g.server, []byte{0, 22, 1, 0}); err != nil {
			done <- err
			return
		}
		for i := 0; i < 2; i++ { // control terminal, then resize
			if _, err := readTerminalFrame(g.server); err != nil {
				done <- err
				return
			}
		}
		for _, w := range want {
			got, err := readTerminalFrame(g.server)
			if err != nil {
				done <- err
				return
			}
			if !bytes.Equal(got, w) {
				done <- errors.New("unexpected input frame: " + string(got))
				return
			}
		}
		done <- nil
	}()
	return done
}

// Bytes typed before the stream exists must not be refused: they are delivered
// once it opens, in the order they were typed.
func TestTerminalInputBeforeTheStreamOpensIsHeldAndDelivered(t *testing.T) {
	g := newGatedDial(t)
	a := New(Config{TerminalDial: g.dial})
	defer a.Close()
	session := core.Session{ID: "w2:p3"}

	// The person types immediately, before any resize has run.
	if err := a.SendTerminalBytes(context.Background(), session, []byte("h")); err != nil {
		t.Fatalf("the first keystroke was refused: %v", err)
	}
	if err := a.SendTerminalBytes(context.Background(), session, []byte("i")); err != nil {
		t.Fatalf("the second keystroke was refused: %v", err)
	}

	// The handshake runs and the stream becomes writable.
	done := g.answer(t, [][]byte{encodeTerminalInput([]byte("hi"))})
	if err := a.ResizeTerminal(context.Background(), session, 100, 30, 9, 18); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("held input was not delivered: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("held input was never delivered")
	}
}

// Once the stream is open, input goes straight through: the hold must not turn
// into a buffer that delays every keystroke.
func TestTerminalInputGoesStraightThroughOnceTheStreamIsOpen(t *testing.T) {
	g := newGatedDial(t)
	a := New(Config{TerminalDial: g.dial})
	defer a.Close()
	session := core.Session{ID: "w2:p3"}
	done := g.answer(t, [][]byte{encodeTerminalInput([]byte("x"))})
	if err := a.ResizeTerminal(context.Background(), session, 100, 30, 9, 18); err != nil {
		t.Fatal(err)
	}
	if err := a.SendTerminalBytes(context.Background(), session, []byte("x")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("input was not delivered: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("input on an open stream was never delivered")
	}
}

// Held input belongs to one pane. Input for a different pane must not be kept
// and later typed into the terminal that did open.
func TestHeldInputIsNotTypedIntoAnotherPane(t *testing.T) {
	a := New(Config{})
	defer a.Close()
	if err := a.SendTerminalBytes(context.Background(), core.Session{ID: "other"}, []byte("secret")); err != nil {
		t.Fatal(err)
	}
	g := newGatedDial(t)
	a.cfg.TerminalDial = g.dial
	done := g.answer(t, nil)
	if err := a.ResizeTerminal(context.Background(), core.Session{ID: "w2:p3"}, 100, 30, 9, 18); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("unexpected frame: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the handshake never finished")
	}
	a.resizeMu.Lock()
	heldOther, heldOpened := len(a.heldInput["other"]), len(a.heldInput["w2:p3"])
	a.resizeMu.Unlock()
	if heldOther == 0 {
		t.Fatal("input for another pane was consumed by the pane that opened")
	}
	if heldOpened != 0 {
		t.Fatalf("%d byte(s) opened a pane without an input frame", heldOpened)
	}
	a.ReleaseTerminal(core.Session{ID: "other"})
	a.resizeMu.Lock()
	heldOther = len(a.heldInput["other"])
	a.resizeMu.Unlock()
	if heldOther != 0 {
		t.Fatal("releasing the other pane kept its held input")
	}
}

// The queue has a ceiling: a handshake that never completes must not grow one.
func TestHeldInputIsBounded(t *testing.T) {
	a := New(Config{})
	defer a.Close()
	session := core.Session{ID: "w2:p3"}
	big := bytes.Repeat([]byte("x"), heldInputLimit)
	if err := a.SendTerminalBytes(context.Background(), session, big); err != nil {
		t.Fatal(err)
	}
	if err := a.SendTerminalBytes(context.Background(), session, []byte("overflow")); err != nil {
		t.Fatal(err)
	}
	a.resizeMu.Lock()
	held := len(a.heldInput["w2:p3"])
	a.resizeMu.Unlock()
	if held > heldInputLimit {
		t.Fatalf("held input grew to %d bytes, past the %d bound", held, heldInputLimit)
	}
}

// Releasing the terminal drops what was queued for it, so nothing arrives in a
// pane after the person has left it.
func TestReleasingTheTerminalDropsItsHeldInput(t *testing.T) {
	a := New(Config{})
	defer a.Close()
	session := core.Session{ID: "w2:p3"}
	if err := a.SendTerminalBytes(context.Background(), session, []byte("late")); err != nil {
		t.Fatal(err)
	}
	a.ReleaseTerminal(session)
	a.resizeMu.Lock()
	held := len(a.heldInput["w2:p3"])
	a.resizeMu.Unlock()
	if held != 0 {
		t.Fatalf("%d byte(s) are still queued after release", held)
	}
}

// A runtime that accepts the connection and then says nothing must be reported
// at the first-byte bound, not at the whole request budget: the two exist for
// different reasons, and using the larger one for both made a dead peer look
// like a slow answer.
func TestSilentRuntimeIsReportedAtTheFirstByteBound(t *testing.T) {
	prev := firstByteTimeout
	firstByteTimeout = 80 * time.Millisecond
	defer func() { firstByteTimeout = prev }()

	client, server := net.Pipe()
	defer server.Close()
	// The server reads the request and then never answers: the channel is open,
	// the peer is not there.
	go func() {
		rd := bufio.NewReader(server)
		_, _ = rd.ReadBytes('\n')
		<-make(chan struct{})
	}()
	p := newPool("test", func(context.Context) (net.Conn, error) { return client, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	var out map[string]any
	err := p.call(ctx, "pane.list", struct{}{}, &out)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("a silent runtime answered a request")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("the silent runtime was reported after %v, want about %v", elapsed.Round(time.Millisecond), firstByteTimeout)
	}
}

// A pane whose control handshake is stuck on a half-open link must not hold up
// another pane's input, its sink attachment, or the window thread's teardown.
// Holding one lock across the dial is what let a single stalled SSH channel
// freeze every terminal on the split screen.
func TestAStuckPaneHandshakeDoesNotBlockAnotherPane(t *testing.T) {
	gate := make(chan struct{})
	var calls atomic.Int32
	p2 := newGatedDial(t)
	// The dial ignores its context, as SSH's OpenChannel does on a dead link.
	a := New(Config{TerminalDial: func(context.Context) (net.Conn, error) {
		if calls.Add(1) == 1 {
			<-gate
			return nil, errors.New("dial released")
		}
		return p2.client, nil
	}})
	defer func() {
		close(gate)
		_ = a.Close()
	}()

	p1Ctx, cancelP1 := context.WithCancel(context.Background())
	defer cancelP1()
	first := core.Session{ID: "w3:p1"}
	p1Done := make(chan error, 1)
	go func() {
		p1Done <- a.ResizeTerminal(p1Ctx, first, 80, 24, 9, 18)
	}()
	// Wait until the first dial is genuinely parked.
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() == 0 {
		t.Fatal("the first pane never started dialing")
	}

	p2Session := core.Session{ID: "w3:p2"}
	p2Done := p2.answer(t, [][]byte{encodeTerminalInput([]byte("y"))})
	second := make(chan error, 1)
	go func() {
		second <- a.ResizeTerminal(context.Background(), p2Session, 80, 24, 9, 18)
	}()
	select {
	case err := <-second:
		if err != nil {
			t.Fatalf("second pane resize: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a stuck handshake on one pane blocked another pane's resize")
	}

	// Attaching the second pane's sinks runs on the window thread.
	sinksDone := make(chan struct{})
	go func() {
		a.SetTerminalOutput(p2Session, func([]byte) {}, nil)
		close(sinksDone)
	}()
	select {
	case <-sinksDone:
	case <-time.After(2 * time.Second):
		t.Fatal("sink attachment blocked while another pane was dialing")
	}

	if err := a.SendTerminalBytes(context.Background(), p2Session, []byte("y")); err != nil {
		t.Fatalf("second pane input: %v", err)
	}
	select {
	case err := <-p2Done:
		if err != nil {
			t.Fatalf("second pane input did not arrive: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a stuck handshake on one pane blocked another pane's input")
	}

	// Releasing a pane is a window-thread path; it must not wait on the dial.
	releaseDone := make(chan struct{})
	go func() {
		a.ReleaseTerminal(first)
		close(releaseDone)
	}()
	select {
	case <-releaseDone:
	case <-time.After(2 * time.Second):
		t.Fatal("releasing one pane blocked behind a stuck dial")
	}

	// The dial's context still ends the stalled resize even when the transport
	// ignores cancellation; a late connection is closed by the wrapper.
	cancelP1()
	select {
	case <-p1Done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancelling a stuck handshake did not return")
	}
}
