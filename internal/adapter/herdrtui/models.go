package herdrtui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// agentKind normalizes the runtime's own agent name to the family whose
// model and reasoning controls this adapter knows how to drive.
func agentKind(session core.Session) string {
	switch strings.ToLower(strings.TrimSpace(session.Agent)) {
	case "pi", "pi-coding-agent", "pi coding agent":
		return "pi"
	case "codex", "openai-codex":
		return "codex"
	case "claude", "claude-code", "claude code":
		return "claude"
	}
	return ""
}

// SupportsModels reports whether this connection can list and switch models
// for the session. The check is per agent family rather than Pi alone: a Pi
// pane uses models.json, a Codex pane its configured model catalog, and a
// Claude pane Claude's own aliases. All switch by typing "/model <id>" into
// the pane, keeping the interaction in the window instead of the terminal.
// Agents whose runtime has no mid-session model switch stay unsupported and
// keep their own command.
func (a *Adapter) SupportsModels(session core.Session) bool {
	switch agentKind(session) {
	case "pi":
		if a.cfg.Local {
			return true
		}
		return a.hasRemoteFileReader() && remotePiModelsPath(session) != ""
	case "codex":
		if a.cfg.Local {
			return true
		}
		return a.hasRemoteFileReader() && remoteCodexHome(session) != ""
	case "claude":
		return true
	}
	return false
}

func (a *Adapter) hasRemoteFileReader() bool {
	return a.cfg.FetchFileTail != nil || a.cfg.FetchFile != nil || a.cfg.FetchFileMeta != nil
}

// remotePiAgentDir derives the Pi agent dir from the session file the pane
// reports (<agent dir>/sessions/<slug>/<file>.jsonl).
func remotePiAgentDir(session core.Session) string {
	if session.AgentSession == nil || session.AgentSession.Kind != "path" {
		return ""
	}
	p := strings.ReplaceAll(strings.TrimSpace(session.AgentSession.Value), "\\", "/")
	i := strings.LastIndex(p, "/sessions/")
	if i <= 0 {
		return ""
	}
	return p[:i]
}

func remotePiModelsPath(session core.Session) string {
	dir := remotePiAgentDir(session)
	if dir == "" {
		return ""
	}
	return joinRemotePath(dir, "models.json")
}

