package acp

import (
	"context"
	"time"
)

// ProbeLatency times one session/list call on the already-connected ACP peer.
// It does not reconnect when the connection is offline.
func (a *Adapter) ProbeLatency(ctx context.Context) (time.Duration, error) {
	c, err := a.current()
	if err != nil {
		return 0, err
	}
	start := time.Now()
	err = c.wire.call(ctx, "session/list", map[string]string{}, nil)
	elapsed := time.Since(start)
	if err != nil {
		return 0, err
	}
	return elapsed, nil
}
