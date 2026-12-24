package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

const latencyManualTimeout = 20 * time.Second

type sourceLatencyTest struct {
	result client.LatencyResult
	err    error
}

// latencyShareWindow bounds how long one connection's automatic probe result is
// reused by its sibling rows instead of probing the same channel again.
const latencyShareWindow = 5 * time.Second

type latencyShareKey struct {
	cl    *client.Client
	owner core.SourceID
}

// sharedLatencyState coalesces probes for one connection: siblings share the
// in-flight probe and its recent result, while a manual test bypasses the cache
// so each of its attempts is a real round trip.
type sharedLatencyState struct {
	mu       sync.Mutex
	inFlight chan struct{}
	has      bool
	manual   bool
	rtt      time.Duration
	err      error
	at       time.Time
}

var latencyShares sync.Map

func (s *sharedLatencyState) probe(ctx context.Context, fn client.LatencyProbe) (time.Duration, error) {
	s.mu.Lock()
	if s.manual {
		s.mu.Unlock()
		rtt, err := fn(ctx)
		s.mu.Lock()
		s.rtt, s.err, s.at, s.has = rtt, err, time.Now(), true
		s.mu.Unlock()
		return rtt, err
	}
	if s.has && time.Since(s.at) < latencyShareWindow {
		rtt, err := s.rtt, s.err
		s.mu.Unlock()
		return rtt, err
	}
	if s.inFlight != nil {
		wait := s.inFlight
		s.mu.Unlock()
		select {
		case <-wait:
			s.mu.Lock()
			rtt, err := s.rtt, s.err
			s.mu.Unlock()
			return rtt, err
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	wait := make(chan struct{})
	s.inFlight = wait
	s.mu.Unlock()
	rtt, err := fn(ctx)
	s.mu.Lock()
	s.rtt, s.err, s.at, s.has = rtt, err, time.Now(), true
	s.inFlight = nil
	close(wait)
	s.mu.Unlock()
	return rtt, err
}

func latencyShareState(cl *client.Client, owner core.SourceID) *sharedLatencyState {
	v, _ := latencyShares.LoadOrStore(latencyShareKey{cl: cl, owner: owner}, &sharedLatencyState{})
	return v.(*sharedLatencyState)
}

// sharedLatencyProbe wraps a connection probe so its siblings reuse the same
// in-flight probe or recent result.
func (a *App) sharedLatencyProbe(cl *client.Client, owner core.SourceID, probe client.LatencyProbe) client.LatencyProbe {
	if probe == nil {
		return nil
	}
	state := latencyShareState(cl, owner)
	return func(ctx context.Context) (time.Duration, error) {
		return state.probe(ctx, probe)
	}
}

func latencyOwnerOf(sources []core.Source, id core.SourceID) core.SourceID {
	for _, src := range sources {
		if src.ID == id {
			return secretOwner(src)
		}
	}
	return id
}

// connectionMemberIDs lists every sibling source sharing id's connection.
func (a *App) connectionMemberIDs(id core.SourceID) []core.SourceID {
	sources := a.settings.Get().Sources
	owner := latencyOwnerOf(sources, id)
	var ids []core.SourceID
	for _, src := range sources {
		if secretOwner(src) == owner {
			ids = append(ids, src.ID)
		}
	}
	if len(ids) == 0 {
		ids = []core.SourceID{id}
	}
	return ids
}

// addSource is the single place the window connects a source, so relay and SSH
// transports also get their latency probes registered in the client layer.
func (a *App) addSource(cl *client.Client, src core.Source) {
	cl.Add(a.ctx, src, a.build)
	if probe := a.latencyProbe(src); probe != nil {
		cl.SetLatencyProbe(src.ID, a.sharedLatencyProbe(cl, secretOwner(src), probe))
	}
}

func (a *App) latencyProbe(src core.Source) client.LatencyProbe {
	switch src.Transport {
	case "relay-http":
		if strings.TrimSpace(src.Addr) == "" {
			return nil
		}
		endpoint := src.Addr
		token := a.secret(secretOwner(src), "token")
		targetID := latencyRelayTarget(src)
		return func(ctx context.Context) (time.Duration, error) {
			return relay.ProbeRelayLatency(ctx, endpoint, token, targetID)
		}
	case "ssh":
		if strings.TrimSpace(src.SSHHost) == "" {
			return nil
		}
		remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
		cfg := a.sshConfig(src, remoteAddr, remoteKind)
		return func(ctx context.Context) (time.Duration, error) {
			return relay.ProbeSSHLatency(ctx, cfg)
		}
	}
	return nil
}

func latencyRelayTarget(src core.Source) string {
	switch src.Kind {
	case core.KindHerdrTUI:
		return relayTargetID(src, "herdr-tui")
	case core.KindHerdrCore:
		return relayTargetID(src, "herdr-core")
	case core.KindHermes:
		return relayTargetID(src, "hermes")
	}
	return strings.TrimSpace(src.RelayTarget)
}

func (a *App) testSourceLatency(id core.SourceID) {
	if a.client == nil || id == "" {
		return
	}
	members := a.connectionMemberIDs(id)
	for _, member := range members {
		if a.latencyTesting[member] || a.client.LatencyMeasuring(member) {
			return
		}
	}
	if a.latencyTesting == nil {
		a.latencyTesting = map[core.SourceID]bool{}
	}
	for _, member := range members {
		a.latencyTesting[member] = true
	}
	a.refresh()
	cl := a.client
	owner := latencyOwnerOf(a.settings.Get().Sources, id)
	a.setLatencyManual(cl, owner, true)
	base := a.ctx
	if base == nil {
		base = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(base, latencyManualTimeout)
		defer cancel()
		res, err := cl.TestLatency(ctx, id)
		a.update(func() {
			a.setLatencyManual(cl, owner, false)
			if a.client != cl {
				return
			}
			for _, member := range members {
				delete(a.latencyTesting, member)
			}
			if a.latencyResult == nil {
				a.latencyResult = map[core.SourceID]sourceLatencyTest{}
			}
			for _, member := range members {
				a.latencyResult[member] = sourceLatencyTest{result: res, err: err}
			}
			a.bump()
		})
	}()
}

func (a *App) setLatencyManual(cl *client.Client, owner core.SourceID, on bool) {
	state := latencyShareState(cl, owner)
	state.mu.Lock()
	state.manual = on
	if on {
		state.has = false
	}
	state.mu.Unlock()
}

func (a *App) latencyValueText(id core.SourceID) string {
	value := S("source.latencyNone")
	if a.client != nil {
		var latest client.LatencySample
		found := false
		for _, member := range a.connectionMemberIDs(id) {
			if sample, ok := a.client.Latency(member); ok {
				if !found || sample.At.After(latest.At) {
					latest, found = sample, true
				}
			}
		}
		if found {
			if latest.Err != nil {
				value = latencyFailureText(latest.Err)
			} else {
				value = formatLatencyDuration(latest.RTT)
			}
		}
	}
	return fmt.Sprintf(S("source.latencyValue"), value)
}

func (a *App) latencyManualText(id core.SourceID) string {
	t, ok := a.latencyResult[id]
	if !ok {
		for _, member := range a.connectionMemberIDs(id) {
			if t, ok = a.latencyResult[member]; ok {
				break
			}
		}
	}
	if !ok {
		return ""
	}
	if t.err != nil {
		return fmt.Sprintf(S("source.latencyValue"), latencyFailureText(t.err))
	}
	if len(t.result.Samples) == 0 {
		return ""
	}
	return fmt.Sprintf(S("source.latencyRange"),
		formatLatencyDuration(t.result.Mean),
		formatLatencyNumber(t.result.Min),
		formatLatencyNumber(t.result.Max))
}

func latencyFailureText(err error) string {
	switch client.LatencyFailureOf(err) {
	case client.LatencyFailureTimeout:
		return S("source.latencyTimeout")
	case client.LatencyFailureNotConnected:
		return S("source.latencyNotConnected")
	default:
		return S("source.latencyUnreachable")
	}
}

func formatLatencyDuration(d time.Duration) string {
	return formatLatencyNumber(d) + " ms"
}

func formatLatencyNumber(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%d", int64(d.Round(time.Millisecond)/time.Millisecond))
}
