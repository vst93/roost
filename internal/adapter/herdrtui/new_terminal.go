package herdrtui

import (
	"context"
	"errors"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// CreateTerminal asks the connected Herdr instance to open a new tab. The
// instance resolves its configured default directory when cwd is omitted.
func (a *Adapter) CreateTerminal(ctx context.Context, from core.Session) (string, error) {
	p, err := a.rpc()
	if err != nil {
		return "", err
	}
	params := struct {
		Workspace string `json:"workspace_id,omitempty"`
		Cwd       string `json:"cwd,omitempty"`
		Focus     bool   `json:"focus"`
	}{Workspace: from.Workspace, Focus: true}
	if from.ID != "" {
		panes, err := listPanes(ctx, p)
		if err != nil {
			return "", err
		}
		found := false
		for _, pane := range panes {
			if pane.PaneID == from.ID && pane.WorkspaceID == from.Workspace && pane.TabID == from.Tab && pane.TerminalID == from.TerminalID {
				params.Cwd = firstNonEmpty(pane.Foreground, pane.Cwd)
				found = true
				break
			}
		}
		if !found {
			return "", &adapter.NoSession{ID: from.ID}
		}
	}
	var reply struct {
		Root agentEntry `json:"root_pane"`
	}
	if err := p.call(ctx, "tab.create", params, &reply); err != nil {
		if methodUnavailable(err) {
			return "", &adapter.Unsupported{What: "herdr tab.create"}
		}
		return "", err
	}
	if reply.Root.PaneID == "" {
		return "", errors.New("herdr returned no root pane for the new tab")
	}
	a.invalidateLayoutCache()
	return reply.Root.PaneID, nil
}
