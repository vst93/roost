package relay

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func resetRecentRTTs() {
	recentRTTs.mu.Lock()
	recentRTTs.m = map[string]time.Duration{}
	recentRTTs.mu.Unlock()
}

type pingHarness struct {
	waits    chan time.Duration
	proceed  chan struct{}
	timeouts chan time.Duration
	dead     chan struct{}
	done     chan struct{}

	mu       sync.Mutex
	now      time.Time
	rtts     []time.Duration
	rttIndex int
	failAt   int
	calls    int
}

func startPingHarness(t *testing.T, opts pingStreamOptions, rtts []time.Duration, failAt int) *pingHarness {
	t.Helper()
	h := &pingHarness{
		waits:    make(chan time.Duration, 64),
		proceed:  make(chan struct{}),
		timeouts: make(chan time.Duration, 64),
		dead:     make(chan struct{}),
		done:     make(chan struct{}),
		now:      time.Unix(1000, 0),
		rtts:     rtts,
		failAt:   failAt,
	}
	if opts.now == nil {
		opts.now = h.Now
	}
	if opts.wait == nil {
		opts.wait = h.Wait
	}
	if opts.ping == nil {
		opts.ping = h.Ping
	}
	if opts.onDead == nil {
		opts.onDead = func() { close(h.dead) }
	}
	if opts.fallbackInterval == 0 {
		opts.fallbackInterval = streamPingInterval
	}
	if opts.fallbackTimeout == 0 {
		opts.fallbackTimeout = streamPingTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		defer close(h.done)
		runPingStream(ctx, opts)
	}()
	return h
}

func (h *pingHarness) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *pingHarness) Wait(ctx context.Context, d time.Duration) bool {
	h.waits <- d
	select {
	case <-h.proceed:
		return true
	case <-ctx.Done():
		return false
	}
}

func (h *pingHarness) Ping(_ context.Context, timeout time.Duration) error {
	h.mu.Lock()
	h.calls++
	call := h.calls
	if h.failAt == call {
		h.mu.Unlock()
		return errors.New("ping failed")
	}
	h.timeouts <- timeout
	if len(h.rtts) > 0 {
		i := h.rttIndex
		if i >= len(h.rtts) {
			i = len(h.rtts) - 1
		}
		h.now = h.now.Add(h.rtts[i])
		if h.rttIndex < len(h.rtts)-1 {
			h.rttIndex++
		}
	}
	h.mu.Unlock()
	return nil
}

func (h *pingHarness) next(t *testing.T, wantInterval, wantTimeout time.Duration) {
	t.Helper()
	var interval time.Duration
	select {
	case interval = <-h.waits:
	case <-time.After(time.Second):
		t.Fatal("ping loop did not schedule an interval")
	}
	if interval != wantInterval {
		t.Fatalf("ping interval = %v, want %v", interval, wantInterval)
	}
	h.proceed <- struct{}{}
	var timeout time.Duration
	select {
	case timeout = <-h.timeouts:
	case <-time.After(time.Second):
		t.Fatal("ping loop did not send a ping")
	}
	if timeout != wantTimeout {
		t.Fatalf("pong timeout = %v, want %v", timeout, wantTimeout)
	}
}

func TestPingParamsClampAndDefaults(t *testing.T) {
	cases := []struct {
		name     string
		state    pingRTTState
		interval time.Duration
		timeout  time.Duration
	}{
		{"no sample uses defaults", pingRTTState{}, 15 * time.Second, 5 * time.Second},
		{"fast RTT at floors", pingRTTState{rtt: 100 * time.Millisecond, has: true}, 15 * time.Second, 5 * time.Second},
		{"mid RTT follows formula", pingRTTState{rtt: 8 * time.Second, has: true}, 24 * time.Second, 25 * time.Second},
		{"slow RTT at ceilings", pingRTTState{rtt: 20 * time.Second, has: true}, 45 * time.Second, 30 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interval, timeout := pingParams(tc.state, streamPingInterval, streamPingTimeout)
			if interval != tc.interval || timeout != tc.timeout {
				t.Fatalf("params = (%v, %v), want (%v, %v)", interval, timeout, tc.interval, tc.timeout)
			}
		})
	}
}