// readRemoteFile reads a file on the host that runs the runtime through the
// transport's existing remote file channel.
func (a *Adapter) readRemoteFile(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	if !a.hasRemoteFileReader() {
		return nil, &adapter.Unsupported{What: "remote file"}
	}
	var buf bytes.Buffer
	var err error
	if a.cfg.FetchFileTail != nil {
		_, _, err = a.cfg.FetchFileTail(ctx, path, maxBytes, &buf)
	} else if a.cfg.FetchFile != nil {
		_, _, _, err = a.cfg.FetchFile(ctx, path, 0, "", &buf)
	} else {
		_, _, _, err = a.cfg.FetchFileMeta(ctx, path, 0, "", -1, &buf)
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type remotePiCatalogEntry struct {
	models []history.PiModel
	at     time.Time
}

const remotePiCatalogTTL = 30 * time.Second

func (a *Adapter) remotePiModels(ctx context.Context, session core.Session) ([]history.PiModel, error) {
	catalogPath := remotePiModelsPath(session)
	if catalogPath == "" || !a.hasRemoteFileReader() {
		return nil, nil
	}
	a.modelCatMu.Lock()
	if entry, ok := a.modelCatCache[catalogPath]; ok && time.Since(entry.at) < remotePiCatalogTTL {
		models := append([]history.PiModel(nil), entry.models...)
		a.modelCatMu.Unlock()
		return models, nil
	}
	a.modelCatMu.Unlock()

	data, err := a.readRemoteFile(ctx, catalogPath, 1<<20)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	models := history.PiModelsFromJSON(data)
	a.modelCatMu.Lock()
	if a.modelCatCache == nil {
		a.modelCatCache = map[string]remotePiCatalogEntry{}
	}
	a.modelCatCache[catalogPath] = remotePiCatalogEntry{models: append([]history.PiModel(nil), models...), at: time.Now()}
	a.modelCatMu.Unlock()
	return models, nil
}

// Models lists the models the agent offers and which one is current.
// Selecting one sends "/model <id>" to the pane.
func (a *Adapter) Models(ctx context.Context, session core.Session) ([]core.ModelOption, error) {
	if !a.SupportsModels(session) {
		return nil, &adapter.Unsupported{What: "models"}
	}
	switch agentKind(session) {
	case "codex":
		return a.codexModelOptions(ctx, session)
	case "claude":
		return claudeModelOptions(session), nil
	}
	var models []history.PiModel
	if a.cfg.Local {
		models = history.PiModels()
	} else {
		var err error
		models, err = a.remotePiModels(ctx, session)
		if err != nil {
			return nil, err
		}
	}
	out := make([]core.ModelOption, 0, len(models)+1)
	seen := map[string]bool{}
	foundCurrent := false
	for _, m := range models {
		if m.Provider == "" || m.ID == "" {
			continue
		}
		id := m.Provider + "/" + m.ID
		if seen[id] {
			continue
		}
		seen[id] = true
		name := m.Name
		if name == "" {
			name = m.ID
		}
		provider := m.ProviderName
		if provider == "" {
			provider = m.Provider
		}
		current := strings.EqualFold(session.Model, m.ID) &&
			(session.Provider == "" || strings.EqualFold(session.Provider, m.Provider) || strings.EqualFold(session.Provider, m.ProviderName))
		if current {
			foundCurrent = true
		}
		out = append(out, core.ModelOption{
			ID: id, Name: name, Provider: provider, Current: current,
			ModelID: m.ID, ProviderID: m.Provider,
		})
	}
	// Keep the running route visible even when the catalog does not define it.
	if session.Model != "" && !foundCurrent {
		out = append([]core.ModelOption{{
			ID: session.Model, Name: session.Model, Provider: session.Provider, Current: true,
			ModelID: session.Model, ProviderID: session.Provider,
		}}, out...)
	}
	return out, nil
}

// SetModel switches the pane's model through the agent's own /model command.
func (a *Adapter) SetModel(ctx context.Context, session core.Session, modelID string) error {
	if !a.SupportsModels(session) {
		return &adapter.Unsupported{What: "model switch"}
	}
	_, err := a.RunCommand(ctx, session, "model", modelID)
	return err
}

// SupportsEfforts reports whether this connection can list and switch the
// session's reasoning depth. Pi offers "/thinking <level>" and Claude Code
// "/effort <level>"; agents with no mid-session depth command stay unsupported.
func (a *Adapter) SupportsEfforts(session core.Session) bool {
	switch agentKind(session) {
	case "pi":
		return a.SupportsModels(session)
	case "claude":
		return true
	}
	return false
}

// Efforts lists the reasoning depths the agent accepts for the session.
// Pi computes them from the model's thinkingLevelMap; Claude uses its model
// profile vocabulary.
func (a *Adapter) Efforts(ctx context.Context, session core.Session) ([]core.EffortOption, error) {
	if !a.SupportsEfforts(session) {
		return nil, &adapter.Unsupported{What: "efforts"}
	}
	var levels []string
	if agentKind(session) == "claude" {
		if p, ok := core.AgentProfileFor(session.Agent); ok && len(p.Efforts) > 0 {
			levels = p.Efforts
		} else {
			levels = []string{core.ReasoningLow, core.ReasoningMedium, core.ReasoningHigh}
		}
	} else {
		var models []history.PiModel
		if a.cfg.Local {
			models = history.PiModels()
		} else {
			var err error
			models, err = a.remotePiModels(ctx, session)
			if err != nil {
				return nil, err
			}
		}
		levels = piEffortLevels(models, session)
	}
	current := core.ParseReasoning(session.ThinkingEffort)
	if current.Level == "" {
		current = core.ParseReasoning(session.ThinkingRaw)
	}
	out := make([]core.EffortOption, 0, len(levels))
	for _, level := range levels {
		out = append(out, core.EffortOption{ID: level, Level: level, Current: level == current.Level})
	}
	return out, nil
}

func piEffortLevels(models []history.PiModel, session core.Session) []string {
	for _, m := range models {
		if m.ID == "" || !strings.EqualFold(m.ID, session.Model) {
			continue
		}
		if session.Provider != "" && !strings.EqualFold(m.Provider, session.Provider) && !strings.EqualFold(m.ProviderName, session.Provider) {
			continue
		}
		if len(m.ThinkingLevels) > 0 {
			return append([]string(nil), m.ThinkingLevels...)
		}
	}
	if p, ok := core.AgentProfileFor(session.Agent); ok && len(p.Efforts) > 0 {
		return p.Efforts
	}
	return []string{
		core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow,
		core.ReasoningMedium, core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax,
	}
}

// SetEffort switches the pane's reasoning depth with the agent's own command
// (/thinking for Pi, /effort for Claude Code).
func (a *Adapter) SetEffort(ctx context.Context, session core.Session, effortID string) error {
	if !a.SupportsEfforts(session) {
		return &adapter.Unsupported{What: "effort switch"}
	}
	level := core.ParseReasoning(effortID).Level
	if level == "" {
		level = strings.ToLower(strings.TrimSpace(effortID))
	}
	if level == "" {
		return errors.New("unknown reasoning depth")
	}
	name := "thinking"
	if agentKind(session) == "claude" {
		name = "effort"
	}
	_, err := a.RunCommand(ctx, session, name, level)
	return err
}
