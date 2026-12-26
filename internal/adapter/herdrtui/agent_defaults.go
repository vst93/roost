package herdrtui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// A brand-new conversation has no session file and no response yet, but the
// agent's own config and model catalog already say what its first turn will
// run with. These defaults fill the model, thinking depth and context window
// so session information is complete before the first answer lands.
type modelDefault struct {
	ID           string
	Provider     string
	ProviderName string
	ContextSize  int64
	Reasoning    core.Reasoning
}

type agentDefaults struct {
	Model       string
	Provider    string
	Reasoning   core.Reasoning
	ContextSize int64
	Models      []modelDefault
}

type cachedAgentDefaults struct {
	defaults agentDefaults
	at       time.Time
}

const agentDefaultsTTL = 15 * time.Second

func applyAgentDefaults(session *core.Session, d agentDefaults) {
	if session.Model == "" && d.Model != "" {
		session.Model = d.Model
	}
	if session.Provider == "" && d.Provider != "" {
		session.Provider = d.Provider
	}
	md, haveModel := findModelDefault(d.Models, session.Model, session.Provider)
	if session.Provider == "" && haveModel && md.Provider != "" {
		session.Provider = md.Provider
	}
	if session.ThinkingRaw == "" && session.ThinkingEffort == "" {
		reasoning := d.Reasoning
		if haveModel && (md.Reasoning.Raw != "" || md.Reasoning.Level != "") {
			reasoning = md.Reasoning
		}
		if reasoning.Raw != "" || reasoning.Level != "" {
			session.ThinkingEffort, session.ThinkingRaw = reasoning.Level, reasoning.Raw
		}
	}
	if session.ContextUsage == nil || session.ContextUsage.Size <= 0 {
		size := int64(0)
		if haveModel {
			size = md.ContextSize
		}
		if size <= 0 {
			size = d.ContextSize
		}
		if size > 0 {
			used := int64(0)
			if session.ContextUsage != nil && session.ContextUsage.Used > 0 {
				used = session.ContextUsage.Used
			}
			session.ContextUsage = &core.ContextUsage{Used: used, Size: size}
		}
	}
}

func findModelDefault(models []modelDefault, model, provider string) (modelDefault, bool) {
	if strings.TrimSpace(model) == "" {
		return modelDefault{}, false
	}
	var fallback modelDefault
	haveFallback := false
	for _, m := range models {
		if !strings.EqualFold(strings.TrimSpace(m.ID), strings.TrimSpace(model)) {
			continue
		}
		if provider == "" || m.Provider == "" || strings.EqualFold(m.Provider, provider) || strings.EqualFold(m.ProviderName, provider) {
			return m, true
		}
		if !haveFallback {
			fallback, haveFallback = m, true
		}
	}
	return fallback, haveFallback
}

func (a *Adapter) fillAgentDefaults(ctx context.Context, session *core.Session) {
	if session == nil {
		return
	}
	kind := agentKind(*session)
	if kind == "" {
		return
	}
	hasReasoning := session.ThinkingRaw != "" || session.ThinkingEffort != ""
	hasWindow := session.ContextUsage != nil && session.ContextUsage.Size > 0
	if session.Model != "" && hasReasoning && hasWindow {
		return
	}
	defaults, ok := a.loadAgentDefaults(ctx, session, kind)
	if !ok {
		return
	}
	applyAgentDefaults(session, defaults)
}

func (a *Adapter) loadAgentDefaults(ctx context.Context, session *core.Session, kind string) (agentDefaults, bool) {
	remote := !a.cfg.Local
	key := a.defaultsCacheKey(kind, *session, remote)
	a.defaultsMu.Lock()
	if entry, ok := a.defaultsCache[key]; ok && time.Since(entry.at) < agentDefaultsTTL {
		d := entry.defaults
		a.defaultsMu.Unlock()
		return d, true
	}
	a.defaultsMu.Unlock()

	var d agentDefaults
	var ok bool
	switch kind {
	case "pi":
		d, ok = a.piAgentDefaults(ctx, session, remote)
	case "codex":
		d, ok = a.codexAgentDefaults(ctx, session)
	case "claude":
		d, ok = a.claudeAgentDefaults(ctx, session, remote)
	}
	if !ok {
		return agentDefaults{}, false
	}
	a.defaultsMu.Lock()
	if a.defaultsCache == nil {
		a.defaultsCache = map[string]cachedAgentDefaults{}
	}
	a.defaultsCache[key] = cachedAgentDefaults{defaults: d, at: time.Now()}
	a.defaultsMu.Unlock()
	return d, true
}

func (a *Adapter) defaultsCacheKey(kind string, session core.Session, remote bool) string {
	dir := ""
	switch kind {
	case "pi":
		dir = history.PiAgentDir()
		if remote {
			dir = remotePiAgentDir(session)
		}
	case "codex":
		dir = localCodexHome()
		if remote {
			dir = remoteCodexHome(session)
		}
	case "claude":
		dir = localClaudeConfigDir()
		if remote {
			dir = remoteClaudeConfigDir(session)
		}
	}
	return kind + "|" + dir
}

type piSettingsFile struct {
	DefaultProvider      string            `json:"defaultProvider"`
	DefaultModel         string            `json:"defaultModel"`
	DefaultThinkingLevel string            `json:"defaultThinkingLevel"`
	ModelThinkingLevels  map[string]string `json:"modelThinkingLevels"`
}

