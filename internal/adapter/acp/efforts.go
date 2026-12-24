package acp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// effortConfigOption finds the peer's reasoning depth select. ACP exposes it
// as the config option whose category (or id, on older peers) is
// "thought_level"; the choices are the levels the agent accepts.
func effortConfigOption(options []configOption) *configOption {
	for i := range options {
		o := &options[i]
		if strings.EqualFold(o.Category, "thought_level") || strings.EqualFold(o.Category, "reasoning_effort") ||
			strings.EqualFold(o.ID, "thought_level") || strings.EqualFold(o.ID, "reasoning_effort") ||
			strings.EqualFold(o.ID, "reasoning") || strings.EqualFold(o.ID, "effort") {
			return o
		}
	}
	return nil
}

// SupportsEfforts narrows the generic ACP effort manager to sessions whose
// peer advertised a thought-level select option.
func (a *Adapter) SupportsEfforts(session core.Session) bool {
	c, err := a.current()
	if err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[session.ID]
	return s != nil && effortConfigOption(s.config) != nil
}

// Efforts lists the reasoning depths the peer advertises for this session.
func (a *Adapter) Efforts(ctx context.Context, session core.Session) ([]core.EffortOption, error) {
	c, err := a.current()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[session.ID]
	if s == nil {
		return nil, &adapter.NoSession{ID: session.ID}
	}
	opt := effortConfigOption(s.config)
	if opt == nil {
		return nil, &adapter.Unsupported{What: "efforts"}
	}
	current := currentConfigString(opt.Current)
	choices := opt.selectChoices()
	out := make([]core.EffortOption, 0, len(choices)+1)
	foundCurrent := false
	for _, choice := range choices {
		if choice.Value == "" {
			continue
		}
		level := core.ParseReasoning(choice.Value).Level
		if choice.Value == current {
			foundCurrent = true
		}
		out = append(out, core.EffortOption{
			ID:      choice.Value,
			Level:   level,
			Name:    choice.Name,
			Current: choice.Value == current,
		})
	}
	if current != "" && !foundCurrent {
		out = append([]core.EffortOption{{
			ID: current, Level: core.ParseReasoning(current).Level, Current: true,
		}}, out...)
	}
	return out, nil
}

// SetEffort writes the session's reasoning depth config option, the same
// session/set_config_option path SetModel uses for the model select.
func (a *Adapter) SetEffort(ctx context.Context, session core.Session, effortID string) error {
	c, err := a.current()
	if err != nil {
		return err
	}
	c.mu.Lock()
	s := c.sessions[session.ID]
	if s == nil {
		c.mu.Unlock()
		return &adapter.NoSession{ID: session.ID}
	}
	opt := effortConfigOption(s.config)
	configID := "thought_level"
	if opt != nil && opt.ID != "" {
		configID = opt.ID
	}
	c.mu.Unlock()
	var reply struct {
		Config []configOption `json:"configOptions"`
	}
	err = c.wire.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": session.ID,
		"configId":  configID,
		"value":     effortID,
	}, &reply)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(reply.Config) > 0 {
		applySessionConfig(s, reply.Config)
	} else if opt != nil {
		// Older peers answer without the config table: reflect the write in
		// the option the window reads.
		if raw, mErr := json.Marshal(effortID); mErr == nil {
			opt.Current = raw
			s.info.ThinkingEffort = core.ParseReasoning(effortID).Level
			s.info.ThinkingRaw = effortID
		}
	}
	c.publishSessionInfo(s)
	return nil
}
