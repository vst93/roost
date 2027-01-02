package history

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/core"
)

// Metadata is what a session file says about the conversation's route and
// occupancy: the model it last ran on, the thinking depth it recorded, the
// context its last request filled, and that response's token counts.
//
// It is read from the file the agent itself writes, so it works for a saved
// history row and for a live pane whose runtime names the same file. Every
// agent records these facts in its own way; the shapes below follow what Codex
// rollouts, Claude Code transcripts and Pi sessions actually write.
type Metadata struct {
	Model     string
	Provider  string
	Reasoning core.Reasoning
	Context   *core.ContextUsage
	Tokens    *core.Tokens
	// TokenUsage is the session's cumulative counters when the file stores
	// them (Codex's total_token_usage), nil for a per-response-only format.
	TokenUsage *core.TokenUsage
}

// usageTokens builds a turn's token record from disjoint provider buckets. In
// stays the total prompt side (raw input + cache) so the transcript's existing
// compact display keeps meaning; the bucket fields feed session totals. Any
// cost the agent reported on the turn is carried along.
func usageTokens(rawInput, cacheRead, cacheWrite, output, reasoning int64, cost ...usageCost) *core.Tokens {
	if rawInput <= 0 && cacheRead <= 0 && cacheWrite <= 0 && output <= 0 {
		return nil
	}
	if reasoning > output {
		reasoning = output
	}
	t := &core.Tokens{
		In: int(rawInput + cacheRead + cacheWrite), Out: int(output),
		CacheRead: int(cacheRead), CacheWrite: int(cacheWrite), Reasoning: int(reasoning),
	}
	if len(cost) > 0 && cost[0].USD > 0 {
		t.CostUSD = cost[0].USD
		t.CostEstimated = cost[0].Estimated
	}
	return t
}

// usageReasoning reads whichever nested reasoning counter a provider writes.
func usageReasoning(usage map[string]any) int64 {
	if usage == nil {
		return 0
	}
	for _, key := range []string{"reasoning_tokens", "reasoningTokens", "reasoning", "thinking_tokens"} {
		if n := jsonCount(usage[key]); n > 0 {
			return n
		}
	}
	for _, key := range []string{"output_tokens_details", "completion_tokens_details", "output_tokens_details"} {
		if details, _ := usage[key].(map[string]any); details != nil {
			for _, inner := range []string{"reasoning_tokens", "thinking_tokens"} {
				if n := jsonCount(details[inner]); n > 0 {
					return n
				}
			}
		}
	}
	return 0
}

// Metadata reads the tail of a session file for its route and occupancy. A
// missing or unreadable file answers the zero value rather than an error: the
// caller still has a session, it just has no reading yet.
func ReadMetadata(kind Kind, path string) Metadata {
	if path == "" {
		return Metadata{}
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return Metadata{}
	}
	metaCacheMu.Lock()
	if cached, ok := metaCache[path]; ok && cached.size == st.Size() && cached.mod.Equal(st.ModTime()) && cached.kind == kind {
		metaCacheMu.Unlock()
		return cached.meta
	}
	metaCacheMu.Unlock()
	meta := scanMetadata(kind, path)
	metaCacheMu.Lock()
	if len(metaCache) >= 512 {
		// A bounded cache: drop entries no longer on disk first, then any one.
		for p := range metaCache {
			if _, err := os.Stat(p); err != nil {
				delete(metaCache, p)
			}
		}
		if len(metaCache) >= 512 {
			for p := range metaCache {
				delete(metaCache, p)
				break
			}
		}
	}
	metaCache[path] = metaCacheEntry{size: st.Size(), mod: st.ModTime(), kind: kind, meta: meta}
	metaCacheMu.Unlock()
	return meta
}

type metaCacheEntry struct {
	size int64
	mod  time.Time
	kind Kind
	meta Metadata
}

var (
	metaCacheMu sync.Mutex
	metaCache   = map[string]metaCacheEntry{}
)

