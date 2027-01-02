package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vst93/roost/internal/core"
)

// AgentModelPrice returns the price configured by the agent tool itself for a
// model, when its own configuration states one. Roost never keeps a global
// price table: two people can run the same model id on different providers at
// different rates, and even one machine can mix agents with unrelated catalogs.
//
// Each agent's own catalog is read the way that agent reads it:
//   - Pi: ~/.pi/agent/models.json, commandcode-models.json, models-store.json;
//   - Codex: model_catalog_json from ~/.codex/config.toml plus its local
//     catalog JSON files;
//   - Claude Code and DSH: a models.json or model-prices.json in the agent's
//     own config directory, if the installation puts one there.
//
// A provider match wins; a model id listed by only one catalog still answers,
// matching the way a transcript may record an alias provider. A missing or
// zero price is not a price: callers treat it as unpriced.
func AgentModelPrice(kind Kind, model, provider string) (ModelPrice, bool) {
	model = strings.TrimSpace(model)
	provider = strings.TrimSpace(provider)
	if model == "" {
		return ModelPrice{}, false
	}
	switch kind {
	case Pi:
		return PiModelPrice(model, provider)
	case Codex:
		return catalogPrice(codexConfigDirs(), model, provider, codexCatalogFiles)
	case Claude:
		return catalogPrice(claudeConfigDirs(), model, provider, defaultCatalogFiles)
	case DSH:
		var dirs []string
		if home := dshHome(); home != "" {
			dirs = append(dirs, home, filepath.Join(home, "bot"))
		}
		return catalogPrice(dirs, model, provider, defaultCatalogFiles)
	default:
		return ModelPrice{}, false
	}
}

// EstimateCost computes the estimated USD cost of usage at the agent tool's
// configured model rate. ok is false when the agent has no price for the
// model or the price is all zero.
func EstimateCost(kind Kind, model, provider string, u core.TokenUsage) (float64, bool) {
	price, ok := AgentModelPrice(kind, model, provider)
	if !ok || price.empty() {
		return 0, false
	}
	cost := price.Cost(u, u.Input+u.CacheRead+u.CacheWrite)
	if cost <= 0 {
		return 0, false
	}
	return cost, true
}

type catalogFile struct {
	name  string
	parse func([]byte) *piCatalog
}

var defaultCatalogFiles = []catalogFile{
	{"models.json", parsePiModelsJSON},
	{"model-prices.json", parsePiModelsJSON},
	{"models-store.json", parsePiModelsStore},
	{"commandcode-models.json", parsePiFlatModels},
}

var codexCatalogFiles = []catalogFile{
	{"models.json", parsePiModelsJSON},
	{"model-prices.json", parsePiModelsJSON},
	{"models_cache.json", parsePiFlatModels},
	{"magpie-models.json", parsePiFlatModels},
	{"models-store.json", parsePiModelsStore},
}

func codexConfigDirs() []string {
	home := homeDir()
	var dirs []string
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		v = expandHome(v)
		if filepath.IsAbs(v) {
			dirs = append(dirs, filepath.Clean(v))
		}
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".codex"))
	}
	return uniqueDirs(dirs)
}

func catalogPrice(dirs []string, model, provider string, files []catalogFile) (ModelPrice, bool) {
	// A catalog named by the agent's own config is read too (Codex's
	// model_catalog_json can point at any path on disk). Exact provider
	// matches across every catalog win before any provider-less match.
	var extra []string
	for _, dir := range dirs {
		extra = append(extra, configuredCatalogPaths(dir)...)
	}
	check := func(cat *piCatalog, exactOnly bool) (ModelPrice, bool) {
		if cat == nil {
			return ModelPrice{}, false
		}
		if provider != "" {
			if p, ok := cat.price[provider][model]; ok && !p.empty() {
				return p, true
			}
		}
		if exactOnly {
			return ModelPrice{}, false
		}
		return lookupCatalogPrice(cat, model, provider)
	}
	for pass := 0; pass < 2; pass++ {
		exactOnly := pass == 0
		for _, dir := range dirs {
			for _, f := range files {
				if p, ok := check(readPiCatalog(filepath.Join(dir, f.name), f.parse), exactOnly); ok {
					return p, true
				}
			}
			for _, path := range extra {
				if p, ok := check(readPiCatalog(path, parsePiFlatModels), exactOnly); ok {
					return p, true
				}
			}
		}
	}
	return ModelPrice{}, false
}

