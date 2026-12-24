package client

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

// Latency measurement cadence. Automatic probes are deliberately sparse: one
// after a connection settles, and one on resume only when the last reading is
// old, never a periodic timer.
const (
	latencyConnectDelay    = 3 * time.Second
	latencyMinAutoInterval = 60 * time.Second
	latencyFailureBackoff  = 5 * time.Minute
	latencyResumeStale     = 10 * time.Minute
	latencyProbeTimeout    = 5 * time.Second
	latencyManualAttempts  = 3
)

// ErrLatencyNotConnected means the source has no live connection to probe.
var ErrLatencyNotConnected = errors.New("latency: source not connected")

// ErrLatencyBusy means a latency measurement is already running for the source.
var ErrLatencyBusy = errors.New("latency: measurement already running")

// LatencyFailure classifies a failed probe into the small set of causes the
// window names instead of echoing raw transport errors.
type LatencyFailure string

const (
	LatencyFailureTimeout      LatencyFailure = "timeout"
	LatencyFailureUnreachable  LatencyFailure = "unreachable"
	LatencyFailureNotConnected LatencyFailure = "not-connected"
)

// LatencySample is the latest in-memory measurement for a source. It never
// leaves the process and is not written to settings.
type LatencySample struct {
	RTT time.Duration
	At  time.Time
	Err error
}

// LatencyResult is one manual test's successful samples and their mean/range.
type LatencyResult struct {
	Samples []time.Duration
	Mean    time.Duration
	Min     time.Duration
	Max     time.Duration
}

// LatencyProbe measures one round trip on an existing transport.
type LatencyProbe func(context.Context) (time.Duration, error)

type latencyState struct {
	sample    LatencySample
	hasSample bool
	measuring bool
	lastAuto  time.Time
	lastFail  time.Time
	timerGen  uint64
	timerStop func() bool
}

// SetLatencyProbe injects a probe for one source. App uses it to attach the
// relay and SSH probes; tests use it to supply deterministic RTTs. A nil probe
// restores the adapter's own LatencyProber fallback.
func (c *Client) SetLatencyProbe(id core.SourceID, probe LatencyProbe) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.probes == nil {
		c.probes = map[core.SourceID]LatencyProbe{}
	}
	if probe == nil {
		delete(c.probes, id)
		return
	}
	c.probes[id] = probe
}

// SetLatencyClock replaces the clock and timer used for latency scheduling and
// staleness checks. It exists so time-dependent rules are tested without wait.
func (c *Client) SetLatencyClock(now func() time.Time, after func(time.Duration, func()) func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now == nil {
		c.latencyNow = time.Now
	} else {
		c.latencyNow = now
	}
	if after == nil {
		c.latencyAfter = defaultLatencyAfter
	} else {
		c.latencyAfter = after
	}
}

func defaultLatencyAfter(d time.Duration, fn func()) func() bool {
	t := time.AfterFunc(d, fn)
	return t.Stop
}

func (c *Client) latencyNowLocked() time.Time {
	if c.latencyNow != nil {
		return c.latencyNow()
	}
	return time.Now()
}

func (c *Client) latencyAfterLocked(d time.Duration, fn func()) func() bool {
	if c.latencyAfter != nil {
		return c.latencyAfter(d, fn)
	}
	return defaultLatencyAfter(d, fn)
}

func (c *Client) latencyStateLocked(id core.SourceID) *latencyState {
	if c.latency == nil {
		c.latency = map[core.SourceID]*latencyState{}
	}
	st := c.latency[id]
	if st == nil {
		st = &latencyState{}
		c.latency[id] = st
	}
	return st
}

// Latency returns the latest in-memory measurement for a source.
func (c *Client) Latency(id core.SourceID) (LatencySample, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.latency[id]
	if st == nil || !st.hasSample {
		return LatencySample{}, false
	}
	return st.sample, true
}

// LatencyMeasuring reports whether a probe is in flight for a source.
func (c *Client) LatencyMeasuring(id core.SourceID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.latency[id]
	return st != nil && st.measuring
}

// LatencyFailureOf classifies a probe error into the window's failure words.
func LatencyFailureOf(err error) LatencyFailure {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrLatencyNotConnected), errors.Is(err, relay.ErrNoLiveConnection):
		return LatencyFailureNotConnected
	case errors.Is(err, context.DeadlineExceeded):
		return LatencyFailureTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return LatencyFailureTimeout
	}
	return LatencyFailureUnreachable
}

func (c *Client) probeForLocked(conn *Conn, id core.SourceID) (LatencyProbe, error) {
	if conn == nil || conn.State != StateConnected || conn.Adapter == nil {
		return nil, ErrLatencyNotConnected
	}
	if probe := c.probes[id]; probe != nil {
		return probe, nil
	}
	if prober, ok := conn.Adapter.(adapter.LatencyProber); ok {
		return prober.ProbeLatency, nil
	}
	return nil, ErrLatencyNotConnected
}

