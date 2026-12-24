package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// ErrNoLiveConnection means there is no already-open shared transport for a
// latency probe. Probes never dial a fresh connection just to measure.
var ErrNoLiveConnection = errors.New("relay: no live connection")

const relayProbeTimeout = 5 * time.Second

func probeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, relayProbeTimeout)
}

// ProbeRelayLatency measures one real round trip to a relay source. When the
// source has a live multiplexed WebSocket it pings that link; otherwise it
// times one lightweight GET /health over the shared HTTP transport.
func ProbeRelayLatency(ctx context.Context, endpoint, token, targetID string) (time.Duration, error) {
	ctx, cancel := probeContext(ctx)
	defer cancel()
	trimmed := strings.TrimSpace(endpoint)
	if m := liveRelayMux(trimmed, token, targetID); m != nil {
		start := time.Now()
		err := m.ws.Ping(ctx)
		elapsed := time.Since(start)
		if err != nil {
			return 0, err
		}
		m.recordRTT(elapsed)
		return elapsed, nil
	}
	hc, base, err := RelayHTTPClient(endpoint, token)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/health", nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	elapsed := time.Since(start)
	if readErr != nil {
		return 0, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, fmt.Errorf("relay health: HTTP %d", resp.StatusCode)
	}
	recordRecentRTT(relayRTTKey(trimmed, token, targetID), elapsed)
	return elapsed, nil
}

func liveRelayMux(endpoint, token, targetID string) *rpcMux {
	rpcMuxDialers.mu.Lock()
	defer rpcMuxDialers.mu.Unlock()
	for d := range rpcMuxDialers.set {
		if strings.TrimSpace(d.endpoint) != endpoint || d.token != token || d.targetID != targetID {
			continue
		}
		d.mu.Lock()
		m := d.mux
		if m != nil && !m.alive() {
			m = nil
		}
		d.mu.Unlock()
		if m != nil {
			return m
		}
	}
	return nil
}

// ProbeSSHLatency times one keepalive@openssh.com global request on the shared
// authenticated SSH client for cfg. It never opens a new SSH connection.
func ProbeSSHLatency(ctx context.Context, cfg SSHConfig) (time.Duration, error) {
	ctx, cancel := probeContext(ctx)
	defer cancel()
	key := sshConnKey(cfg)
	sshPool.mu.Lock()
	entry := sshPool.entries[key]
	var client *ssh.Client
	if entry != nil && entry.client != nil && !entry.closed {
		client = entry.client
	}
	sshPool.mu.Unlock()
	if client == nil {
		return 0, ErrNoLiveConnection
	}
	start := time.Now()
	replied := make(chan error, 1)
	go func() {
		_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
		replied <- err
	}()
	select {
	case err := <-replied:
		elapsed := time.Since(start)
		if err != nil {
			return 0, err
		}
		sshPool.recordRTT(key, entry, client, elapsed)
		return elapsed, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}
