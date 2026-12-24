package app

import (
	"context"
	"fmt"
	"strings"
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

// addSource is the single place the window connects a source, so relay and SSH
// transports also get their latency probes registered in the client layer.
func (a *App) addSource(cl *client.Client, src core.Source) {
	cl.Add(a.ctx, src, a.build)
	if probe := a.latencyProbe(src); probe != nil {
		cl.SetLatencyProbe(src.ID, probe)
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
	if a.latencyTesting[id] || a.client.LatencyMeasuring(id) {
		return
	}
	if a.latencyTesting == nil {
		a.latencyTesting = map[core.SourceID]bool{}
	}
	a.latencyTesting[id] = true
	a.refresh()
	cl := a.client
	base := a.ctx
	if base == nil {
		base = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(base, latencyManualTimeout)
		defer cancel()
		res, err := cl.TestLatency(ctx, id)
		a.update(func() {
			if a.client != cl {
				return
			}
			delete(a.latencyTesting, id)
			if a.latencyResult == nil {
				a.latencyResult = map[core.SourceID]sourceLatencyTest{}
			}
			a.latencyResult[id] = sourceLatencyTest{result: res, err: err}
			a.bump()
		})
	}()
}

func (a *App) latencyValueText(id core.SourceID) string {
	value := S("source.latencyNone")
	if a.client != nil {
		if sample, ok := a.client.Latency(id); ok {
			if sample.Err != nil {
				value = latencyFailureText(sample.Err)
			} else {
				value = formatLatencyDuration(sample.RTT)
			}
		}
	}
	return fmt.Sprintf(S("source.latencyValue"), value)
}

func (a *App) latencyManualText(id core.SourceID) string {
	t, ok := a.latencyResult[id]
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