// TestLatency runs the manual test: up to three consecutive probes over the
// existing transport, stopping at the first failure. Each successful probe is
// kept as the latest sample, and the returned result carries mean and range.
func (c *Client) TestLatency(ctx context.Context, id core.SourceID) (LatencyResult, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return LatencyResult{}, ErrLatencyNotConnected
	}
	conn := c.conns[id]
	probe, err := c.probeForLocked(conn, id)
	if err != nil {
		c.recordLatencySampleLocked(id, LatencySample{At: c.latencyNowLocked(), Err: err})
		c.mu.Unlock()
		c.stateChanged()
		return LatencyResult{}, err
	}
	st := c.latencyStateLocked(id)
	if st.measuring {
		c.mu.Unlock()
		return LatencyResult{}, ErrLatencyBusy
	}
	st.measuring = true
	c.mu.Unlock()
	c.stateChanged()

	var out LatencyResult
	var runErr error
	for i := 0; i < latencyManualAttempts; i++ {
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		pctx, cancel := context.WithTimeout(ctx, latencyProbeTimeout)
		rtt, perr := probe(pctx)
		cancel()
		if perr == nil && rtt < 0 {
			perr = errors.New("latency: negative round trip")
		}
		if perr != nil {
			runErr = perr
			break
		}
		out.Samples = append(out.Samples, rtt)
		c.mu.Lock()
		now := c.latencyNowLocked()
		c.recordLatencySampleLocked(id, LatencySample{RTT: rtt, At: now})
		st = c.latencyStateLocked(id)
		st.lastFail = time.Time{}
		c.mu.Unlock()
	}
	if len(out.Samples) == 0 {
		if runErr == nil {
			runErr = ErrLatencyNotConnected
		}
		out = LatencyResult{}
	} else {
		var total time.Duration
		out.Min, out.Max = out.Samples[0], out.Samples[0]
		for _, rtt := range out.Samples {
			total += rtt
			if rtt < out.Min {
				out.Min = rtt
			}
			if rtt > out.Max {
				out.Max = rtt
			}
		}
		out.Mean = total / time.Duration(len(out.Samples))
	}
	c.mu.Lock()
	st = c.latencyStateLocked(id)
	st.measuring = false
	if runErr != nil {
		now := c.latencyNowLocked()
		c.recordLatencySampleLocked(id, LatencySample{At: now, Err: runErr})
		st.lastFail = now
	}
	c.mu.Unlock()
	c.stateChanged()
	if runErr != nil {
		return out, runErr
	}
	return out, nil
}

func (c *Client) recordLatencySampleLocked(id core.SourceID, sample LatencySample) {
	st := c.latencyStateLocked(id)
	st.sample = sample
	st.hasSample = true
}

// scheduleLatencyAfterConnect arranges the single post-connect probe once the
// new connection has settled.
func (c *Client) scheduleLatencyAfterConnect(id core.SourceID) {
	c.mu.Lock()
	if c.closed || c.background {
		c.mu.Unlock()
		return
	}
	st := c.latencyStateLocked(id)
	if st.timerStop != nil {
		st.timerStop()
		st.timerStop = nil
	}
	st.timerGen++
	gen := st.timerGen
	stop := c.latencyAfterLocked(latencyConnectDelay, func() {
		c.mu.Lock()
		cur := c.latency[id]
		if cur == nil || cur.timerGen != gen {
			c.mu.Unlock()
			return
		}
		cur.timerStop = nil
		c.mu.Unlock()
		c.maybeAutoLatency(id, false)
	})
	st.timerStop = stop
	c.mu.Unlock()
}

// ResumeLatency is the foreground/resume trigger: each connected source whose
// last measurement is older than ten minutes gets one probe, subject to the
// same cadence, failure backoff, background and reentry rules.
func (c *Client) ResumeLatency() {
	c.mu.Lock()
	if c.closed || c.background {
		c.mu.Unlock()
		return
	}
	var ids []core.SourceID
	for id, conn := range c.conns {
		if conn != nil && conn.State == StateConnected {
			ids = append(ids, id)
		}
	}
	c.mu.Unlock()
	for _, id := range ids {
		c.maybeAutoLatency(id, true)
	}
}

func (c *Client) maybeAutoLatency(id core.SourceID, resume bool) {
	c.mu.Lock()
	if c.closed || c.background {
		c.mu.Unlock()
		return
	}
	conn := c.conns[id]
	probe, err := c.probeForLocked(conn, id)
	if err != nil {
		c.mu.Unlock()
		return
	}
	st := c.latencyStateLocked(id)
	if st.measuring {
		c.mu.Unlock()
		return
	}
	now := c.latencyNowLocked()
	if !st.lastFail.IsZero() && now.Sub(st.lastFail) < latencyFailureBackoff {
		c.mu.Unlock()
		return
	}
	if !st.lastAuto.IsZero() && now.Sub(st.lastAuto) < latencyMinAutoInterval {
		c.mu.Unlock()
		return
	}
	if resume && st.hasSample && now.Sub(st.sample.At) < latencyResumeStale {
		c.mu.Unlock()
		return
	}
	st.measuring = true
	st.lastAuto = now
	connCtx := conn.ctx
	c.mu.Unlock()
	c.stateChanged()
	go c.runAutoLatency(id, probe, connCtx)
}

func (c *Client) runAutoLatency(id core.SourceID, probe LatencyProbe, base context.Context) {
	if base == nil {
		base = context.Background()
	}
	pctx, cancel := context.WithTimeout(base, latencyProbeTimeout)
	rtt, err := probe(pctx)
	cancel()
	if err == nil && rtt < 0 {
		err = errors.New("latency: negative round trip")
	}
	c.mu.Lock()
	st := c.latencyStateLocked(id)
	now := c.latencyNowLocked()
	st.measuring = false
	if err != nil {
		st.sample = LatencySample{At: now, Err: err}
		st.hasSample = true
		st.lastFail = now
	} else {
		st.sample = LatencySample{RTT: rtt, At: now}
		st.hasSample = true
		st.lastFail = time.Time{}
	}
	c.mu.Unlock()
	c.stateChanged()
}

func (c *Client) stopLatencyTimersLocked() {
	for _, st := range c.latency {
		if st.timerStop != nil {
			st.timerStop()
			st.timerStop = nil
		}
		st.timerGen++
	}
}