func scanMetadata(kind Kind, path string) Metadata {
	f, err := openTranscript(path)
	if err != nil {
		return Metadata{}
	}
	defer f.Close()
	// Only the tail matters: the latest response is what describes the current
	// occupancy, and a long session is large. A compressed archive cannot be
	// seeked, so it is read through from the start.
	const tail = 512 << 10
	var r io.Reader = f
	if !isCompressedTranscript(path) {
		if st, err := f.(*os.File).Stat(); err == nil && st.Size() > tail {
			if _, err := f.(*os.File).Seek(st.Size()-tail, io.SeekStart); err != nil {
				return Metadata{}
			}
		}
		r = io.LimitReader(f, tail)
	}
	return scanMetadataReader(kind, r)
}

// ReadMetadataTail parses metadata from the last bytes of a session file. It
// lets a remote pane read its route and context from a tail fetched over SSH
// or a relay without copying the whole transcript locally.
func ReadMetadataTail(kind Kind, data []byte) Metadata {
	return scanMetadataReader(kind, bytes.NewReader(data))
}

func scanMetadataReader(kind Kind, r io.Reader) Metadata {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	if d := driverFor(kind); d != nil && d.metadata != nil {
		return d.metadata(sc)
	}
	return Metadata{}
}

type codexUsageNumbers struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
	CostUSD               any   `json:"cost_usd"`
	Cost                  any   `json:"cost"`
}

// tokenUsage converts Codex's cumulative counters. Its input_tokens includes
// cached tokens, so the cache buckets are subtracted back out of Input.
func (n codexUsageNumbers) tokenUsage() *core.TokenUsage {
	if n.InputTokens <= 0 && n.CachedInputTokens <= 0 && n.CacheWriteInputTokens <= 0 && n.OutputTokens <= 0 {
		return nil
	}
	input := max(int64(0), n.InputTokens-n.CachedInputTokens-n.CacheWriteInputTokens)
	output := n.OutputTokens
	reasoning := min(n.ReasoningOutputTokens, output)
	u := core.TokenUsage{
		Input: input, Output: output, CacheRead: n.CachedInputTokens,
		CacheWrite: n.CacheWriteInputTokens, Reasoning: reasoning,
	}
	if c := usageReportedCost(map[string]any{"cost_usd": n.CostUSD, "cost": n.Cost}); c.USD > 0 {
		u.CostUSD, u.CostKnown, u.CostComplete, u.CostEstimated = c.USD, true, true, c.Estimated
	}
	if u.Empty() && !u.CostKnown {
		return nil
	}
	return &u
}

