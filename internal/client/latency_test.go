package client

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

type fakeLatencyTimer struct {
	due     time.Time
	fn      func()
	stopped bool
	fired   bool
}

type fakeLatencyClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeLatencyTimer
}

func newFakeLatencyClock() *fakeLatencyClock {
	return &fakeLatencyClock{now: time.Unix(1000, 0)}
}

func (c *fakeLatencyClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeLatencyClock) After(d time.Duration, fn func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeLatencyTimer{due: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if t.stopped || t.fired {
			return false
		}
		t.stopped = true
		return true
	}
}

func (c *fakeLatencyClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		now := c.now
		var next *fakeLatencyTimer
		for _, t := range c.timers {
			if t.stopped || t.fired || t.due.After(now) {
				continue
			}
			if next == nil || t.due.Before(next.due) {
				next = t
			}
		}
		if next == nil {
			c.mu.Unlock()
			return
		}
		next.fired = true
		fn := next.fn
		c.mu.Unlock()
		fn()
	}
}

func latencyTestClient(t *testing.T) (*Client, *fakeLatencyClock) {
	t.Helper()
	c := New()
	t.Cleanup(c.Close)
	clk := newFakeLatencyClock()
	c.SetLatencyClock(clk.Now, clk.After)
	return c, clk
}

func addConnectedLatencySource(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c.Add(ctx, core.Source{ID: "demo", Kind: core.KindHermes}, build)
	waitFor(t, func() bool {
		conn, ok := c.Conn("demo")
		return ok && conn.State == StateConnected
	})
}

func TestLatencyAutoProbesOnceAfterConnect(t *testing.T) {
	c, clk := latencyTestClient(t)
	var calls atomic.Int32
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		calls.Add(1)
		return 18 * time.Millisecond, nil
	})
	addConnectedLatencySource(t, c)
	if calls.Load() != 0 {
		t.Fatalf("probe ran before the connection settled: %d", calls.Load())
	}
	clk.Advance(3 * time.Second)
	waitFor(t, func() bool {
		s, ok := c.Latency("demo")
		return ok && s.Err == nil && s.RTT == 18*time.Millisecond
	})
	if calls.Load() != 1 {
		t.Fatalf("probe calls after connect = %d, want 1", calls.Load())
	}
	clk.Advance(10 * time.Minute)
	if calls.Load() != 1 {
		t.Fatalf("a periodic probe ran without a trigger: %d", calls.Load())
	}
}

func TestLatencyAutoRespectsSixtySecondInterval(t *testing.T) {
	c, clk := latencyTestClient(t)
	var calls atomic.Int32
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		calls.Add(1)
		return 12 * time.Millisecond, nil
	})
	addConnectedLatencySource(t, c)
	clk.Advance(3 * time.Second)
	waitFor(t, func() bool { return calls.Load() == 1 })
	clk.Advance(29 * time.Second)
	c.maybeAutoLatency("demo", false)
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("auto probe repeated after 29s: %d", calls.Load())
	}
	clk.Advance(31 * time.Second)
	c.maybeAutoLatency("demo", false)
	waitFor(t, func() bool { return calls.Load() == 2 })
}

func TestLatencyAutoBacksOffFiveMinutesAfterFailure(t *testing.T) {
	c, clk := latencyTestClient(t)
	var calls atomic.Int32
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		calls.Add(1)
		return 0, context.DeadlineExceeded
	})
	addConnectedLatencySource(t, c)
	clk.Advance(3 * time.Second)
	waitFor(t, func() bool {
		s, ok := c.Latency("demo")
		return ok && errors.Is(s.Err, context.DeadlineExceeded)
	})
	clk.Advance(4 * time.Minute)
	c.maybeAutoLatency("demo", false)
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("auto probe retried during the failure backoff: %d", calls.Load())
	}
	clk.Advance(1 * time.Minute)
	c.maybeAutoLatency("demo", false)
	waitFor(t, func() bool { return calls.Load() == 2 })
}

func TestLatencyAutoStaysOffInBackgroundAndRunsOnResume(t *testing.T) {
	c, clk := latencyTestClient(t)
	var calls atomic.Int32
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		calls.Add(1)
		return 9 * time.Millisecond, nil
	})
	addConnectedLatencySource(t, c)
	c.SetBackground(true)
	clk.Advance(3 * time.Second)
	c.ResumeLatency()
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("probe ran while the app was in the background: %d", calls.Load())
	}
	c.SetBackground(false)
	c.ResumeLatency()
	waitFor(t, func() bool {
		s, ok := c.Latency("demo")
		return ok && s.Err == nil && s.RTT == 9*time.Millisecond
	})
	if calls.Load() != 1 {
		t.Fatalf("resume probe calls = %d, want 1", calls.Load())
	}
}

