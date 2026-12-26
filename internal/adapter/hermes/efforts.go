package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/vst93/roost/internal/core"
)

// hermesEfforts is the normalized reasoning vocabulary the gateway's
// /reasoning command accepts. Hermes has its own aliases for these; the window
// shows the normalized levels and sends the gateway's own word.
var hermesEfforts = []string{
	core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow,
	core.ReasoningMedium, core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax,
}

// Efforts lists the reasoning depths the gateway accepts for this session.
func (a *Adapter) Efforts(ctx context.Context, session core.Session) ([]core.EffortOption, error) {
	if _, err := a.conn(ctx); err != nil {
		return nil, err
	}
	current := core.ParseReasoning(session.ThinkingEffort)
	if current.Level == "" {
		current = core.ParseReasoning(session.ThinkingRaw)
	}
	out := make([]core.EffortOption, 0, len(hermesEfforts))
	for _, level := range hermesEfforts {
		out = append(out, core.EffortOption{ID: level, Level: level, Current: level == current.Level})
	}
	return out, nil
}

// SetEffort switches the live session's reasoning depth through config.set
// reasoning, the same RPC the gateway's own /reasoning command commits.
func (a *Adapter) SetEffort(ctx context.Context, session core.Session, effortID string) error {
	level := core.ParseReasoning(effortID).Level
	if level == "" {
		level = strings.ToLower(strings.TrimSpace(effortID))
	}
	if level == "" {
		return errors.New("unknown reasoning depth")
	}
	value := level
	if level == core.ReasoningOff {
		value = "none"
	}
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	s, err := a.attach(ctx, w, session.ID)
	if err != nil {
		return err
	}
	raw, err := s.call("config.set", func(runtime string) map[string]any {
		return map[string]any{
			"session_id": runtime,
			"key":        "reasoning",
			"value":      value,
		}
	})
	if err != nil {
		return err
	}
	var reply struct {
		ConfirmRequired bool   `json:"confirm_required"`
		ConfirmMessage  string `json:"confirm_message"`
		Warning         string `json:"warning"`
	}
	if json.Unmarshal(raw, &reply) == nil {
		if reply.ConfirmRequired {
			if reply.ConfirmMessage != "" {
				return errors.New(reply.ConfirmMessage)
			}
			return errors.New("this reasoning depth needs confirmation")
		}
		if reply.Warning != "" {
			return errors.New(reply.Warning)
		}
	}
	a.readUsage(ctx, fmt.Sprint(session.ID), true)
	return nil
}