func lookupCatalogPrice(cat *piCatalog, model, provider string) (ModelPrice, bool) {
	if cat == nil {
		return ModelPrice{}, false
	}
	if provider != "" {
		if p, ok := cat.price[provider][model]; ok && !p.empty() {
			return p, true
		}
	}
	// A transcript sometimes names a provider alias the catalog does not use.
	// If one catalog states this model's price, use it; if two disagree, do
	// not guess.
	var found ModelPrice
	for _, prices := range cat.price {
		p, ok := prices[model]
		if !ok || p.empty() {
			continue
		}
		if found.empty() {
			found = p
			continue
		}
		if !samePrice(found, p) {
			return ModelPrice{}, false
		}
	}
	return found, !found.empty()
}

func samePrice(a, b ModelPrice) bool {
	if a.Input != b.Input || a.Output != b.Output || a.CacheRead != b.CacheRead || a.CacheWrite != b.CacheWrite || len(a.Tiers) != len(b.Tiers) {
		return false
	}
	for i := range a.Tiers {
		if a.Tiers[i] != b.Tiers[i] {
			return false
		}
	}
	return true
}

// configuredCatalogPaths reads the small set of agent settings files that can
// name an external model catalog (Codex's model_catalog_json).
func configuredCatalogPaths(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, rest, ok := strings.Cut(line, "=")
		key = strings.Trim(strings.TrimSpace(key), `"'`)
		if !ok || key != "model_catalog_json" {
			continue
		}
		value := strings.TrimSpace(rest)
		// Strip TOML value decorations: quotes, trailing comments.
		if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		value = strings.Trim(value, `"'`)
		if value == "" {
			continue
		}
		value = expandHome(value)
		if !filepath.IsAbs(value) {
			value = filepath.Join(dir, value)
		}
		out = append(out, filepath.Clean(value))
	}
	return out
}

// usageCost is a price an agent recorded on a usage object, message or row.
type usageCost struct {
	USD       float64
	Estimated bool
}

// usageReportedCost extracts a cost an agent recorded on a usage object,
// message or row. The shapes agents write differ: Pi and OpenRouter nests a
// {input, output, cacheRead, cacheWrite, total} object under usage.cost;
// Claude Code records costUSD on the row; other tools write a flat cost,
// cost_usd or total_cost_usd. A zero or missing field means no price was
// reported, not free usage.
func usageReportedCost(values ...map[string]any) usageCost {
	for _, value := range values {
		if value == nil {
			continue
		}
		if raw, ok := value["estimated_cost_usd"]; ok {
			if n := costNumber(raw); n > 0 {
				return usageCost{USD: n, Estimated: true}
			}
		}
		if raw, ok := value["actual_cost_usd"]; ok {
			if n := costNumber(raw); n > 0 {
				return usageCost{USD: n}
			}
		}
		for _, key := range []string{"cost_usd", "costUsd", "costUSD", "total_cost_usd", "cost"} {
			raw, ok := value[key]
			if !ok {
				continue
			}
			if c, ok := costValue(raw); ok {
				return c
			}
		}
	}
	return usageCost{}
}

func costValue(v any) (usageCost, bool) {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return usageCost{USD: x}, true
		}
	case int:
		if x > 0 {
			return usageCost{USD: float64(x)}, true
		}
	case int64:
		if x > 0 {
			return usageCost{USD: float64(x)}, true
		}
	case json.Number:
		if n, err := x.Float64(); err == nil && n > 0 {
			return usageCost{USD: n}, true
		}
	case map[string]any:
		estimated := false
		if fromProvider, ok := x["totalFromProvider"].(bool); ok {
			estimated = !fromProvider
		}
		for _, key := range []string{"total", "amount", "cost"} {
			if n := numeric(x[key]); n > 0 {
				return usageCost{USD: n, Estimated: estimated}, true
			}
		}
		var sum float64
		for _, key := range []string{"input", "output", "cacheRead", "cache_read", "cacheWrite", "cache_write"} {
			sum += numeric(x[key])
		}
		if sum > 0 {
			return usageCost{USD: sum, Estimated: estimated}, true
		}
	}
	return usageCost{}, false
}

// costNumber is kept for the occasional float-only caller.
func costNumber(v any) float64 {
	if c, ok := costValue(v); ok {
		return c.USD
	}
	return 0
}

func numeric(v any) float64 {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return x
		}
	case int:
		if x > 0 {
			return float64(x)
		}
	case int64:
		if x > 0 {
			return float64(x)
		}
	case json.Number:
		if n, err := x.Float64(); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// priceTokens attaches the agent catalog's configured price to a turn's token
