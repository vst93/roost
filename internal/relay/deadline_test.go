package relay

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// A transport that silently dies must not block its reader forever. These
// tests use a net.Pipe, which — like an SSH channel or a relay pipe — has no
// way to interrupt a blocked read, so they exercise the same enforcement path
// the real transports use.

// blockingConn stands in for a half-open channel: reads block until the
// connection is closed, exactly as an SSH channel whose peer went away does.
type blockingConn struct {
	net.Conn
	closed chan struct{}
}

func newBlockingConn() *blockingConn {
	pr, pw := net.Pipe()
	_ = pw.Close()
	return &blockingConn{Conn: pr, closed: make(chan struct{})}
}

func (c *blockingConn) Read(p []byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *blockingConn) Write(p []byte) (int, error) {
	<-c.closed
	return 0, io.ErrClosedPipe
}

func (c *blockingConn) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return c.Conn.Close()
}

// blockingSSHChannel is a half-open ssh.Channel: every call parks until the
// channel is closed, which is what a peer that vanished looks like.
type blockingSSHChannel struct{ *blockingConn }

func (c *blockingSSHChannel) CloseWrite() error                              { return nil }
func (c *blockingSSHChannel) SendRequest(string, bool, []byte) (bool, error) { return false, nil }
func (c *blockingSSHChannel) Stderr() io.ReadWriter                          { return nil }

// A deadline on a transport that cannot be interrupted must still end the read,
// and it must say so: the caller has to tell "the link died" from "we gave up".
func TestBlockedReadEndsAtItsDeadline(t *testing.T) {
	conn := newBlockingConn()
	defer conn.Close()
	dl := deadlineSet{}
	dl.setReadDeadline(time.Now().Add(60 * time.Millisecond))

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		done <- runWithDeadline(dl.readAt(), func() { _ = conn.Close() }, func() error {
			_, err := conn.Read(make([]byte, 1))
			return err
		})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("read ended with %v, want a deadline error", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("read took %v to honour a 60ms deadline", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read never returned: a half-open transport blocked forever")
	}
}

// A write is the other half of the same promise: a peer that stopped reading
// must not park the writer.
func TestBlockedWriteEndsAtItsDeadline(t *testing.T) {
	conn := newBlockingConn()
	defer conn.Close()
	dl := deadlineSet{}
	dl.setWriteDeadline(time.Now().Add(60 * time.Millisecond))

	done := make(chan error, 1)
	go func() {
		done <- runWithDeadline(dl.writeAt(), func() { _ = conn.Close() }, func() error {
			_, err := conn.Write([]byte("x"))
			return err
		})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("write ended with %v, want a deadline error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("write never returned: a peer that stopped reading parked the writer")
	}
}

// A call that finishes before its deadline must report its own result, not a
// timeout, and must not close the transport.
func TestCallBeforeItsDeadlineKeepsItsResult(t *testing.T) {
	interrupted := false
	err := runWithDeadline(time.Now().Add(5*time.Second), func() { interrupted = true }, func() error {
		return io.ErrUnexpectedEOF
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("call reported %v, want its own error", err)
	}
	if interrupted {
		t.Fatal("a call inside its deadline interrupted its transport")
	}
}

// No deadline means no timer: an unbounded read is the caller's explicit choice.
func TestNoDeadlineMeansNoInterrupt(t *testing.T) {
	interrupted := false
	if err := runWithDeadline(time.Time{}, func() { interrupted = true }, func() error { return nil }); err != nil {
		t.Fatalf("call failed: %v", err)
	}
	if interrupted {
		t.Fatal("a call without a deadline interrupted its transport")
	}
}

// A deadline already in the past fails immediately, without touching the
// transport — net.Conn promises exactly this.
func TestExpiredDeadlineFailsImmediately(t *testing.T) {
	interrupted := false
	err := runWithDeadline(time.Now().Add(-time.Second), func() { interrupted = true }, func() error {
		t.Fatal("an expired deadline still ran the operation")
		return nil
	})
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expired deadline reported %v", err)
	}
	if interrupted {
		t.Fatal("an expired deadline closed the transport")
	}
}

// The SSH channel's own methods must wire the deadline through, since that is
// the bug the audit found: they returned nil and enforced nothing.
func TestSSHChannelEnforcesItsReadDeadline(t *testing.T) {
	conn := newBlockingConn()
	sc := &sshChannelConn{Channel: &blockingSSHChannel{blockingConn: conn}, dl: deadlineSet{}}
	defer sc.Close()
	if err := sc.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := sc.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("ssh channel read ended with %v, want a deadline error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ssh channel read never returned: the deadline was not enforced")
	}
}

// The relay's line-oriented stream has the same obligation.
func TestRPCStreamEnforcesItsReadDeadline(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	c := &rpcStreamConn{pr: pr, pw: pw}
	defer c.Close()
	if err := c.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("relay stream read ended with %v, want a deadline error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("relay stream read never returned: the deadline was not enforced")
	}
}
