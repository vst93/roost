package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
}

type piCatalogFile struct {
	sig string
	cat *piCatalog
}

var (
	piCatalogMu    sync.Mutex
	piCatalogCache = map[string]piCatalogFile{}
)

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
	var file struct {
		Providers map[string]struct {
			Models []struct {
				ID            string `json:"id"`
				Name          string `json:"name"`
				ContextWindow int64  `json:"contextWindow"`
			} `json:"models"`
			ModelOverrides map[string]struct {
				ContextWindow int64 `json:"contextWindow"`
			} `json:"modelOverrides"`
		} `json:"providers"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	cat := &piCatalog{byProvider: map[string]map[string]int64{}}
	for id, provider := range file.Providers {
		models := map[string]int64{}
		for _, m := range provider.Models {
			window := m.ContextWindow
			if override, ok := provider.ModelOverrides[m.ID]; ok && override.ContextWindow > 0 {
				window = override.ContextWindow
			}
			if window > 0 {
				if m.ID != "" {
					models[m.ID] = window
				}
				if m.Name != "" {
					if _, exists := models[m.Name]; !exists {
						models[m.Name] = window
					}
				}
			}
		}
		// An override's window stands for a model the file does not list too.
		for modelID, override := range provider.ModelOverrides {
			if override.ContextWindow > 0 {
				if _, exists := models[modelID]; !exists {
					models[modelID] = override.ContextWindow
				}
			}
		}
		if len(models) > 0 {
			cat.byProvider[id] = models
		}
	}
	return cat
}

func parsePiFlatModels(data []byte) *piCatalog {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var file struct {
		Models []struct {
			ID            string `json:"id"`
			ContextWindow int64  `json:"contextWindow"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	models := map[string]int64{}
	for _, m := range file.Models {
		if m.ID != "" && m.ContextWindow > 0 {
			models[m.ID] = m.ContextWindow
		}
	}
	if len(models) == 0 {
		return nil
	}
	return &piCatalog{byProvider: map[string]map[string]int64{"commandcode": models}}
}

func parsePiModelsStore(data []byte) *piCatalog {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var file map[string]struct {
		Models []struct {
			ID            string `json:"id"`
			ContextWindow int64  `json:"contextWindow"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	cat := &piCatalog{byProvider: map[string]map[string]int64{}}
	for id, provider := range file {
		models := map[string]int64{}
		for _, m := range provider.Models {
			if m.ID != "" && m.ContextWindow > 0 {
				models[m.ID] = m.ContextWindow
			}
		}
		if len(models) > 0 {
			cat.byProvider[id] = models
		}
	}
	if len(cat.byProvider) == 0 {
		return nil
	}
	return cat
}
