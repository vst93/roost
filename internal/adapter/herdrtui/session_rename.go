package herdrtui

import (
	"context"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// RenameSession sets or clears the manual label herdr shows for a pane.
//
// herdr owns the label: `pane.rename` takes the pane id and a label, or null to
// clear it so the pane falls back to its terminal title. A person renaming a row
// in roost is naming the same pane in herdr, not writing a second local title.
func (a *Adapter) RenameSession(ctx context.Context, s core.Session, title string) error {
	if s.ID == "" {
		return &adapter.NoSession{ID: s.ID}
	}
	p, err := a.rpc()
	if err != nil {
		return err
	}
	params := map[string]any{"pane_id": s.ID}
	if strings.TrimSpace(title) == "" {
		params["label"] = nil
	} else {
		params["label"] = strings.TrimSpace(title)
	}
	if err := p.call(ctx, "pane.rename", params, nil); err != nil {
		if methodUnavailable(err) {
			return &adapter.Unsupported{What: "herdr pane.rename"}
		}
		return err
	}
	return nil
}
