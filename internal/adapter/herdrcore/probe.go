package herdrcore

import (
	"context"
	"time"
)

// ProbeLatency times one terminal.list read on the core's persistent shared
// connection.
func (a *Adapter) ProbeLatency(ctx context.Context) (time.Duration, error) {
	p, err := a.rpc()
	if err != nil {
		return 0, err
	}
	start := time.Now()
	err = p.call(ctx, "terminal.list", map[string]any{"all": false}, nil)
	elapsed := time.Since(start)
	if err != nil {
		return 0, err
	}
	return elapsed, nil
}
