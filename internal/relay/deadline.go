package relay

import (
	"os"
	"sync"
	"time"
)

// A deadline a transport cannot enforce is worse than no deadline: the caller
// believes a read will return, and it never does. An SSH channel and a relay
// pipe have no way to cancel a blocked read, so both are enforced the same way
// here — the transport is closed when the deadline passes, which unblocks the
// call, and the resulting close error is reported as the timeout the caller
// asked for.
//
// This is what makes a half-open connection visible. Without it, a channel
// whose peer went away (laptop suspended, NAT entry dropped, runtime restarted)
// blocks the reader until the process ends, and the window shows a spinner that
// never resolves.

// deadlineSet stores a transport's read and write deadlines.
type deadlineSet struct {
	mu    sync.Mutex
	read  time.Time
	write time.Time
}

func (d *deadlineSet) setDeadline(t time.Time) {
	d.mu.Lock()
	d.read, d.write = t, t
	d.mu.Unlock()
}

func (d *deadlineSet) setReadDeadline(t time.Time) {
	d.mu.Lock()
	d.read = t
	d.mu.Unlock()
}

func (d *deadlineSet) setWriteDeadline(t time.Time) {
	d.mu.Lock()
	d.write = t
	d.mu.Unlock()
}

func (d *deadlineSet) readAt() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.read
}

func (d *deadlineSet) writeAt() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.write
}

// runWithDeadline runs op, closing the transport through interrupt if dl passes
// first. interrupt must be what unblocks op. When the deadline is what ended
// the call, the error is os.ErrDeadlineExceeded — a net.Error whose Timeout()
// is true — regardless of the error the interrupted operation reported.
func runWithDeadline(dl time.Time, interrupt func(), op func() error) error {
	if dl.IsZero() {
		return op()
	}
	wait := time.Until(dl)
	if wait <= 0 {
		// The deadline was already in the past when the call started, which
		// net.Conn promises to report without touching the transport.
		return os.ErrDeadlineExceeded
	}
	var mu sync.Mutex
	fired := false
	done := make(chan struct{})
	t := time.AfterFunc(wait, func() {
		defer close(done)
		mu.Lock()
		fired = true
		mu.Unlock()
		interrupt()
	})
	err := op()
	if !t.Stop() {
		// The timer already started: wait for it to finish so the flag below is
		// final, rather than racing it and mislabelling a close as a failure.
		<-done
	}
	mu.Lock()
	wasDeadline := fired
	mu.Unlock()
	if wasDeadline {
		return os.ErrDeadlineExceeded
	}
	return err
}
