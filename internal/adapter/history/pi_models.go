package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/core"
)

// A Pi transcript records what a request filled but never the window it filled.
// Pi resolves the window from its own model catalog, which lives in the running
// process (built in and refreshed over the network) and is also kept on disk:
//
//   - models.json: the user's providers and models, with modelOverrides applied
//     the way Pi applies them (an override's contextWindow wins over the model's);
//   - models-store.json: the provider models Pi has cached on disk;
//   - commandcode-models.json: the commandcode provider's cached catalog.
//
// This reads those files, keyed by provider and model id, and refreshes a file
// when its size or mtime moves. A model no catalog states a window for stays
// unresolved: a guessed denominator would draw a percentage Pi itself does not
// show.

// piModels is an override table (tests inject into it, and a caller may pin a
// model's window); the catalogs below are consulted when it has no entry.
var (
	piModelsMu sync.Mutex
	piModels   = map[string]int64{}
)

type piCatalog struct {
	// byProvider maps provider id → model id → context window.
	byProvider map[string]map[string]int64
	// models maps provider id → model id → the model's catalog identity and
	// thinking depth capability, read from models.json.
	models map[string]map[string]PiModel
	// price maps provider id → model id → the model's configured token
	// prices, when the catalog states them.
	price map[string]map[string]ModelPrice
}

// ModelPrice is a model's configured price in USD per million tokens, the
// shape Pi's models.json (and its cached models store) uses. Tiers apply once
// a request's prompt tokens pass InputTokensAbove.
type ModelPrice struct {
	Input      float64          `json:"input"`
	Output     float64          `json:"output"`
	CacheRead  float64          `json:"cacheRead"`
	CacheWrite float64          `json:"cacheWrite"`
	Tiers      []ModelPriceTier `json:"tiers,omitempty"`
}

// ModelPriceTier is a price tier for requests whose prompt exceeds a token
// threshold.
type ModelPriceTier struct {
	InputTokensAbove int64   `json:"inputTokensAbove"`
	Input            float64 `json:"input"`
	Output           float64 `json:"output"`
	CacheRead        float64 `json:"cacheRead"`
	CacheWrite       float64 `json:"cacheWrite"`
}

// modelPriceJSON is the wire shape agent catalogs use. Covers both spellings
// agents write: Pi/magpie's cacheRead/cacheWrite and Codex/other catalogs'
// cache_read/cache_write; tiers likewise use inputTokensAbove or above.
type modelPriceJSON struct {
	Input           float64 `json:"input"`
	Output          float64 `json:"output"`
	CacheRead       float64 `json:"cacheRead"`
	CacheWrite      float64 `json:"cacheWrite"`
	CacheReadSnake  float64 `json:"cache_read"`
	CacheWriteSnake float64 `json:"cache_write"`
	Tiers           []struct {
		InputTokensAbove int64   `json:"inputTokensAbove"`
		Above            int64   `json:"above"`
		Input            float64 `json:"input"`
		Output           float64 `json:"output"`
		CacheRead        float64 `json:"cacheRead"`
		CacheWrite       float64 `json:"cacheWrite"`
		CacheReadSnake   float64 `json:"cache_read"`
		CacheWriteSnake  float64 `json:"cache_write"`
	} `json:"tiers"`
}

func (raw *modelPriceJSON) price() *ModelPrice {
	if raw == nil {
		return nil
	}
	cacheRead, cacheWrite := raw.CacheRead, raw.CacheWrite
	if cacheRead == 0 {
		cacheRead = raw.CacheReadSnake
	}
	if cacheWrite == 0 {
		cacheWrite = raw.CacheWriteSnake
	}
	p := &ModelPrice{Input: raw.Input, Output: raw.Output, CacheRead: cacheRead, CacheWrite: cacheWrite}
	for _, tier := range raw.Tiers {
		above := tier.InputTokensAbove
		if above == 0 {
			above = tier.Above
		}
		tCacheRead, tCacheWrite := tier.CacheRead, tier.CacheWrite
		if tCacheRead == 0 {
			tCacheRead = tier.CacheReadSnake
		}
		if tCacheWrite == 0 {
			tCacheWrite = tier.CacheWriteSnake
		}
		p.Tiers = append(p.Tiers, ModelPriceTier{
			InputTokensAbove: above, Input: tier.Input, Output: tier.Output,
			CacheRead: tCacheRead, CacheWrite: tCacheWrite,
		})
	}
	return p
}

