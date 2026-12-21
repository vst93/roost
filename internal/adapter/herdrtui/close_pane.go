package herdrtui

import (
	"context"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// CloseSession closes a pane in herdr.
//
// The request is `pane.close`, the finest level there is: whether the tab and the
// workspace go with it is herdr's own rule, and it has one — a tab with no panes
// goes, a workspace with no tabs goes. Asking for anything coarser would close
// things the person did not point at.
//
// herdr can refuse: closing the last pane of a worktree group asks for a
// confirmation first, and that refusal is reported as it is rather than retried into
// something else.
func (a *Adapter) CloseSession(ctx context.Context, s core.Session) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	if s.ID == "" {
		return &adapter.NoSession{ID: s.ID}
	}
	if err := p.call(ctx, "pane.close", map[string]any{"pane_id": s.ID}, nil); err != nil {
		if methodUnavailable(err) {
			return &adapter.Unsupported{What: "herdr pane.close"}
		}
		return err
	}
	a.invalidateLayoutCache()
	return nil
}
