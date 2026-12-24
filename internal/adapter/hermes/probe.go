package hermes

import (
	"context"
	"time"
)

// ProbeLatency times one GET /api/health over the adapter's existing HTTP
// client, so a direct or local source reuses its pooled connection.
func (a *Adapter) ProbeLatency(ctx context.Context) (time.Duration, error) {
	var h Health
	start := time.Now()
	if err := a.get(ctx, "/api/health", nil, &h); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}