func scanCodexMetadata(sc *bufio.Scanner) Metadata {
	var meta Metadata
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"turn_context"`)) && !bytes.Contains(line, []byte(`"token_count"`)) &&
			!bytes.Contains(line, []byte(`"session_meta"`)) {
			continue
		}
		var row struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(line, &row) != nil || len(row.Payload) == 0 {
			continue
		}
		switch row.Type {
		case "session_meta":
			var p struct {
				ModelProvider string `json:"model_provider"`
				Model         string `json:"model"`
			}
			if json.Unmarshal(row.Payload, &p) != nil {
				continue
			}
			if p.ModelProvider != "" {
				meta.Provider = p.ModelProvider
			}
			if p.Model != "" {
				meta.Model = p.Model
			}
		case "turn_context":
			var p struct {
				Model           string          `json:"model"`
				Effort          json.RawMessage `json:"effort"`
				ReasoningEffort json.RawMessage `json:"reasoning_effort"`
				Collaboration   struct {
					Settings struct {
						Model           string          `json:"model"`
						ReasoningEffort json.RawMessage `json:"reasoning_effort"`
					} `json:"settings"`
				} `json:"collaboration_mode"`
			}
			if json.Unmarshal(row.Payload, &p) != nil {
				continue
			}
			model := firstNonEmptyString(p.Model, p.Collaboration.Settings.Model)
			if model != "" {
				meta.Model = model
			}
			// A new complete context without effort must not retain an older
			// value; the presence of a key is what decides.
			hasEffort := false
			for _, raw := range []json.RawMessage{p.Effort, p.ReasoningEffort, p.Collaboration.Settings.ReasoningEffort} {
				if len(raw) == 0 {
					continue
				}
				meta.Reasoning = reasoningFromJSON(raw)
				hasEffort = true
				break
			}
			if !hasEffort && model != "" {
				meta.Reasoning = core.Reasoning{}
			}
		case "event_msg":
			var p struct {
				Type               string `json:"type"`
				Model              string `json:"model"`
				ModelContextWindow int64  `json:"model_context_window"`
				CostUSD            any    `json:"cost_usd"`
				Cost               any    `json:"cost"`
				Info               *struct {
					LastTokenUsage     *codexUsageNumbers `json:"last_token_usage"`
					TotalTokenUsage    *codexUsageNumbers `json:"total_token_usage"`
					ModelContextWindow int64              `json:"model_context_window"`
				} `json:"info"`
			}
			if json.Unmarshal(row.Payload, &p) != nil || p.Type != "token_count" || p.Info == nil {
				// Rate-limit updates legitimately emit token_count with null info.
				continue
			}
			if p.Model != "" {
				meta.Model = p.Model
			}
			if total := p.Info.TotalTokenUsage; total != nil {
				meta.TokenUsage = total.tokenUsage()
				outerCost := usageReportedCost(map[string]any{"cost_usd": p.CostUSD, "cost": p.Cost})
				if meta.TokenUsage == nil && outerCost.USD > 0 {
					meta.TokenUsage = &core.TokenUsage{}
				}
				if meta.TokenUsage != nil && meta.TokenUsage.CostUSD <= 0 && outerCost.USD > 0 {
					meta.TokenUsage.CostUSD, meta.TokenUsage.CostKnown, meta.TokenUsage.CostComplete, meta.TokenUsage.CostEstimated = outerCost.USD, true, true, outerCost.Estimated
				}
			}
			last := p.Info.LastTokenUsage
			if last == nil {
				continue
			}
			used := last.TotalTokens
			if used == 0 {
				used = last.InputTokens + last.OutputTokens
			}
			window := p.Info.ModelContextWindow
			if window <= 0 {
				window = p.ModelContextWindow
			}
			if window > 0 {
				if used > 0 {
					meta.Context = &core.ContextUsage{Used: used, Size: window}
				} else if meta.Context == nil || meta.Context.Size != window {
					meta.Context = &core.ContextUsage{Used: -1, Size: window}
				}
			}
			meta.Tokens = usageTokens(
				max(int64(0), last.InputTokens-last.CachedInputTokens-last.CacheWriteInputTokens),
				last.CachedInputTokens, last.CacheWriteInputTokens, last.OutputTokens, last.ReasoningOutputTokens,
			)
		}
	}
	return meta
}

// Claude Code's standard window, and the long one it runs a model in once a
// request passed the standard window (a compaction shrinks the use, not the
// window, so the long window stays for the session).
const (
	claudeStandardWindow = 200_000
	claudeLongWindow     = 1_000_000
)

// ClaudeContextWindow is the standard window for a Claude model before a
// session has filled it, used to show the ring on a brand-new conversation.
func ClaudeContextWindow(model string) int64 {
	return claudeContextWindow(model, 0, false)
}

func claudeContextWindow(model string, used int64, wasLong bool) int64 {
	m := strings.ToLower(strings.TrimSpace(model))
	if !strings.HasPrefix(m, "claude") {
		return 0
	}
	if strings.Contains(m, "[1m]") || wasLong || used > claudeStandardWindow {
		return claudeLongWindow
	}
	return claudeStandardWindow
}

func scanClaudeMetadata(sc *bufio.Scanner) Metadata {
	var meta Metadata
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"assistant"`)) {
			continue
		}
		var row struct {
			Type        string          `json:"type"`
			Effort      json.RawMessage `json:"effort"`
			IsSidechain bool            `json:"isSidechain"`
			CostUSD     float64         `json:"costUSD"`
			Cost        float64         `json:"cost"`
			Message     struct {
				Role  string         `json:"role"`
				Model string         `json:"model"`
				Cost  float64        `json:"cost_usd"`
				Usage map[string]any `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "assistant" || row.IsSidechain {
			continue
		}
		// A subagent's request fills its own context, not this conversation's.
		if row.Message.Model != "" && row.Message.Model != "<synthetic>" {
			meta.Model = row.Message.Model
		}
		if len(row.Effort) > 0 {
			meta.Reasoning = reasoningFromJSON(row.Effort)
		}
		usage := row.Message.Usage
		if sample := claudeIterationUsage(usage); sample != nil {
			usage = sample
		}
		if usage == nil {
			continue
		}
		in := jsonCount(usage["input_tokens"])
		cacheCreate := jsonCount(usage["cache_creation_input_tokens"])
		cacheRead := jsonCount(usage["cache_read_input_tokens"])
		out := jsonCount(usage["output_tokens"])
		// Synthetic responses report zero usage and cannot size the context.
		used := in + cacheCreate + cacheRead
		if used <= 0 {
			continue
		}
		wasLong := meta.Context != nil && meta.Context.Size == claudeLongWindow
		if window := claudeContextWindow(meta.Model, used, wasLong); window > 0 {
			if used > 0 {
				meta.Context = &core.ContextUsage{Used: used, Size: window}
			} else if meta.Context == nil || meta.Context.Size != window {
				meta.Context = &core.ContextUsage{Used: -1, Size: window}
			}
		}
		cost := row.CostUSD
		if cost <= 0 {
			cost = row.Cost
		}
		if cost <= 0 {
			cost = row.Message.Cost
		}
		reported := usageCost{USD: cost}
		if cost <= 0 {
			reported = usageReportedCost(usage)
		}
		meta.Tokens = usageTokens(in, cacheRead, cacheCreate, out, usageReasoning(usage), reported)
	}
	return meta
}

// claudeIterationUsage picks the main message's usage when a response carries
// per-iteration samples (an advisor call can repeat the context total).
func claudeIterationUsage(usage map[string]any) map[string]any {
	iterations, _ := usage["iterations"].([]any)
	var picked map[string]any
	for _, item := range iterations {
		m, _ := item.(map[string]any)
		if m == nil || m["type"] != "message" {
			continue
		}
		// An iteration carries its own counters when present; the main message's
		// usage is the fallback.
		if _, ok := m["input_tokens"]; ok {
			picked = m
		} else if u, ok := m["usage"].(map[string]any); ok {
			picked = u
		}
	}
	return picked
}

func scanPiMetadata(sc *bufio.Scanner) Metadata {
	var meta Metadata
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"model_change"`)) && !bytes.Contains(line, []byte(`"thinking_level_change"`)) &&
			!bytes.Contains(line, []byte(`"assistant"`)) {
			continue
		}
		var row struct {
			Type          string `json:"type"`
			Provider      string `json:"provider"`
			ModelID       string `json:"modelId"`
			Model         string `json:"model"`
			ThinkingLevel string `json:"thinkingLevel"`
			Message       struct {
				Role          string         `json:"role"`
				Model         string         `json:"model"`
				Provider      string         `json:"provider"`
				ThinkingLevel string         `json:"thinkingLevel"`
				StopReason    string         `json:"stopReason"`
				Cost          map[string]any `json:"cost"`
				CostUSD       float64        `json:"cost_usd"`
				Usage         map[string]any `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		switch row.Type {
		case "model_change":
			model := firstNonEmptyString(row.ModelID, row.Model)
			if i := strings.LastIndex(model, "/"); i > 0 && row.ModelID == "" {
				if row.Provider == "" {
					row.Provider = model[:i]
				}
				model = model[i+1:]
			}
			if model != "" {
				meta.Model = model
			}
			if row.Provider != "" {
				meta.Provider = row.Provider
			}
		case "thinking_level_change":
			if row.ThinkingLevel != "" {
				meta.Reasoning = core.ParseReasoning(row.ThinkingLevel)
			}
		case "message":
			if row.Message.Role != "assistant" {
				continue
			}
			if row.Message.Model != "" {
				meta.Model = row.Message.Model
			}
			if row.Message.Provider != "" {
				meta.Provider = row.Message.Provider
			}
			if row.Message.ThinkingLevel != "" {
				meta.Reasoning = core.ParseReasoning(row.Message.ThinkingLevel)
			}
			// A request that failed or was stopped filled nothing.
			if row.Message.StopReason == "error" || row.Message.StopReason == "aborted" {
				continue
			}
			usage := row.Message.Usage
			if usage == nil {
				continue
			}
			in := jsonCount(usage["input"])
			out := jsonCount(usage["output"])
			cacheRead := jsonCount(usage["cacheRead"])
			cacheWrite := jsonCount(usage["cacheWrite"])
			used := jsonCount(usage["totalTokens"])
			if used == 0 {
				used = in + out + cacheRead + cacheWrite
			}
			if used <= 0 {
				continue
			}
			window := PiContextWindowFor(meta.Model, meta.Provider)
			if window > 0 {
				meta.Context = &core.ContextUsage{Used: used, Size: window}
			}
			cost := usageCost{USD: row.Message.CostUSD}
			if cost.USD <= 0 {
				cost = usageReportedCost(usage, row.Message.Cost)
			}
			meta.Tokens = usageTokens(in, cacheRead, cacheWrite, out, usageReasoning(usage), cost)
		}
	}
	// A new Pi session records its route on session start but has no response
	// yet, so occupancy is a real zero. The window comes from Pi's model
	// catalog; showing it before the first turn is what makes a freshly opened
	// pane's footer complete.
	if meta.Context == nil && meta.Model != "" {
		if window := PiContextWindowFor(meta.Model, meta.Provider); window > 0 {
			meta.Context = &core.ContextUsage{Used: 0, Size: window}
		}
	}
	return meta
}

func reasoningFromJSON(raw json.RawMessage) core.Reasoning {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return core.Reasoning{}
	}
	return core.ParseReasoning(v)
}

func jsonCount(v any) int64 {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int64(x)
		}
	case int64:
		if x > 0 {
			return x
		}
	case int:
		if x > 0 {
			return int64(x)
		}
	case json.Number:
		if n, err := x.Int64(); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ResolveSessionFile finds the session file a runtime's reference or a pane's
// working directory names.
//
// herdr reports a session either as a file path or as the agent's own session
// id. A path is used as given; an id is resolved inside the agent's store. When
// neither is known — an integration that is not installed — the newest session
// file of that agent's store whose own cwd matches the pane's is used, which is
// the conversation that pane is running when it is the only one there.
// ForgetSessionFileResolution drops cached "newest session for this cwd"
// resolutions. A command such as /new creates a new session file in the same
// directory; without this the cached path keeps opening the previous
// conversation until the cache expires.
func ForgetSessionFileResolution() {
	resolveMu.Lock()
	clear(resolveCache)
	resolveMu.Unlock()
}

func ResolveSessionFile(kind Kind, ref *core.SessionRef, cwd string) string {
	var refKind, refValue string
	if ref != nil {
		refKind, refValue = ref.Kind, ref.Value
	}
	if refKind == "path" {
		if _, err := os.Stat(refValue); err == nil {
			return refValue
		}
		return ""
	}
	key := strconv.Itoa(int(kind)) + "|" + refKind + "|" + refValue + "|" + cwd
	resolveMu.Lock()
	if cached, ok := resolveCache[key]; ok && time.Since(cached.at) < 15*time.Second {
		resolveMu.Unlock()
		if _, err := os.Stat(cached.path); err == nil {
			return cached.path
		}
	} else {
		resolveMu.Unlock()
	}
	path := resolveSessionFile(kind, refValue, cwd)
	resolveMu.Lock()
	resolveCache[key] = resolveEntry{path: path, at: time.Now()}
	resolveMu.Unlock()
	return path
}

type resolveEntry struct {
	path string
	at   time.Time
}

var (
	resolveMu    sync.Mutex
	resolveCache = map[string]resolveEntry{}
)

func resolveSessionFile(kind Kind, id, cwd string) string {
	if d := driverFor(kind); d != nil && d.resolve != nil {
		return d.resolve(id, cwd)
	}
	return ""
}

func resolveClaude(id, cwd string) string {
	roots := claudeRoots()
	if id != "" {
		name := id
		if !strings.HasSuffix(name, ".jsonl") {
			name += ".jsonl"
		}
		for _, root := range roots {
			if path := findNamedFile(root, name); path != "" {
				return path
			}
		}
	}
	if cwd != "" {
		for _, root := range roots {
			if path := newestClaudeForCwd(root, cwd); path != "" {
				return path
			}
		}
	}
	return ""
}

func resolvePi(id, cwd string) string {
	roots := piRoots()
	if id != "" {
		for _, root := range roots {
			if path := findNamedFile(root, id); path != "" {
				return path
			}
		}
	}
	if cwd != "" {
		for _, root := range roots {
			if path := newestPiForCwd(root, cwd); path != "" {
				return path
			}
		}
	}
	return ""
}

func newestClaudeForCwd(root, cwd string) string {
	encoded := claudeProjectSlug(cwd)
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var best string
	var bestMod time.Time
	for _, entry := range entries {
		if !claudeBucketMatches(entry.Name(), encoded) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			continue
		}
		if path, mod := newestJSONL(dir, "", time.Time{}); path != "" && (best == "" || mod.After(bestMod)) {
			best, bestMod = path, mod
		}
	}
	return best
}

func newestPiForCwd(root, cwd string) string {
	prefix := piProjectPrefix(cwd)
	exact := filepath.Join(root, prefix+"--")
	if path, _ := newestJSONL(exact, "", time.Time{}); path != "" {
		return path
	}
	// Pi also buckets nested working directories under the project prefix.
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var best string
	var bestMod time.Time
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix+"-") {
			continue
		}
		dir := filepath.Join(root, name)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			continue
		}
		if path, mod := newestJSONL(dir, "", time.Time{}); path != "" && (best == "" || mod.After(bestMod)) {
			best, bestMod = path, mod
		}
	}
	return best
}

// findNamedFile looks for a file whose name contains name, newest first.
func findNamedFile(root, name string) string {
	var best string
	var bestMod time.Time
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.Contains(filepath.Base(path), name) {
			if info, err := d.Info(); err == nil && (best == "" || info.ModTime().After(bestMod)) {
				best, bestMod = path, info.ModTime()
			}
		}
		return nil
	})
	return best
}

func newestJSONL(dir, best string, bestMod time.Time) (string, time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return best, bestMod
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(bestMod) {
			best, bestMod = filepath.Join(dir, entry.Name()), info.ModTime()
		}
	}
	return best, bestMod
}

// newestCodexForCwd finds the newest rollout under the codex session tree whose
// session_meta names cwd. The tree is walked newest first so a live pane's
// rollout is found without reading the whole archive; a rollout that has only
// its session_meta header (a fresh session that has not started a turn) is
// remembered as a fallback, so a resumed older conversation is preferred.
func newestCodexForCwd(root, cwd string) string {
	type candidate struct {
		path string
		mod  time.Time
	}
	var files []candidate
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !codexHistoryFile(path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, candidate{path, info.ModTime()})
		return nil
	})
	plain := map[string]bool{}
	for _, f := range files {
		if !isCompressedTranscript(f.path) {
			plain[compressedBase(f.path)] = true
		}
	}
	kept := files[:0]
	for _, f := range files {
		if isCompressedTranscript(f.path) && plain[compressedBase(f.path)] {
			continue
		}
		kept = append(kept, f)
	}
	files = kept
	sort.SliceStable(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	fallback := ""
	for _, f := range files {
		if !sameDirectory(codexMetaCwd(f.path), cwd) {
			continue
		}
		if codexHasConversation(f.path) {
			return f.path
		}
		if fallback == "" {
			fallback = f.path
		}
	}
	return fallback
}

// codexHasConversation reports whether a rollout has anything beyond its
// session_meta header. It reads the head only; every Codex conversation starts
// with a turn_context/response_item/event_msg in the first few rows.
func codexHasConversation(path string) bool {
	f, err := openTranscript(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 512<<10))
	sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if bytes.Contains(line, []byte(`"response_item"`)) || bytes.Contains(line, []byte(`"event_msg"`)) || bytes.Contains(line, []byte(`"turn_context"`)) {
			return true
		}
	}
	return false
}

func codexMetaCwd(path string) string {
	f, err := openTranscript(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 256<<10))
	sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"session_meta"`)) {
			continue
		}
		var row struct {
			Type    string `json:"type"`
			Payload struct {
				Cwd string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &row) == nil && row.Type == "session_meta" {
			return row.Payload.Cwd
		}
	}
	return ""
}
