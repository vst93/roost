package tasks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// AgentModelCatalog lists the models available locally for one agent CLI.
type AgentModelCatalog struct {
	Agent   string   `json:"agent"`
	Default string   `json:"default"`
	Models  []string `json:"models"`
}

// AgentModels returns the locally available model catalog for kind.
func AgentModels(kind string) AgentModelCatalog {
	home, _ := os.UserHomeDir()
	return modelsIn(home, kind)
}

func modelsIn(home, kind string) AgentModelCatalog {
	cat := AgentModelCatalog{Agent: kind, Models: []string{}}
	var def string
	var found []string
	switch kind {
	case "pi":
		var settings struct {
			DefaultProvider string `json:"defaultProvider"`
			DefaultModel    string `json:"defaultModel"`
		}
		if data, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "settings.json")); err == nil {
			if json.Unmarshal(data, &settings) == nil {
				def = settings.DefaultModel
				if settings.DefaultProvider != "" && settings.DefaultProvider != "magpie-local" && def != "" {
					def = settings.DefaultProvider + "/" + def
				}
			}
		}
		var models struct {
			Providers map[string]struct {
				Models []struct {
					ID string `json:"id"`
				} `json:"models"`
			} `json:"providers"`
		}
		if data, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "models.json")); err == nil {
			if json.Unmarshal(data, &models) == nil {
				for name, p := range models.Providers {
					for _, m := range p.Models {
						if m.ID != "" {
							found = append(found, name+"/"+m.ID)
						}
					}
				}
			}
		}
	case "codex":
		if data, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "model") {
					rest := strings.TrimSpace(strings.TrimPrefix(line, "model"))
					if strings.HasPrefix(rest, "=") {
						rest = strings.TrimSpace(strings.TrimPrefix(rest, "="))
						rest = strings.Trim(rest, `"'`)
						def = rest
						break
					}
				}
			}
		}
		var models struct {
			Models []struct {
				Slug string `json:"slug"`
			} `json:"models"`
		}
		if data, err := os.ReadFile(filepath.Join(home, ".codex", "magpie-models.json")); err == nil {
			if json.Unmarshal(data, &models) == nil {
				for _, m := range models.Models {
					if m.Slug != "" {
						found = append(found, m.Slug)
					}
				}
			}
		}
	case "claude":
		var settings struct {
			Model string `json:"model"`
		}
		if data, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); err == nil {
			if json.Unmarshal(data, &settings) == nil {
				def = strings.TrimSpace(settings.Model)
			}
		}
		found = []string{"sonnet", "opus", "haiku"}
	default:
		cat.Default = ""
		return cat
	}
	cat.Default = def
	seen := map[string]bool{}
	add := func(m string) {
		if m == "" || seen[m] || len(cat.Models) >= 60 {
			return
		}
		seen[m] = true
		cat.Models = append(cat.Models, m)
	}
	if def != "" {
		add(def)
	}
	for _, m := range found {
		add(m)
	}
	if kind == "claude" && def != "" {
		inList := false
		for _, m := range []string{"sonnet", "opus", "haiku"} {
			if m == def {
				inList = true
			}
		}
		if !inList {
			cat.Default = def
		}
	}
	return cat
}
