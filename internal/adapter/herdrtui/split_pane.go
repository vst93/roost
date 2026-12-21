package herdrtui

import (
	"context"
	"errors"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// SplitPane cuts a pane in two, right or down, and returns the new pane's id.
//
// It is herdr's `pane.split`, which takes the pane to cut and one of two directions.
// There is no "left" or "up": a split is always from the pane you are in, so the new one
// is to its right or below it, and a person who wants the new pane on the left asks for
// the old one to be on the right afterwards. Adding those directions here would be a
// second vocabulary for the same two cuts.
//
// The new pane starts where the old one is: herdr resolves a split's directory from the
// pane it cuts, which is what a person splitting a shell expects — the new pane in the
// same repository, not in their home directory.
func (a *Adapter) SplitPane(ctx context.Context, s core.Session, direction adapter.SplitDirection) (string, error) {
	if s.ID == "" {
		return "", &adapter.NoSession{ID: s.ID}
	}
	p, err := a.rpc()
	if err != nil {
		return "", err
	}
	dir := "right"
	if direction == adapter.SplitDown {
		dir = "down"
	}
	params := map[string]any{
		"target_pane_id": s.ID,
		"direction":      dir,
		// The new pane takes the focus, because the reason to split is to work in the
		// new one. A split that left the focus where it was would look like nothing
		// happened.
		"focus": true,
	}
	var reply struct {
		Pane agentEntry `json:"pane"`
	}
	if err := p.call(ctx, "pane.split", params, &reply); err != nil {
		if methodUnavailable(err) {
			return "", &adapter.Unsupported{What: "herdr pane.split"}
		}
		return "", err
	}
	if reply.Pane.PaneID == "" {
		return "", errors.New("herdr returned no pane for the split")
	}
	a.invalidateLayoutCache()
	return reply.Pane.PaneID, nil
}