func (p ModelPrice) empty() bool {
	return p.Input == 0 && p.Output == 0 && p.CacheRead == 0 && p.CacheWrite == 0 && len(p.Tiers) == 0
}

func (p ModelPrice) rates(promptTokens int64) (input, output, cacheRead, cacheWrite float64) {
	input, output, cacheRead, cacheWrite = p.Input, p.Output, p.CacheRead, p.CacheWrite
	best := int64(-1)
	for _, tier := range p.Tiers {
		if promptTokens >= tier.InputTokensAbove && tier.InputTokensAbove >= best {
			best = tier.InputTokensAbove
			input, output, cacheRead, cacheWrite = tier.Input, tier.Output, tier.CacheRead, tier.CacheWrite
		}
	}
	return
}

// Cost is the estimated USD cost of usage at this model's configured rates.
// promptTokens picks a price tier when the catalog defines one.
func (p ModelPrice) Cost(u core.TokenUsage, promptTokens int64) float64 {
	input, output, cacheRead, cacheWrite := p.rates(promptTokens)
	return (float64(u.Input)*input + float64(u.Output)*output +
		float64(u.CacheRead)*cacheRead + float64(u.CacheWrite)*cacheWrite) / 1e6
}

// PiModel is one model a Pi installation defines in its models.json catalog:
// the provider that serves it, its display name, and the thinking depths Pi
// offers for it.
type PiModel struct {
	Provider       string
	ProviderName   string
	ID             string
	Name           string
	ContextWindow  int64
	Reasoning      bool
	ThinkingLevels []string
}

// PiModels lists the models the local Pi installation defines in models.json,
// in provider then model order. The window offers them to a local Pi pane the
// way Pi's own /model picker does, provider by provider.
func PiModels() []PiModel {
	dir := piAgentDir()
	if dir == "" {
		return nil
	}
	return piModelsFromCatalog(readPiCatalog(filepath.Join(dir, "models.json"), parsePiModelsJSON))
}

// PiModelsFromJSON parses a models.json payload read from another host, for a
// remote Pi pane whose catalog lives beside the remote sessions.
func PiModelsFromJSON(data []byte) []PiModel {
	return piModelsFromCatalog(parsePiModelsJSON(data))
}

