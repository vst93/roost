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
	// Session-cumulative token counters. The gateway publishes them at the
	// top level and repeats the status-bar projection in `usage`.
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	PromptTokens     int64    `json:"prompt_tokens"`
	CompletionTokens int64    `json:"completion_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	ReasoningTokens  int64    `json:"reasoning_tokens"`
	EstimatedCostUSD float64  `json:"estimated_cost_usd"`
	ActualCostUSD    *float64 `json:"actual_cost_usd"`
	Usage            struct {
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
	if d.Size > 0 {
		used := int64(-1)
		if d.Used != nil && *d.Used >= 0 {
			used = *d.Used
		}
		usage.Context = &core.ContextUsage{Used: used, Size: d.Size}
	}
	usage.TokenUsage = d.tokenUsage()
	if usage.Model == "" && usage.Provider == "" && usage.Context == nil && usage.TokenUsage == nil &&
		usage.Reasoning.Raw == "" && usage.Agent == "" && usage.Cwd == "" && usage.ServiceTier == "" {
		return nil
	}
	return &usage
}

// tokenUsage reads the session's cumulative counters. The top-level integers
// are the full breakdown; an older ticker that carries only the nested
// status-bar projection still describes input, output and reasoning.
func (d usageFrame) tokenUsage() *core.TokenUsage {
	if d.InputTokens > 0 || d.OutputTokens > 0 || d.PromptTokens > 0 || d.CompletionTokens > 0 ||
		d.CacheReadTokens > 0 || d.CacheWriteTokens > 0 || d.ReasoningTokens > 0 || d.TotalTokens > 0 {
		input, output := d.InputTokens, d.OutputTokens
		if input == 0 && d.PromptTokens > 0 {
			// prompt_tokens includes cache reads and writes; subtract them back
			// out so the buckets stay disjoint.
			input = max(0, d.PromptTokens-d.CacheReadTokens-d.CacheWriteTokens)
		}
		if output == 0 && d.CompletionTokens > 0 {
			output = d.CompletionTokens
		}
		u := core.TokenUsage{
			Input: input, Output: output, CacheRead: d.CacheReadTokens,
			CacheWrite: d.CacheWriteTokens, Reasoning: d.ReasoningTokens,
		}
		if d.ActualCostUSD != nil && *d.ActualCostUSD > 0 {
			u.CostUSD, u.CostKnown, u.CostComplete = *d.ActualCostUSD, true, true
		} else if d.EstimatedCostUSD > 0 {
			u.CostUSD, u.CostEstimated, u.CostKnown, u.CostComplete = d.EstimatedCostUSD, true, true, true
		}
		if !u.Empty() || u.Reasoning > 0 || u.CostKnown {
			return &u
		}
	}
	if d.Usage.Input > 0 || d.Usage.Output > 0 || d.Usage.Reasoning > 0 || d.EstimatedCostUSD > 0 || (d.ActualCostUSD != nil && *d.ActualCostUSD > 0) {
		u := core.TokenUsage{
			Input: int64(d.Usage.Input), Output: int64(d.Usage.Output), Reasoning: int64(d.Usage.Reasoning),
		}
		if d.ActualCostUSD != nil && *d.ActualCostUSD > 0 {
			u.CostUSD, u.CostKnown, u.CostComplete = *d.ActualCostUSD, true, true
		} else if d.EstimatedCostUSD > 0 {
			u.CostUSD, u.CostEstimated, u.CostKnown, u.CostComplete = d.EstimatedCostUSD, true, true, true
		}
		if !u.Empty() || u.Reasoning > 0 || u.CostKnown {
			return &u
		}
	}
	return nil
}

// infoUsage is the nested `usage` object `session.info` carries: the same
// status-bar reading as `session.usage`, which keeps the context window even
// when it is reported beside the route rather than in a stats call.
type infoUsage struct {
	Model         string `json:"model"`
	ContextUsed   *int64 `json:"context_used"`
	ContextMax    int64  `json:"context_max"`
	ContextTokens *int64 `json:"context_tokens"`
	ContextLength int64  `json:"context_length"`
}

func (u infoUsage) context() *core.ContextUsage {
	used, size := u.ContextUsed, u.ContextMax
	if used == nil || *used < 0 || size <= 0 {
		used, size = u.ContextTokens, u.ContextLength
	}
	if size <= 0 {
		return nil
	}
	if used != nil && *used >= 0 {
		return &core.ContextUsage{Used: *used, Size: size}
	}
	return &core.ContextUsage{Used: -1, Size: size}
}

// infoFrame is a `session.info` answer. It is the runtime's own description of
// a session's route, and the only place Hermes reports the reasoning depth for
// a session whose next turn has not started yet.
type infoFrame struct {
	SessionID       string    `json:"session_id"`
	Model           string    `json:"model"`
	Provider        string    `json:"provider"`
	ReasoningEffort string    `json:"reasoning_effort"`
	ReasoningWire   string    `json:"reasoning_effort_wire"`
	ServiceTier     string    `json:"service_tier"`
	Cwd             string    `json:"cwd"`
	ProfileName     string    `json:"profile_name"`
	Agent           string    `json:"agent"`
	Title           string    `json:"title"`
	ContextLength   int64     `json:"context_length"`
	ContextTokens   *int64    `json:"context_tokens"`
	Usage           infoUsage `json:"usage"`
}

func (d infoFrame) reading() *core.SessionUsage {
	model := firstNonEmpty(d.Model, d.Usage.Model)
	var context *core.ContextUsage
	if nested := d.Usage.context(); nested != nil {
		context = nested
	} else if d.ContextLength > 0 {
		used := int64(-1)
		if d.ContextTokens != nil && *d.ContextTokens >= 0 {
			used = *d.ContextTokens
		}
		context = &core.ContextUsage{Used: used, Size: d.ContextLength}
	}
	usage := core.SessionUsage{
		Model:       model,
		Provider:    d.Provider,
		Agent:       d.Agent,
		Cwd:         d.Cwd,
		ServiceTier: d.ServiceTier,
		Context:     context,
		Reasoning:   core.ReasoningOf(d.ReasoningEffort, d.ReasoningWire),
	}
	if usage.Model == "" && usage.Provider == "" && usage.Reasoning.Raw == "" &&
		usage.Agent == "" && usage.Cwd == "" && usage.ServiceTier == "" && usage.Context == nil {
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
	a.readUsage(ctx, session, false)
}

// readUsage reads the session's stats and route. A fresh reading is reused for
// a short window (a gateway `session.usage` push refreshes that stamp), so
// switching back to a session does not issue two RPCs every time. Mutating
// commands pass force=true so the route they just changed is read again.
func (a *Adapter) readUsage(ctx context.Context, session string, force bool) {
	a.mu.Lock()
	w := a.ws
	a.mu.Unlock()
	if w == nil {
		// Opening a conversation over SSH or a relay while the watch socket is
		// down still asks the gateway for its stats: dial it on demand, as
		// Send and Commands do.
		var err error
		w, err = a.conn(ctx)
		if err != nil {
			return
		}
	}
	a.usageMu.Lock()
	if !force && time.Since(a.usageAt[session]) < usageCacheTTL {
		a.usageMu.Unlock()
		return
	}
	a.usageMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	target := session
	w.stMu.Lock()
	for runtime, stored := range w.stored {
		if stored == session {
			target = runtime
			break
		}
	}
	w.stMu.Unlock()

	read := func(id string) (*core.SessionUsage, error) {
		var usage *core.SessionUsage
		var firstErr error
		result, err := w.call(ctx, "session.stats", map[string]string{"session_id": id})
		var stats usageFrame
		if err != nil {
			firstErr = err
		} else if json.Unmarshal(result, &stats) == nil {
			usage = stats.reading()
		}
		result, err = w.call(ctx, "session.info", map[string]string{"session_id": id})
		var info infoFrame
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else if json.Unmarshal(result, &info) == nil {
			usage = mergeReading(usage, info.reading())
		}
		return usage, firstErr
	}
	usage, readErr := read(target)
	if needsResume(readErr) || (usage == nil && target == session) {
		// The runtime id is stale (the gateway reaped the session) or a stored
		// session the gateway has not resumed on this connection has no runtime
		// id yet: session.stats/session.info answer 4007 for a stored id. Resume
		// it once (as Send and Commands do) so opening a conversation over SSH
		// or a relay reads its context too.
		w.forgetStored(session)
		if rt, err := a.resumeSession(ctx, w, session); err == nil && rt != "" {
			target = rt
			if u, _ := read(target); u != nil {
				usage = u
			}
		}
	}
	if usage == nil {
		// Older gateways describe the route and context through session.resume's
		// snapshot rather than session.info.
		if snap := w.snapshotFor(target); snap != nil {
			usage = snap
		}
	}
	if usage != nil {
		a.usageMu.Lock()
		if a.usageAt == nil {
			a.usageAt = map[string]time.Time{}
		}
		a.usageAt[session] = time.Now()
		a.usageMu.Unlock()
		a.notice(core.Notice{Session: session, Usage: usage})
	}
}

// markUsage records that the gateway pushed a usage reading, so an open or
// switch right after does not re-read the same numbers.
func (a *Adapter) markUsage(session string) {
	a.usageMu.Lock()
	if a.usageAt == nil {
		a.usageAt = map[string]time.Time{}
	}
	a.usageAt[session] = time.Now()
	a.usageMu.Unlock()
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
	if out.TokenUsage == nil {
		out.TokenUsage = extra.TokenUsage
	} else if extra.TokenUsage != nil && extra.TokenUsage.CostKnown && !out.TokenUsage.CostKnown {
		out.TokenUsage.CostUSD = extra.TokenUsage.CostUSD
		out.TokenUsage.CostEstimated = extra.TokenUsage.CostEstimated
		out.TokenUsage.CostKnown = true
		out.TokenUsage.CostComplete = extra.TokenUsage.CostComplete
	}
	if out.Reasoning.Raw == "" {
		out.Reasoning = extra.Reasoning
	}
	return &out
}
