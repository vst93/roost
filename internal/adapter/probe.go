package adapter

import (
	"context"
	"time"
)

// LatencyProber measures one round trip on an adapter's existing transport.
// It is optional because a read-only history source has no live connection to
// ping; callers treat its absence as "not connected" rather than a fake value.
type LatencyProber interface {
	ProbeLatency(ctx context.Context) (time.Duration, error)
}