func piModelsFromCatalog(cat *piCatalog) []PiModel {
	if cat == nil || len(cat.models) == 0 {
		return nil
	}
	providers := make([]string, 0, len(cat.models))
	for provider := range cat.models {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	var out []PiModel
	for _, provider := range providers {
		models := cat.models[provider]
		ids := make([]string, 0, len(models))
		for id := range models {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			out = append(out, models[id])
		}
	}
	return out
}

var piExtendedThinkingLevels = []string{
	core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow,
	core.ReasoningMedium, core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax,
}

// piThinkingLevels mirrors Pi's getSupportedThinkingLevels: a model without
// reasoning offers "off" only; a thinkingLevelMap entry of null removes a
// level; xhigh and max exist only when the map names them.
func piThinkingLevels(reasoning bool, levelMap map[string]json.RawMessage) []string {
	if !reasoning {
		return []string{core.ReasoningOff}
	}
	out := make([]string, 0, len(piExtendedThinkingLevels))
	for _, level := range piExtendedThinkingLevels {
		raw, ok := levelMap[level]
		if ok && strings.TrimSpace(string(raw)) == "null" {
			continue
		}
		if (level == core.ReasoningXHigh || level == core.ReasoningMax) && !ok {
			continue
		}
		out = append(out, level)
	}
	return out
}

type piCatalogFile struct {
	sig string
	cat *piCatalog
}

var (
	piCatalogMu    sync.Mutex
	piCatalogCache = map[string]piCatalogFile{}
)

// PiAgentDir is where Pi keeps its agent state and catalogs.
func PiAgentDir() string { return piAgentDir() }

// piAgentDir is where Pi keeps its catalogs. PI_CODING_AGENT_DIR moves it.
func piAgentDir() string {
	if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
		if dir == "~" || strings.HasPrefix(dir, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				return filepath.Join(home, dir[2:])
			}
		}
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// PiContextWindow is a model's context window without a provider. It checks the
// pinned table first and then any catalog that lists the model.
func PiContextWindow(model string) int64 {
	piModelsMu.Lock()
	size := piModels[model]
	piModelsMu.Unlock()
	if size > 0 {
		return size
	}
	return PiContextWindowFor(model, "")
}

// PiContextWindowFor is the window a model runs in for the provider that served
// it. Two providers can offer the same model id at different windows, so a
// known provider is matched exactly; only an unknown provider searches every
// catalog.
func PiContextWindowFor(model, provider string) int64 {
	if model == "" {
		return 0
	}
	piModelsMu.Lock()
	if size := piModels[model]; size > 0 {
		piModelsMu.Unlock()
		return size
	}
	piModelsMu.Unlock()
	dir := piAgentDir()
	if dir == "" {
		return 0
	}
	files := []struct {
		name  string
		parse func([]byte) *piCatalog
	}{
		{"models.json", parsePiModelsJSON},
		{"commandcode-models.json", parsePiFlatModels},
		{"models-store.json", parsePiModelsStore},
	}
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	for _, f := range files {
		cat := readPiCatalog(filepath.Join(dir, f.name), f.parse)
		if cat == nil {
			continue
		}
		if provider != "" {
			if size := cat.byProvider[provider][model]; size > 0 {
				return size
			}
			continue
		}
		for _, models := range cat.byProvider {
			if size := models[model]; size > 0 {
				return size
			}
		}
	}
	if provider != "" {
		// The provider in a transcript is sometimes an alias the catalog does
		// not use; a single unambiguous window across catalogs still answers.
		var found int64
		for _, f := range files {
			cat := readPiCatalog(filepath.Join(dir, f.name), f.parse)
			if cat == nil {
				continue
			}
			for _, models := range cat.byProvider {
				size := models[model]
				if size <= 0 {
					continue
				}
				if found != 0 && found != size {
					return 0 // two catalogs disagree: do not guess
				}
				found = size
			}
		}
		return found
	}
	return 0
}

// PiModelPrice returns the price configured for a model in the local Pi
// catalogs, when one exists. The provider is matched when given, then any
// catalog listing the model id is consulted so a transcript that only knows
// the model still gets its configured price.
func PiModelPrice(model, provider string) (ModelPrice, bool) {
	model = strings.TrimSpace(model)
	provider = strings.TrimSpace(provider)
	if model == "" {
		return ModelPrice{}, false
	}
	dir := piAgentDir()
	if dir == "" {
		return ModelPrice{}, false
	}
	files := []struct {
		name  string
		parse func([]byte) *piCatalog
	}{
		{"models.json", parsePiModelsJSON},
		{"commandcode-models.json", parsePiFlatModels},
		{"models-store.json", parsePiModelsStore},
	}
	if provider != "" {
		for _, f := range files {
			cat := readPiCatalog(filepath.Join(dir, f.name), f.parse)
			if cat == nil {
				continue
			}
			if p, ok := cat.price[provider][model]; ok {
				return p, true
			}
		}
	}
	for _, f := range files {
		cat := readPiCatalog(filepath.Join(dir, f.name), f.parse)
		if cat == nil {
			continue
		}
		for _, prices := range cat.price {
			if p, ok := prices[model]; ok {
				return p, true
			}
		}
	}
	return ModelPrice{}, false
}

func readPiCatalog(path string, parse func([]byte) *piCatalog) *piCatalog {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	const maxCatalog = 4 << 20
	if st.Size() > maxCatalog {
		return nil
	}
	sig := fmt.Sprintf("%d:%d", st.ModTime().UnixNano(), st.Size())
	piCatalogMu.Lock()
	if cached, ok := piCatalogCache[path]; ok && cached.sig == sig {
		piCatalogMu.Unlock()
		return cached.cat
	}
	piCatalogMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	cat := parse(data)
	piCatalogMu.Lock()
	piCatalogCache[path] = piCatalogFile{sig: sig, cat: cat}
	piCatalogMu.Unlock()
	return cat
}

func parsePiModelsJSON(data []byte) *piCatalog {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	type piModelFile struct {
		ID               string                     `json:"id"`
		Name             string                     `json:"name"`
		ContextWindow    int64                      `json:"contextWindow"`
		Reasoning        bool                       `json:"reasoning"`
		ThinkingLevelMap map[string]json.RawMessage `json:"thinkingLevelMap"`
		Cost             *modelPriceJSON            `json:"cost"`
	}
	type piOverrideFile struct {
		Name             string                     `json:"name"`
		ContextWindow    int64                      `json:"contextWindow"`
		Reasoning        *bool                      `json:"reasoning"`
		ThinkingLevelMap map[string]json.RawMessage `json:"thinkingLevelMap"`
		Cost             *modelPriceJSON            `json:"cost"`
	}
	var file struct {
		Providers map[string]struct {
			Name           string                    `json:"name"`
			Models         []piModelFile             `json:"models"`
			ModelOverrides map[string]piOverrideFile `json:"modelOverrides"`
		} `json:"providers"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	cat := &piCatalog{byProvider: map[string]map[string]int64{}, models: map[string]map[string]PiModel{}, price: map[string]map[string]ModelPrice{}}
	for id, provider := range file.Providers {
		models := map[string]int64{}
		catalog := map[string]PiModel{}
		prices := map[string]ModelPrice{}
		display := strings.TrimSpace(provider.Name)
		if display == "" {
			display = id
		}
		for _, m := range provider.Models {
			window := m.ContextWindow
			name, reasoning, levels := m.Name, m.Reasoning, m.ThinkingLevelMap
			price := m.Cost.price()
			override, hasOverride := provider.ModelOverrides[m.ID]
			if hasOverride {
				if override.ContextWindow > 0 {
					window = override.ContextWindow
				}
				if override.Name != "" {
					name = override.Name
				}
				if override.Reasoning != nil {
					reasoning = *override.Reasoning
				}
				if override.ThinkingLevelMap != nil {
					levels = override.ThinkingLevelMap
				}
				if override.Cost != nil {
					price = override.Cost.price()
				}
			}
			if m.ID != "" {
				if window > 0 {
					models[m.ID] = window
				}
				if price != nil && !price.empty() {
					prices[m.ID] = *price
				}
				catalog[m.ID] = PiModel{
					Provider: id, ProviderName: display, ID: m.ID,
					Name: name, ContextWindow: window, Reasoning: reasoning,
					ThinkingLevels: piThinkingLevels(reasoning, levels),
				}
			}
			if window > 0 && name != "" {
				if _, exists := models[name]; !exists {
					models[name] = window
				}
			}
		}
		// An override's window or price stands for a model the file does not
		// list too.
		for modelID, override := range provider.ModelOverrides {
			if override.ContextWindow > 0 {
				if _, exists := models[modelID]; !exists {
					models[modelID] = override.ContextWindow
				}
			}
			if p := override.Cost.price(); p != nil && !p.empty() {
				if _, exists := prices[modelID]; !exists {
					prices[modelID] = *p
				}
			}
		}
		if len(models) > 0 {
			cat.byProvider[id] = models
		}
		if len(catalog) > 0 {
			cat.models[id] = catalog
		}
		if len(prices) > 0 {
			cat.price[id] = prices
		}
	}
	return cat
}

func parsePiFlatModels(data []byte) *piCatalog {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var file struct {
		Models []struct {
			ID            string          `json:"id"`
			Slug          string          `json:"slug"`
			ContextWindow int64           `json:"contextWindow"`
			Cost          *modelPriceJSON `json:"cost"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	models := map[string]int64{}
	prices := map[string]ModelPrice{}
	for _, m := range file.Models {
		id := m.ID
		if id == "" {
			id = m.Slug
		}
		if id == "" {
			continue
		}
		if m.ContextWindow > 0 {
			models[id] = m.ContextWindow
		}
		if p := m.Cost.price(); p != nil && !p.empty() {
			prices[id] = *p
		}
	}
	if len(models) == 0 && len(prices) == 0 {
		return nil
	}
	cat := &piCatalog{byProvider: map[string]map[string]int64{"commandcode": models}}
	if len(prices) > 0 {
		cat.price = map[string]map[string]ModelPrice{"commandcode": prices}
	}
	return cat
}

func parsePiModelsStore(data []byte) *piCatalog {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var file map[string]struct {
		Models []struct {
			ID            string          `json:"id"`
			ContextWindow int64           `json:"contextWindow"`
			Cost          *modelPriceJSON `json:"cost"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	cat := &piCatalog{byProvider: map[string]map[string]int64{}, price: map[string]map[string]ModelPrice{}}
	for id, provider := range file {
		models := map[string]int64{}
		prices := map[string]ModelPrice{}
		for _, m := range provider.Models {
			if m.ID == "" {
				continue
			}
			if m.ContextWindow > 0 {
				models[m.ID] = m.ContextWindow
			}
			if p := m.Cost.price(); p != nil && !p.empty() {
				prices[m.ID] = *p
			}
		}
		if len(models) > 0 {
			cat.byProvider[id] = models
		}
		if len(prices) > 0 {
			cat.price[id] = prices
		}
	}
	if len(cat.byProvider) == 0 && len(cat.price) == 0 {
		return nil
	}
	return cat
}