func TestPingStreamAdaptsAndRecoversAfterRTTFalls(t *testing.T) {
	rtts := []time.Duration{10 * time.Second}
	for i := 0; i < 12; i++ {
		rtts = append(rtts, 100*time.Millisecond)
	}
	h := startPingHarness(t, pingStreamOptions{}, rtts, 0)
	// No history: default 15s interval and 5s timeout.
	h.next(t, 15*time.Second, 5*time.Second)
	// First pong measured 10s: timeout 3*10+1 = 30s (ceiling), interval 3*10 = 30s.
	h.next(t, 30*time.Second, 30*time.Second)
	// RTT falls to 100ms: EWMA decays and both return to their floors.
	sawIntermediate := false
	var lastInterval, lastTimeout time.Duration
	for i := 0; i < 11; i++ {
		var interval, timeout time.Duration
		select {
		case interval = <-h.waits:
		case <-time.After(time.Second):
			t.Fatal("ping loop did not schedule an interval")
		}
		h.proceed <- struct{}{}
		select {
		case timeout = <-h.timeouts:
		case <-time.After(time.Second):
			t.Fatal("ping loop did not send a ping")
		}
		if timeout > 5*time.Second && timeout < 30*time.Second {
			sawIntermediate = true
		}
		lastInterval, lastTimeout = interval, timeout
	}
	if !sawIntermediate {
		t.Fatal("timeout jumped straight from ceiling to floor instead of following the EWMA")
	}
	if lastInterval != 15*time.Second || lastTimeout != 5*time.Second {
		t.Fatalf("recovered params = (%v, %v), want (15s, 5s)", lastInterval, lastTimeout)
	}
}

func TestPingStreamSeedsFirstEstimateFromRecentRTT(t *testing.T) {
	h := startPingHarness(t, pingStreamOptions{
		seedRTT: 8 * time.Second,
		hasSeed: true,
	}, []time.Duration{100 * time.Millisecond}, 0)
	// Seeded estimate is used before the first pong: 3*8=24s interval, 3*8+1=25s timeout.
	h.next(t, 24*time.Second, 25*time.Second)
	// The first real pong at 100ms pulls the EWMA down from the seed.
	var interval time.Duration
	select {
	case interval = <-h.waits:
	case <-time.After(time.Second):
		t.Fatal("ping loop did not schedule an interval")
	}
	if interval <= 15*time.Second || interval >= 24*time.Second {
		t.Fatalf("seeded interval after first pong = %v, want between 15s and 24s", interval)
	}
}

func TestPingStreamClampsSeededHighRTT(t *testing.T) {
	h := startPingHarness(t, pingStreamOptions{
		seedRTT: 60 * time.Second,
		hasSeed: true,
	}, []time.Duration{60 * time.Second}, 0)
	h.next(t, 45*time.Second, 30*time.Second)
}

func TestPingStreamClosesOnPingErrorWithoutSpuriousCancelDeath(t *testing.T) {
	h := startPingHarness(t, pingStreamOptions{}, []time.Duration{100 * time.Millisecond}, 1)
	var interval time.Duration
	select {
	case interval = <-h.waits:
	case <-time.After(time.Second):
		t.Fatal("ping loop did not schedule an interval")
	}
	if interval != 15*time.Second {
		t.Fatalf("interval = %v, want 15s", interval)
	}
	h.proceed <- struct{}{}
	select {
	case <-h.dead:
	case <-time.After(time.Second):
		t.Fatal("a failed ping never reported the peer dead")
	}

}

func TestPingStreamCancelDoesNotCallOnDead(t *testing.T) {
	dead := make(chan struct{})
	waits := make(chan time.Duration, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runPingStream(ctx, pingStreamOptions{
			ping: func(context.Context, time.Duration) error { return nil },
			wait: func(_ context.Context, d time.Duration) bool {
				waits <- d
				<-ctx.Done()
				return false
			},
			onDead:           func() { close(dead) },
			fallbackInterval: streamPingInterval,
			fallbackTimeout:  streamPingTimeout,
		})
	}()
	select {
	case <-waits:
	case <-time.After(time.Second):
		t.Fatal("ping loop never waited")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("ping loop did not stop on cancel")
	}
	select {
	case <-dead:
		t.Fatal("cancel was reported as a dead peer")
	default:
	}
}

func TestResumeProbeTimeoutUsesRecentRTT(t *testing.T) {
	cases := []struct {
		name string
		rtt  time.Duration
		has  bool
		want time.Duration
	}{
		{"no measurement keeps 1.5s", 0, false, 1500 * time.Millisecond},
		{"fast link stays at floor", 100 * time.Millisecond, true, 1500 * time.Millisecond},
		{"moderate link scales", 2 * time.Second, true, 5 * time.Second},
		{"slow link clamps at 8s", 10 * time.Second, true, 8 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resumeProbeTimeoutFor(tc.rtt, tc.has); got != tc.want {
				t.Fatalf("resume probe timeout = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRecentLatencyReadingSeedsNewMux(t *testing.T) {
	resetRecentRTTs()
	t.Cleanup(resetRecentRTTs)
	ts, _ := startFakeMuxRPCServer(t, nil)
	key := relayRTTKey(ts.URL, "secret-token", "herdr-tui")
	recordRecentRTT(key, 9*time.Second)
	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	m := liveRelayMux(ts.URL, "secret-token", "herdr-tui")
	if m == nil {
		t.Fatal("mux did not open")
	}
	rtt, ok := m.recentRTTSample()
	if !ok || rtt != 9*time.Second {
		t.Fatalf("new mux seed RTT = (%v, %v), want (9s, true)", rtt, ok)
	}
}
