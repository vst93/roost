package hermes

import (
	"context"
	"encoding/json"
	"time"

	"github.com/vst93/roost/internal/core"
)

// usageFrame is one `session.usage` frame, or a `session.stats` answer. The
// gateway publishes both views of the same counters in one payload: the TUI
// `usage` object (context used/max, latency, tokens per second) and the
// session-cumulative counters at the top level. Either may be present, which is
// why every field is read from both places.
type usageFrame struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Used     *int64 `json:"context_tokens"`
	Size     int64  `json:"context_length"`
	Usage    struct {
		Model      string   `json:"model"`
		Used       *int64   `json:"context_used"`
		Size       int64    `json:"context_max"`
		Input      int      `json:"input"`
		Output     int      `json:"output"`
		Reasoning  int      `json:"reasoning"`
		Total      int      `json:"total"`
		CacheHit   *int     `json:"cache_hit_pct"`
		AvgTPS     *float64 `json:"avg_tps"`
		AvgLatency *float64 `json:"avg_latency_s"`
	} `json:"usage"`
	// Reasoning effort as the gateway names it. `reasoning_effort` is the
	// normalised value, `reasoning_effort_wire` the provider's own string; the
	// window shows the first and keeps the second in the detail panel.
	ReasoningEffort string `json:"reasoning_effort"`
	ReasoningWire   string `json:"reasoning_effort_wire"`
	ServiceTier     string `json:"service_tier"`
	Agent           string `json:"agent"`
	// session.info also reports these, and the usage frame is where a window
	// that only listens will see them.
	ProfileName string `json:"profile_name"`
	Cwd         string `json:"cwd"`
	Yolo        *bool  `json:"yolo"`
}

func (d usageFrame) reading() *core.SessionUsage {
	if d.Model == "" {
		d.Model = d.Usage.Model
	}
	if d.Used == nil || *d.Used < 0 || d.Size <= 0 {
		d.Used, d.Size = d.Usage.Used, d.Usage.Size
	}
	usage := core.SessionUsage{
		Model:       d.Model,
		Provider:    d.Provider,
		Agent:       d.Agent,
		Cwd:         d.Cwd,
		ServiceTier: d.ServiceTier,
		Reasoning:   core.ReasoningOf(d.ReasoningEffort, d.ReasoningWire),
	}
	if d.Used != nil && *d.Used >= 0 && d.Size > 0 {
		usage.Context = &core.ContextUsage{Used: *d.Used, Size: d.Size}
	}
	if usage.Model == "" && usage.Provider == "" && usage.Context == nil &&
		usage.Reasoning.Raw == "" && usage.Agent == "" && usage.Cwd == "" && usage.ServiceTier == "" {
		return nil
	}
	return &usage
}

// infoFrame is a `session.info` answer. It is the runtime's own description of
// a session's route, and the only place Hermes reports the reasoning depth for
// a session whose next turn has not started yet.
type infoFrame struct {
	SessionID       string `json:"session_id"`
	Model           string `json:"model"`
	Provider        string `json:"provider"`
	ReasoningEffort string `json:"reasoning_effort"`
	ReasoningWire   string `json:"reasoning_effort_wire"`
	ServiceTier     string `json:"service_tier"`
	Cwd             string `json:"cwd"`
	ProfileName     string `json:"profile_name"`
	Agent           string `json:"agent"`
	Title           string `json:"title"`
}

func (d infoFrame) reading() *core.SessionUsage {
	usage := core.SessionUsage{
		Model:       d.Model,
		Provider:    d.Provider,
		Agent:       d.Agent,
		Cwd:         d.Cwd,
		ServiceTier: d.ServiceTier,
		Reasoning:   core.ReasoningOf(d.ReasoningEffort, d.ReasoningWire),
	}
	if usage.Model == "" && usage.Provider == "" && usage.Reasoning.Raw == "" &&
		usage.Agent == "" && usage.Cwd == "" && usage.ServiceTier == "" {
		return nil
	}
	return &usage
}

// ReadUsage is a best-effort snapshot. Older gateways and sessions without an
// active agent may have no reading. It must not block transcript loading.
//
// Two calls, in the runtime's own vocabulary: `session.stats` for the context
// window and counters, and `session.info` for the route (model, provider,
// reasoning depth). A gateway that does not answer `session.info` still gives
// the context reading, and one that answers only `session.info` still gives the
// model, so neither failure hides the other.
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

	var usage *core.SessionUsage
	result, err := w.call(ctx, "session.stats", map[string]string{"session_id": target})
	var stats usageFrame
	if err == nil && json.Unmarshal(result, &stats) == nil {
		usage = stats.reading()
	}
	result, err = w.call(ctx, "session.info", map[string]string{"session_id": target})
	var info infoFrame
	if err == nil && json.Unmarshal(result, &info) == nil {
		usage = mergeReading(usage, info.reading())
	}
	if usage != nil {
		a.notice(core.Notice{Session: session, Usage: usage})
	}
}

// mergeReading layers two partial readings of the same session: what `stats`
// said about the context window and what `info` said about the route. A field
// only one of them reports must not be erased by the other's silence.
func mergeReading(base, extra *core.SessionUsage) *core.SessionUsage {
	if extra == nil {
		return base
	}
	if base == nil {
		return extra
	}
	out := *base
	if out.Model == "" {
		out.Model = extra.Model
	}
	if out.Provider == "" {
		out.Provider = extra.Provider
	}
	if out.Agent == "" {
		out.Agent = extra.Agent
	}
	if out.Cwd == "" {
		out.Cwd = extra.Cwd
	}
	if out.ServiceTier == "" {
		out.ServiceTier = extra.ServiceTier
	}
	if out.Context == nil {
		out.Context = extra.Context
	}
	if out.Reasoning.Raw == "" {
		out.Reasoning = extra.Reasoning
	}
	return &out
}
