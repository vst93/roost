package herdrtui

import (
	"context"
	"time"
)

// ProbeLatency times the smallest read-only RPC herdr exposes on the existing
// pool: pane.list, or agent.list on an older runtime.
func (a *Adapter) ProbeLatency(ctx context.Context) (time.Duration, error) {
	p, err := a.rpc()
	if err != nil {
		return 0, err
	}
	start := time.Now()
	err = p.call(ctx, "pane.list", struct{}{}, nil)
	if methodUnavailable(err) {
		err = p.call(ctx, "agent.list", struct{}{}, nil)
	}
	elapsed := time.Since(start)
	if err != nil {
		return 0, err
	}
	return elapsed, nil
}