func TestLatencyResumeSkipsFreshMeasurement(t *testing.T) {
	c, clk := latencyTestClient(t)
	var calls atomic.Int32
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		calls.Add(1)
		return 8 * time.Millisecond, nil
	})
	addConnectedLatencySource(t, c)
	clk.Advance(3 * time.Second)
	waitFor(t, func() bool { return calls.Load() == 1 })
	clk.Advance(9 * time.Minute)
	c.ResumeLatency()
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("resume probed a source measured less than ten minutes ago: %d", calls.Load())
	}
	clk.Advance(2 * time.Minute)
	c.ResumeLatency()
	waitFor(t, func() bool { return calls.Load() == 2 })
}

func TestLatencyMeasurementDoesNotReenter(t *testing.T) {
	c, clk := latencyTestClient(t)
	_ = clk
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var once sync.Once
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		if calls.Add(1) == 1 {
			once.Do(func() { close(started) })
		}
		<-release
		return 20 * time.Millisecond, nil
	})
	addConnectedLatencySource(t, c)
	done := make(chan error, 1)
	go func() {
		_, err := c.TestLatency(context.Background(), "demo")
		done <- err
	}()
	<-started
	c.maybeAutoLatency("demo", true)
	c.ResumeLatency()
	if _, err := c.TestLatency(context.Background(), "demo"); !errors.Is(err, ErrLatencyBusy) {
		t.Fatalf("second manual test error = %v, want busy", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("probe entered more than once while measuring: %d", calls.Load())
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("manual probe calls = %d, want 3", calls.Load())
	}
}

func TestManualLatencyAveragesThreeAndStopsOnError(t *testing.T) {
	c, _ := latencyTestClient(t)
	results := []struct {
		rtt time.Duration
		err error
	}{
		{16 * time.Millisecond, nil},
		{18 * time.Millisecond, nil},
		{21 * time.Millisecond, nil},
	}
	var idx atomic.Int32
	c.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		i := int(idx.Add(1)) - 1
		if i >= len(results) {
			i = len(results) - 1
		}
		return results[i].rtt, results[i].err
	})
	addConnectedLatencySource(t, c)
	res, err := c.TestLatency(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Samples) != 3 || res.Min != 16*time.Millisecond || res.Max != 21*time.Millisecond {
		t.Fatalf("result = %+v", res)
	}
	if res.Mean < 18*time.Millisecond || res.Mean > 19*time.Millisecond {
		t.Fatalf("mean = %v", res.Mean)
	}
	idx.Store(0)
	results = []struct {
		rtt time.Duration
		err error
	}{
		{16 * time.Millisecond, nil},
		{0, context.DeadlineExceeded},
	}
	res, err = c.TestLatency(context.Background(), "demo")
	if !errors.Is(err, context.DeadlineExceeded) || len(res.Samples) != 1 {
		t.Fatalf("failure result = %+v, err = %v", res, err)
	}
	if idx.Load() != 2 {
		t.Fatalf("probe calls after error = %d, want 2", idx.Load())
	}
	sample, ok := c.Latency("demo")
	if !ok || !errors.Is(sample.Err, context.DeadlineExceeded) || LatencyFailureOf(sample.Err) != LatencyFailureTimeout {
		t.Fatalf("latest failure sample = %+v ok=%v", sample, ok)
	}
}

func TestLatencyNotConnectedIsClassified(t *testing.T) {
	c, _ := latencyTestClient(t)
	_, err := c.TestLatency(context.Background(), "missing")
	if !errors.Is(err, ErrLatencyNotConnected) {
		t.Fatalf("error = %v, want not connected", err)
	}
	if LatencyFailureOf(err) != LatencyFailureNotConnected {
		t.Fatalf("failure = %q", LatencyFailureOf(err))
	}
	if LatencyFailureOf(context.DeadlineExceeded) != LatencyFailureTimeout {
		t.Fatal("deadline should classify as timeout")
	}
	if LatencyFailureOf(errors.New("reset")) != LatencyFailureUnreachable {
		t.Fatal("transport error should classify as unreachable")
	}
}
