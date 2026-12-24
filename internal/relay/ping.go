package relay

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Stream liveness. A tunnel is only useful while both ends answer, and neither
// io.Copy can tell a quiet tunnel from a dead one, so the WebSocket's own ping
// carries that judgement: a pong that does not arrive closes the stream and
// lets the two copies finish.
//
// The ping cadence follows an EWMA of completed pong round trips. A fast link
// settles at the 15s floor, a slow one stretches the timeout and interval up to
// their ceilings, and a recovered link falls back to the floor. Before any
// pong, a recent latency reading for the same transport seeds the estimate;
// otherwise the defaults below apply.
const (
	streamPingMinInterval = 15 * time.Second
	streamPingMaxInterval = 45 * time.Second
	streamPingMinTimeout  = 5 * time.Second
	streamPingMaxTimeout  = 30 * time.Second

	resumeProbeMinTimeout = 1500 * time.Millisecond
	resumeProbeMaxTimeout = 8 * time.Second
)

// They are variables so a test can shorten the no-history defaults; nothing in
// production writes to them.
var (
	streamPingInterval = 15 * time.Second
	streamPingTimeout  = 5 * time.Second
)

// pingRTTState keeps the EWMA of completed pong round trips. The latest sample
// carries one quarter of the weight so a sustained RTT change is absorbed in a
// few heartbeats and a recovered link returns to the 15s floor.
type pingRTTState struct {
	rtt time.Duration
	has bool
}

func (s *pingRTTState) seed(rtt time.Duration) {
	if rtt < 0 {
		rtt = 0
	}
	s.rtt = rtt
	s.has = true
}

func (s *pingRTTState) observe(sample time.Duration) {
	if sample < 0 {
		sample = 0
	}
	if !s.has {
		s.rtt = sample
		s.has = true
		return
	}
	s.rtt = (3*s.rtt + sample) / 4
}

func clampDuration(v, min, max time.Duration) time.Duration {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// pingParams turns the current RTT estimate into the next pong timeout and ping
// interval. Without a sample the caller's defaults apply unchanged.
func pingParams(state pingRTTState, defaultInterval, defaultTimeout time.Duration) (interval, timeout time.Duration) {
	if !state.has {
		return defaultInterval, defaultTimeout
	}
	timeout = clampDuration(3*state.rtt+time.Second, streamPingMinTimeout, streamPingMaxTimeout)
	interval = clampDuration(3*state.rtt, streamPingMinInterval, streamPingMaxInterval)
	return interval, timeout
}

// resumeProbeTimeoutFor sizes a resume health probe from the link's latest RTT.
// Without a measurement it keeps the original 1.5s budget.
func resumeProbeTimeoutFor(rtt time.Duration, has bool) time.Duration {
	if !has || rtt < 0 {
		return resumeProbeMinTimeout
	}
	return clampDuration(2*rtt+time.Second, resumeProbeMinTimeout, resumeProbeMaxTimeout)
}

// pingStreamOptions exists so tests can replace the clock, waiting and ping
// operation without touching a real socket or sleeping.
type pingStreamOptions struct {
	ping             func(context.Context, time.Duration) error
	now              func() time.Time
	wait             func(context.Context, time.Duration) bool
	onDead           func()
	onPong           func(time.Duration)
	fallbackInterval time.Duration
	fallbackTimeout  time.Duration
	seedRTT          time.Duration
	hasSeed          bool
}

func waitPingTimer(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func runPingStream(ctx context.Context, opts pingStreamOptions) {
	if opts.ping == nil {
		return
	}
	if opts.now == nil {
		opts.now = time.Now
	}
	if opts.wait == nil {
		opts.wait = waitPingTimer
	}
	var state pingRTTState
	if opts.hasSeed {
		state.seed(opts.seedRTT)
	}
	for {
		interval, timeout := pingParams(state, opts.fallbackInterval, opts.fallbackTimeout)
		if !opts.wait(ctx, interval) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		start := opts.now()
		if err := opts.ping(ctx, timeout); err != nil {
			if ctx.Err() != nil {
				return
			}
			if opts.onDead != nil {
				opts.onDead()
			}
			return
		}
		elapsed := opts.now().Sub(start)
		if elapsed < 0 {
			elapsed = 0
		}
		state.observe(elapsed)
		if opts.onPong != nil {
			opts.onPong(elapsed)
		}
	}
}

func pingWebSocket(ws *websocket.Conn) func(context.Context, time.Duration) error {
	return func(ctx context.Context, timeout time.Duration) error {
		pctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return ws.Ping(pctx)
	}
}

// pingStream pings ws until ctx ends or the peer stops answering within the
// adaptive pong timeout, then calls onDead once. It returns immediately; the
// pings run in the background. interval and timeout are the no-history
// defaults, so callers cannot force a cadence below the production floor once
// a pong has been measured.
func pingStream(ctx context.Context, ws *websocket.Conn, interval, timeout time.Duration, onDead func()) {
	go runPingStream(ctx, pingStreamOptions{
		ping:             pingWebSocket(ws),
		onDead:           onDead,
		fallbackInterval: interval,
		fallbackTimeout:  timeout,
	})
}

// startPingStream is the production entry point shared by the relay server and
// clients. key identifies the transport in the recent-RTT cache: a new stream
// on an already-measured source starts from that reading, and every pong
// refreshes it.
func startPingStream(ctx context.Context, ws *websocket.Conn, key string, onPong func(time.Duration), onDead func()) {
	seed, hasSeed := recentRTT(key)
	go runPingStream(ctx, pingStreamOptions{
		ping:             pingWebSocket(ws),
		onDead:           onDead,
		fallbackInterval: streamPingInterval,
		fallbackTimeout:  streamPingTimeout,
		seedRTT:          seed,
		hasSeed:          hasSeed,
		onPong: func(rtt time.Duration) {
			if key != "" {
				recordRecentRTT(key, rtt)
			}
			if onPong != nil {
				onPong(rtt)
			}
		},
	})
}

// recentRTTs remembers the last measured round trip per transport identity so
// a stream opened after the round-2 latency probe (or a reconnect) can seed its
// first heartbeat estimate instead of starting blind.
var recentRTTs = struct {
	mu sync.Mutex
	m  map[string]time.Duration
}{m: map[string]time.Duration{}}

func relayRTTKey(endpoint, token, targetID string) string {
	return strings.TrimSpace(endpoint) + "\x00" + token + "\x00" + targetID
}

func recordRecentRTT(key string, rtt time.Duration) {
	if key == "" {
		return
	}
	if rtt < 0 {
		rtt = 0
	}
	recentRTTs.mu.Lock()
	recentRTTs.m[key] = rtt
	recentRTTs.mu.Unlock()
}

func recentRTT(key string) (time.Duration, bool) {
	if key == "" {
		return 0, false
	}
	recentRTTs.mu.Lock()
	rtt, ok := recentRTTs.m[key]
	recentRTTs.mu.Unlock()
	return rtt, ok
}
