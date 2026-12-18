package herdrtui

import (
	"context"
	"errors"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

func isPiPane(session core.Session) bool {
	return strings.EqualFold(strings.TrimSpace(session.Agent), "pi")
}

// SupportsModels reports whether this connection can list and switch models
// for the session. Only a local Pi pane qualifies: its model catalog is the
// models.json on this machine and its TUI accepts "/model provider/id" as a
// typed command. Codex, Claude and DSH panes keep the agent's own picker in
// the terminal.
func (a *Adapter) SupportsModels(session core.Session) bool {
	return a.cfg.Local && isPiPane(session)
}

// Models lists the models the local Pi installation defines. Selecting one
// sends "/model provider/id" to the pane.
func (a *Adapter) Models(ctx context.Context, session core.Session) ([]core.ModelOption, error) {
	if !a.SupportsModels(session) {
		return nil, &adapter.Unsupported{What: "models"}
	}
	models := history.PiModels()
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

// SetModel switches a local Pi pane's model by typing the model reference its
// TUI resolves exactly (provider/id).
func (a *Adapter) SetModel(ctx context.Context, session core.Session, modelID string) error {
	if !a.SupportsModels(session) {
		return &adapter.Unsupported{What: "model switch"}
	}
	_, err := a.RunCommand(ctx, session, "model", modelID)
	return err
}

// SupportsEfforts reports whether this connection can list and switch the
// session's reasoning depth: a local Pi pane, through "/thinking <level>".
func (a *Adapter) SupportsEfforts(session core.Session) bool {
	return a.SupportsModels(session)
}

// Efforts lists the reasoning depths Pi offers for the session's model. Pi
// computes the list from the model's thinkingLevelMap; an unknown model falls
// back to the agent profile's standard vocabulary.
func (a *Adapter) Efforts(ctx context.Context, session core.Session) ([]core.EffortOption, error) {
	if !a.SupportsEfforts(session) {
		return nil, &adapter.Unsupported{What: "efforts"}
	}
	levels := piEffortLevels(session)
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

func piEffortLevels(session core.Session) []string {
	for _, m := range history.PiModels() {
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

// SetEffort switches a local Pi pane's reasoning depth with the agent's own
// /thinking command.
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
	_, err := a.RunCommand(ctx, session, "thinking", level)
	return err
}
