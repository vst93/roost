package tasks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// tokenHistoryAdapters keeps one cached transcript reader per agent kind so a
// task detail poll can re-read a growing session file incrementally instead of
// reparsing it from the start every few seconds.
var (
	tokenHistoryMu       sync.Mutex
	tokenHistoryAdapters = map[history.Kind]*history.Adapter{}
)

func tokenHistoryAdapter(kind history.Kind) *history.Adapter {
	tokenHistoryMu.Lock()
	defer tokenHistoryMu.Unlock()
	if a := tokenHistoryAdapters[kind]; a != nil {
		return a
	}
	a := history.New(history.Config{Kind: kind})
	tokenHistoryAdapters[kind] = a
	return a
}

// taskTokenUsage sums the cumulative token accounting of every distinct agent
// session a task's runs used. A conversation continued across several runs is
// one session file and is counted once at its current total, so token counts
// do not multiply when a task is followed up or retried in the same pane.
func taskTokenUsage(ctx context.Context, runs []Run) *core.TokenUsage {
	seen := map[string]bool{}
	stored := map[string]core.TokenUsage{}
	var order []string
	var total core.TokenUsage
	counted, priced, complete := 0, 0, 0
	add := func(usage core.TokenUsage) {
		if !usage.HasUsage() {
			return
		}
		total.Input += usage.Input
		total.Output += usage.Output
		total.CacheRead += usage.CacheRead
		total.CacheWrite += usage.CacheWrite
		total.Reasoning += usage.Reasoning
		total.CostUSD += usage.CostUSD
		if usage.CostEstimated {
			total.CostEstimated = true
		}
		if usage.Total() > 0 || usage.Reasoning > 0 {
			counted++
			if usage.CostKnown {
				priced++
				if usage.CostComplete {
					complete++
				}
			}
		}
	}
	snapshotKey := func(run Run) string {
		if run.Session.Agent+run.Session.Session == "" {
			return "run\x00" + run.ID
		}
		return "run\x00" + run.Session.Agent + "\x00" + run.Session.Session
	}
	for _, run := range runs {
		if ctx.Err() != nil {
			break
		}
		if kind, ok := history.AgentKind(run.Session.Agent); ok {
			if path := tokenSessionPath(run, kind); path != "" && !seen[path] {
				seen[path] = true
				seen[snapshotKey(run)] = true
				usage := tokenSessionUsage(ctx, kind, run.Session.Agent, path)
				if run.Usage != nil && (run.Usage.CostKnown || run.Usage.CostUSD > 0) && !usage.CostKnown {
					usage.CostUSD = run.Usage.CostUSD
					usage.CostEstimated = run.Usage.CostEstimated
					usage.CostKnown = true
					usage.CostComplete = run.Usage.CostComplete
				}
				if !usage.HasUsage() && run.Usage != nil {
					usage = run.Usage.coreUsage()
				}
				add(usage)
				continue
			}
		}
		// ACP and Hermes 没有本地转录文件；存下的 run 快照是该 Agent 报告
		// 的用量与花费的唯一来源。同一会话复用只保留最新快照。
		if run.Usage != nil {
			key := snapshotKey(run)
			if _, ok := stored[key]; !ok {
				order = append(order, key)
			}
			stored[key] = run.Usage.coreUsage()
		}
	}
	for _, key := range order {
		add(stored[key])
	}
	if counted > 0 && priced > 0 {
		total.CostKnown = true
		total.CostComplete = complete == counted
	}
	if !total.HasUsage() {
		return nil
	}
	return &total
}

// tokenSessionPath resolves the transcript file a run points at: a direct path
// when the runtime reported one, otherwise the agent's own session id resolved
// inside its store using the run's workspace as the directory hint.
func tokenSessionPath(run Run, kind history.Kind) string {
	raw := strings.TrimSpace(run.Session.Session)
	if raw == "" {
		return ""
	}
	if st, err := os.Stat(raw); err == nil && st.Mode().IsRegular() {
		return filepath.Clean(raw)
	}
	if filepath.IsAbs(raw) {
		// A path that is gone cannot be resolved as an id: the agent's store
		// would join the path under a root and never find it anyway.
		return ""
	}
	ref := &core.SessionRef{Agent: run.Session.Agent, Value: raw}
	return history.ResolveSessionFile(kind, ref, run.Workspace.Path)
}

// tokenSessionUsage reads one transcript's whole-session accounting. Codex
// records cumulative counters in its token_count events, which its transcript
// mapper does not turn into per-message events, so its metadata total is the
// source. The other formats record per-response usage, which is summed over the
// transcript; the metadata total is a fallback.
func tokenSessionUsage(ctx context.Context, kind history.Kind, agent, path string) core.TokenUsage {
	meta := history.ReadMetadata(kind, path)
	if kind == history.Codex && meta.TokenUsage != nil {
		return history.UsageFromMetadata(kind, meta)
	}
	if events, err := tokenHistoryAdapter(kind).Transcript(ctx, path, 0); err == nil {
		if usage := history.UsageFromEvents(kind, events, meta); usage.HasUsage() {
			return usage
		}
	}
	if meta.TokenUsage != nil {
		return history.UsageFromMetadata(kind, meta)
	}
	return core.TokenUsage{}
}