func (a *Adapter) piAgentDefaults(ctx context.Context, session *core.Session, remote bool) (agentDefaults, bool) {
	dir := history.PiAgentDir()
	if remote {
		dir = remotePiAgentDir(*session)
	}
	var settings piSettingsFile
	if dir != "" {
		path := filepath.Join(dir, "settings.json")
		if remote {
			path = joinRemotePath(dir, "settings.json")
		}
		if data, err := a.readAgentFile(ctx, remote, path, 256<<10); err == nil {
			_ = json.Unmarshal(data, &settings)
		}
	}
	var models []history.PiModel
	if remote {
		var err error
		models, err = a.remotePiModels(ctx, *session)
		if err != nil {
			models = nil
		}
	} else {
		models = history.PiModels()
	}
	d := agentDefaults{
		Model:     strings.TrimSpace(settings.DefaultModel),
		Provider:  strings.TrimSpace(settings.DefaultProvider),
		Reasoning: core.ParseReasoning(settings.DefaultThinkingLevel),
	}
	thinkingFor := func(provider, model string) core.Reasoning {
		for _, key := range []string{provider + "/" + model, model} {
			if v := strings.TrimSpace(settings.ModelThinkingLevels[key]); v != "" {
				if r := core.ParseReasoning(v); r.Raw != "" {
					return r
				}
			}
		}
		return core.ParseReasoning(settings.DefaultThinkingLevel)
	}
	for _, m := range models {
		d.Models = append(d.Models, modelDefault{
			ID: m.ID, Provider: m.Provider, ProviderName: m.ProviderName,
			ContextSize: m.ContextWindow, Reasoning: thinkingFor(m.Provider, m.ID),
		})
	}
	if len(d.Models) == 0 && d.Model == "" && d.Reasoning.Raw == "" {
		return d, false
	}
	return d, true
}

func (a *Adapter) codexAgentDefaults(ctx context.Context, session *core.Session) (agentDefaults, bool) {
	cfg, entries, err := a.loadCodexCatalog(ctx, *session)
	if err != nil {
		return agentDefaults{}, false
	}
	defaultReasoning := core.ParseReasoning(cfg.ModelReasoningEffort)
	d := agentDefaults{
		Model: strings.TrimSpace(cfg.Model), Provider: strings.TrimSpace(cfg.ModelProvider),
		Reasoning: defaultReasoning,
	}
	for _, e := range entries {
		id := strings.TrimSpace(e.Slug)
		if id == "" {
			id = strings.TrimSpace(e.ID)
		}
		if id == "" {
			continue
		}
		r := core.ParseReasoning(e.DefaultReasoningLevel)
		if defaultReasoning.Raw != "" && strings.EqualFold(id, d.Model) {
			r = defaultReasoning
		}
		provider := d.Provider
		if provider == "" {
			provider = session.Provider
		}
		d.Models = append(d.Models, modelDefault{
			ID: id, Provider: provider, ContextSize: e.ContextWindow, Reasoning: r,
		})
	}
	if d.Model == "" && len(d.Models) == 0 && d.Reasoning.Raw == "" {
		return d, false
	}
	return d, true
}

type claudeSettingsFile struct {
	Model       string            `json:"model"`
	EffortLevel string            `json:"effortLevel"`
	Env         map[string]string `json:"env"`
}

func localClaudeConfigDir() string {
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); v != "" {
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
	return filepath.Join(home, ".claude")
}

func remoteClaudeConfigDir(session core.Session) string {
	if session.AgentSession == nil || session.AgentSession.Kind != "path" {
		return ""
	}
	p := strings.ReplaceAll(strings.TrimSpace(session.AgentSession.Value), `\`, "/")
	if i := strings.LastIndex(p, "/projects/"); i > 0 {
		return p[:i]
	}
	return ""
}

func (a *Adapter) claudeAgentDefaults(ctx context.Context, session *core.Session, remote bool) (agentDefaults, bool) {
	dir := localClaudeConfigDir()
	if remote {
		dir = remoteClaudeConfigDir(*session)
	}
	var settings claudeSettingsFile
	if dir != "" {
		path := filepath.Join(dir, "settings.json")
		if remote {
			path = joinRemotePath(dir, "settings.json")
		}
		if data, err := a.readAgentFile(ctx, remote, path, 256<<10); err == nil {
			_ = json.Unmarshal(data, &settings)
		}
	}
	model := strings.TrimSpace(settings.Model)
	if model == "" {
		model = strings.TrimSpace(settings.Env["ANTHROPIC_MODEL"])
	}
	effortRaw := strings.TrimSpace(settings.EffortLevel)
	if effortRaw == "" {
		effortRaw = strings.TrimSpace(settings.Env["CLAUDE_CODE_EFFORT_LEVEL"])
	}
	reasoning := core.ParseReasoning(effortRaw)
	if reasoning.Raw == "" {
		reasoning = core.Reasoning{Raw: "auto"}
	}
	window := history.ClaudeContextWindow(model)
	if window <= 0 {
		window = 200_000
	}
	d := agentDefaults{Model: model, Reasoning: reasoning, ContextSize: window}
	add := func(id string) {
		if id == "" {
			return
		}
		size := history.ClaudeContextWindow(id)
		if size <= 0 {
			size = window
		}
		d.Models = append(d.Models, modelDefault{ID: id, ContextSize: size, Reasoning: reasoning})
	}
	add(model)
	add(session.Model)
	return d, true
}