// record when the agent itself did not report a cost. It leaves reported
// costs untouched and never invents a price for a model the catalog does not
// list.
func priceTokens(kind Kind, model, provider string, tokens *core.Tokens) {
	if tokens == nil || tokens.CostUSD > 0 || (tokens.In == 0 && tokens.Out == 0) {
		return
	}
	if c, ok := EstimateCost(kind, model, provider, tokens.Usage()); ok {
		tokens.CostUSD = c
		tokens.CostEstimated = true
	}
}

// UsageFromEvents sums a transcript's disjoint token buckets and resolves each
// response's cost: the amount the agent reported first, then the price the
// agent's own model catalog configures for that model. Responses with no
// reported or configured price still count tokens; when no response could be
// priced CostKnown stays false, and CostComplete records whether every counted
// response had a price.
func UsageFromEvents(kind Kind, events []core.Event, meta Metadata) core.TokenUsage {
	var total core.TokenUsage
	seen := map[string]bool{}
	counted, priced := 0, 0
	estimated := false
	for _, ev := range events {
		if ev.Streaming || ev.Tokens == nil {
			continue
		}
		u := ev.Tokens.Usage()
		if u.Empty() && u.CostUSD <= 0 {
			continue
		}
		key := ev.ID
		if kind == Claude && key != "" {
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
		costFor(kind, model, provider, u, &total, &priced, &estimated)
		addBuckets(&total, u)
		counted++
	}
	if counted == 0 || total.Total() <= 0 {
		if meta.TokenUsage != nil && (meta.TokenUsage.Total() > 0 || meta.TokenUsage.CostUSD > 0) {
			return UsageFromMetadata(kind, meta)
		}
	}
	if counted > 0 && priced > 0 {
		total.CostKnown = true
		total.CostEstimated = estimated
		total.CostComplete = priced == counted
	}
	return total
}

// UsageFromMetadata resolves the cumulative counters a session file stores
// (Codex's total_token_usage) and the cost it reported or its catalog prices.
func UsageFromMetadata(kind Kind, meta Metadata) core.TokenUsage {
	if meta.TokenUsage == nil || (meta.TokenUsage.Total() <= 0 && meta.TokenUsage.CostUSD <= 0) {
		return core.TokenUsage{}
	}
	u := *meta.TokenUsage
	out := core.TokenUsage{}
	addBuckets(&out, u)
	priced, estimated := 0, false
	costFor(kind, meta.Model, meta.Provider, u, &out, &priced, &estimated)
	if u.CostUSD > 0 || priced > 0 {
		out.CostKnown = true
		out.CostEstimated = estimated || u.CostEstimated
		out.CostComplete = true
	}
	return out
}

func addBuckets(total *core.TokenUsage, u core.TokenUsage) {
	total.Input += u.Input
	total.Output += u.Output
	total.CacheRead += u.CacheRead
	total.CacheWrite += u.CacheWrite
	total.Reasoning += u.Reasoning
}

func costFor(kind Kind, model, provider string, u core.TokenUsage, total *core.TokenUsage, priced *int, estimated *bool) {
	if u.CostUSD > 0 {
		total.CostUSD += u.CostUSD
		*priced++
		if u.CostEstimated {
			*estimated = true
		}
		return
	}
	if u.Total() <= 0 {
		return
	}
	if c, ok := EstimateCost(kind, model, provider, u); ok {
		total.CostUSD += c
		*priced++
		*estimated = true
	}
}

// CostedUsage fills the estimated cost of a usage total that came from an
// adapter without per-event prices (for example a remote list row) using the
// agent tool's own configured model price. A total that already carries a
// reported or estimated cost is returned unchanged.
func CostedUsage(kind Kind, model, provider string, u core.TokenUsage) core.TokenUsage {
	if u.CostKnown || u.CostUSD > 0 || u.Total() <= 0 {
		if u.CostUSD > 0 && !u.CostKnown {
			u.CostKnown, u.CostComplete = true, true
		}
		return u
	}
	if c, ok := EstimateCost(kind, model, provider, u); ok {
		u.CostUSD = c
		u.CostKnown, u.CostComplete, u.CostEstimated = true, true, true
	}
	return u
}

// CostDisplay formats a USD amount compactly for the model info panel.
func CostDisplay(usd float64) string {
	if usd <= 0 {
		return "$0"
	}
	if usd < 0.01 {
		return fmt.Sprintf("$%.4f", usd)
	}
	if usd < 1 {
		return fmt.Sprintf("$%.3f", usd)
	}
	return fmt.Sprintf("$%.2f", usd)
}
