package hermes

import (
	"context"
	"encoding/json"
	"time"

	"github.com/vst93/roost/internal/core"
)

type usageFrame struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Used     *int64 `json:"context_tokens"`
	Size     int64  `json:"context_length"`
	Usage    struct {
		Model string `json:"model"`
		Used  *int64 `json:"context_used"`
		Size  int64  `json:"context_max"`
	} `json:"usage"`
}

func (d usageFrame) reading() *core.SessionUsage {
	if d.Model == "" {
		d.Model = d.Usage.Model
	}
	if d.Used == nil || *d.Used < 0 || d.Size <= 0 {
		d.Used, d.Size = d.Usage.Used, d.Usage.Size
	}
	usage := core.SessionUsage{Model: d.Model, Provider: d.Provider}
	if d.Used != nil && *d.Used >= 0 && d.Size > 0 {
		usage.Context = &core.ContextUsage{Used: *d.Used, Size: d.Size}
	}
	if usage.Model == "" && usage.Provider == "" && usage.Context == nil {
		return nil
	}
	return &usage
}

// ReadUsage is a best-effort snapshot. Older gateways and sessions without an
// active agent may have no reading. It must not block transcript loading.
func (a *Adapter) ReadUsage(ctx context.Context, session string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	a.mu.Lock()
	w := a.ws
	a.mu.Unlock()
	if w == nil {
		return
	}
	target := session
	w.stMu.Lock()
	for runtime, stored := range w.stored {
		if stored == session {
			target = runtime
			break
		}
	}
	w.stMu.Unlock()
	result, err := w.call(ctx, "session.stats", map[string]string{"session_id": target})
	var d usageFrame
	if err == nil && json.Unmarshal(result, &d) == nil {
		if usage := d.reading(); usage != nil {
			a.notice(core.Notice{Session: session, Usage: usage})
		}
	}
}
