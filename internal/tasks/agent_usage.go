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
		u := usageFromMetadataKind(kind, history.ReadMetadata(kind, path))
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
// counted once. Each response's cost comes from the agent's own report when it
// gave one, otherwise from its configured model catalog.
func sessionUsageFromEvents(kind history.Kind, events []core.Event, meta history.Metadata) *TokenUsage {
	u := history.UsageFromEvents(kind, events, meta)
	if !u.HasUsage() {
		return nil
	}
	out := TokenUsage{}.fromCore(u)
	return &out
}

func usageFromMetadataKind(kind history.Kind, meta history.Metadata) *TokenUsage {
	u := history.UsageFromMetadata(kind, meta)
	if !u.HasUsage() {
		return nil
	}
	out := TokenUsage{}.fromCore(u)
	return &out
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
