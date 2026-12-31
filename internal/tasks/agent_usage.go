package tasks

import (
	"context"
	"strings"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// agentSessionUsage reads an agent session transcript and returns its
// cumulative token accounting and estimated cost. ok is false when the path
// is missing, not a session file, or the agent kind has no transcript reader.
func agentSessionUsage(ctx context.Context, path, agent string) (*TokenUsage, bool) {
	path = strings.TrimSpace(path)
	if path == "" || !agentSessionFile(path) {
		return nil, false
	}
	kind, ok := history.AgentKind(agent)
	if !ok {
		return nil, false
	}
	if kind == history.Codex {
		// Codex stores its cumulative counters in token_count metadata; the
		// transcript mapper does not attach per-turn usage to events.
		u := usageFromMetadata(history.ReadMetadata(kind, path))
		return u, u != nil
	}
	events, err := history.New(history.Config{Kind: kind}).Transcript(ctx, path, 0)
	if err != nil {
		return nil, false
	}
	return sessionUsageFromEvents(kind, events, history.ReadMetadata(kind, path)), true
}

// sessionUsageFromEvents sums the per-response accounting a Pi, Claude or DSH
// transcript carries. Events that describe blocks of the same response are
// counted once.
func sessionUsageFromEvents(kind history.Kind, events []core.Event, meta history.Metadata) *TokenUsage {
	var total core.TokenUsage
	cost := 0.0
	seen := map[string]bool{}
	type priceKey struct{ model, provider string }
	prices := map[priceKey]struct {
		price history.ModelPrice
		ok    bool
	}{}
	priceFor := func(model, provider string) (history.ModelPrice, bool) {
		key := priceKey{model, provider}
		if cached, ok := prices[key]; ok {
			return cached.price, cached.ok
		}
		price, ok := history.PiModelPrice(model, provider)
		prices[key] = struct {
			price history.ModelPrice
			ok    bool
		}{price, ok}
		return price, ok
	}
	for _, ev := range events {
		if ev.Streaming || ev.Tokens == nil {
			continue
		}
		u := ev.Tokens.Usage()
		if u.Empty() {
			continue
		}
		key := ev.ID
		if kind == history.Claude && key != "" {
			// Claude maps each content block to its own event id (lN-i) and
			// repeats the parent message's usage on every block.
			if i := strings.IndexByte(key, '-'); i > 0 {
				key = key[:i]
			}
		}
		if key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		model, provider := ev.Model, ev.Provider
		if model == "" {
			model = meta.Model
		}
		if provider == "" {
			provider = meta.Provider
		}
		if price, ok := priceFor(model, provider); ok {
			cost += price.Cost(u, u.Input+u.CacheRead+u.CacheWrite)
		}
		total.Input += u.Input
		total.Output += u.Output
		total.CacheRead += u.CacheRead
		total.CacheWrite += u.CacheWrite
		total.Reasoning += u.Reasoning
	}
	if total.Empty() {
		if meta.TokenUsage != nil && meta.TokenUsage.Total() > 0 {
			return usageFromMetadata(meta)
		}
		if cost <= 0 {
			return nil
		}
	}
	return &TokenUsage{
		Input: total.Input, Output: total.Output,
		CacheRead: total.CacheRead, CacheWrite: total.CacheWrite,
		Reasoning: total.Reasoning, CostUSD: cost,
	}
}

func usageFromMetadata(meta history.Metadata) *TokenUsage {
	if meta.TokenUsage == nil || meta.TokenUsage.Total() <= 0 {
		return nil
	}
	u := *meta.TokenUsage
	cost := 0.0
	if price, ok := history.PiModelPrice(meta.Model, meta.Provider); ok {
		cost = price.Cost(u, u.Input+u.CacheRead+u.CacheWrite)
	}
	return &TokenUsage{
		Input: u.Input, Output: u.Output,
		CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
		Reasoning: u.Reasoning, CostUSD: cost,
	}
}

// captureRunUsage refreshes a run's cumulative token snapshot from its agent
// session file. It is best effort: a missing session leaves the existing
// snapshot untouched.
func (m *Module) captureRunUsage(ctx context.Context, run *Run) {
	if m == nil || run == nil {
		return
	}
	if u, ok := agentSessionUsage(ctx, run.Session.Session, run.Session.Agent); ok && u != nil {
		run.Usage = u
	}
}

// storedTaskTokenUsage combines the stored snapshots of a task's runs into
// one total. A run stores the cumulative counters of its session, so runs
// sharing a session contribute only the newest snapshot; runs in different
// sessions add up.
func storedTaskTokenUsage(runs []Run) *TokenUsage {
	latest := map[string]TokenUsage{}
	order := []string{}
	for _, r := range runs {
		if r.Usage == nil || r.Usage.empty() {
			continue
		}
		key := r.Session.Agent + "\x00" + r.Session.Session
		if strings.TrimSpace(r.Session.Session) == "" {
			key = "run\x00" + r.ID
		}
		if _, ok := latest[key]; !ok {
			order = append(order, key)
		}
		latest[key] = *r.Usage
	}
	var total TokenUsage
	for _, key := range order {
		total.add(latest[key])
	}
	if total.empty() {
		return nil
	}
	return &total
}
