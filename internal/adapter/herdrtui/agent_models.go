package herdrtui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/vst93/roost/internal/core"
)

// remoteCodexHome derives the Codex home on the host that runs the pane from
// the rollout path the pane reports (<CODEX_HOME>/sessions/... or
// archived_sessions/...).
func remoteCodexHome(session core.Session) string {
	if session.AgentSession == nil || session.AgentSession.Kind != "path" {
		return ""
	}
	p := strings.ReplaceAll(strings.TrimSpace(session.AgentSession.Value), `\`, "/")
	for _, marker := range []string{"/sessions/", "/archived_sessions/"} {
		if i := strings.LastIndex(p, marker); i > 0 {
			return p[:i]
		}
	}
	return ""
}

func localCodexHome() string {
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		if v == "~" {
			home, _ := os.UserHomeDir()
			return home
		}
		if strings.HasPrefix(v, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				return filepath.Join(home, v[2:])
			}
		}
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

type codexConfig struct {
	Model                string `toml:"model"`
	ModelProvider        string `toml:"model_provider"`
	ModelCatalogJSON     string `toml:"model_catalog_json"`
	ModelReasoningEffort string `toml:"model_reasoning_effort"`
}

type codexModelList struct {
	Models []codexModelEntry `json:"models"`
}

type codexModelEntry struct {
	Slug                     string `json:"slug"`
	ID                       string `json:"id"`
	DisplayName              string `json:"display_name"`
	Name                     string `json:"name"`
	Description              string `json:"description"`
	Visibility               string `json:"visibility"`
	ContextWindow            int64  `json:"context_window"`
	DefaultReasoningLevel    string `json:"default_reasoning_level"`
	SupportedReasoningLevels []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
}

func codexCatalogPath(home, configured string, remote bool) string {
	if remote {
		if configured == "" {
			return joinRemotePath(home, "models_cache.json")
		}
		configured = strings.ReplaceAll(strings.TrimSpace(configured), `\`, "/")
		if strings.HasPrefix(configured, "~/") {
			userHome := path.Dir(home)
			configured = path.Join(userHome, configured[2:])
		}
		if strings.HasPrefix(configured, "/") {
			return configured
		}
		return joinRemotePath(home, configured)
	}
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return filepath.Join(home, "models_cache.json")
	}
	if strings.HasPrefix(configured, "~/") {
		if userHome, err := os.UserHomeDir(); err == nil {
			configured = filepath.Join(userHome, configured[2:])
		}
	}
	if !filepath.IsAbs(configured) {
		configured = filepath.Join(home, configured)
	}
	return filepath.Clean(configured)
}

func joinRemotePath(dir, name string) string {
	return strings.TrimRight(dir, "/") + "/" + strings.TrimLeft(name, "/")
}

func (a *Adapter) readAgentFile(ctx context.Context, remote bool, p string, maxBytes int64) ([]byte, error) {
	if remote {
		return a.readRemoteFile(ctx, p, maxBytes)
	}
	return os.ReadFile(p)
}

// loadCodexCatalog reads Codex's config.toml and its configured model catalog.
// Codex keeps the fetched catalog in models_cache.json and can point
// config.toml at a custom catalog (model_catalog_json); both use the same
// models/slug/display_name schema.
func (a *Adapter) loadCodexCatalog(ctx context.Context, session core.Session) (codexConfig, []codexModelEntry, error) {
	remote := !a.cfg.Local
	home := localCodexHome()
	if remote {
		home = remoteCodexHome(session)
	}
	if home == "" {
		return codexConfig{}, nil, nil
	}
	var cfg codexConfig
	configPath := filepath.Join(home, "config.toml")
	if remote {
		configPath = joinRemotePath(home, "config.toml")
	}
	if data, err := a.readAgentFile(ctx, remote, configPath, 256<<10); err == nil {
		_, _ = toml.Decode(string(data), &cfg)
	} else if !errors.Is(err, os.ErrNotExist) {
		return cfg, nil, err
	}
	baseCatalog := codexCatalogPath(home, "", remote)
	catalogPath := codexCatalogPath(home, cfg.ModelCatalogJSON, remote)
	data, err := a.readAgentFile(ctx, remote, catalogPath, 2<<20)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cfg, nil, err
	}
	if errors.Is(err, os.ErrNotExist) && catalogPath != baseCatalog {
		catalogPath = baseCatalog
		data, err = a.readAgentFile(ctx, remote, catalogPath, 2<<20)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return cfg, nil, err
		}
	}
	var catalog codexModelList
	if len(data) > 0 {
		if json.Unmarshal(data, &catalog) != nil {
			catalog = codexModelList{}
		}
	}
	return cfg, catalog.Models, nil
}

// codexModelOptions reads Codex's own model catalog so the window can offer
// the same choices mid-session.
func (a *Adapter) codexModelOptions(ctx context.Context, session core.Session) ([]core.ModelOption, error) {
	_, entries, err := a.loadCodexCatalog(ctx, session)
	if err != nil {
		return nil, err
	}
	out := make([]core.ModelOption, 0, len(entries)+1)
	seen := map[string]bool{}
	foundCurrent := false
	for _, entry := range entries {
		id := strings.TrimSpace(entry.Slug)
		if id == "" {
			id = strings.TrimSpace(entry.ID)
		}
		if id == "" || seen[id] {
			continue
		}
		if v := strings.ToLower(strings.TrimSpace(entry.Visibility)); v != "" && v != "list" {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(entry.DisplayName)
		if name == "" {
			name = strings.TrimSpace(entry.Name)
		}
		if name == "" {
			name = id
		}
		current := strings.EqualFold(strings.TrimSpace(session.Model), id)
		if current {
			foundCurrent = true
		}
		out = append(out, core.ModelOption{
			ID: id, Name: name, Provider: session.Provider,
			Description: strings.TrimSpace(entry.Description), Current: current,
			ModelID: id, ProviderID: session.Provider,
		})
	}
	if session.Model != "" && !foundCurrent {
		out = append([]core.ModelOption{{
			ID: session.Model, Name: session.Model, Provider: session.Provider, Current: true,
			ModelID: session.Model, ProviderID: session.Provider,
		}}, out...)
	}
	if len(out) == 0 {
		return codexCurrentOnly(session), nil
	}
	return out, nil
}

func codexCurrentOnly(session core.Session) []core.ModelOption {
	if strings.TrimSpace(session.Model) == "" {
		return nil
	}
	return []core.ModelOption{{
		ID: session.Model, Name: session.Model, Provider: session.Provider, Current: true,
		ModelID: session.Model, ProviderID: session.Provider,
	}}
}

// claudeModelAliases are the stable model aliases Claude Code's /model command
// accepts, plus the full current model id when it is not one of them.
var claudeModelAliases = []struct{ id, name string }{
	{"default", "Default"},
	{"sonnet", "Sonnet"},
	{"opus", "Opus"},
	{"haiku", "Haiku"},
	{"fable", "Fable"},
}

func claudeModelOptions(session core.Session) []core.ModelOption {
	current := strings.ToLower(strings.TrimSpace(session.Model))
	matched := false
	out := make([]core.ModelOption, 0, len(claudeModelAliases)+1)
	for _, choice := range claudeModelAliases {
		isCurrent := current == choice.id || (choice.id != "default" && strings.Contains(current, choice.id))
		if isCurrent {
			matched = true
		}
		out = append(out, core.ModelOption{
			ID: choice.id, Name: choice.name, Current: isCurrent, ModelID: choice.id,
		})
	}
	if current != "" && !matched {
		out = append([]core.ModelOption{{
			ID: session.Model, Name: session.Model, Current: true, ModelID: session.Model,
		}}, out...)
	}
	return out
}
