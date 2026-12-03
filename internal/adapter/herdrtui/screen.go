package herdrtui

import (
	"context"
	"fmt"

	"github.com/vst93/roost/internal/adapter"
)

func (a *Adapter) ReadScreen(ctx context.Context, paneID string) (adapter.Screen, error) {
	p, err := a.rpc()
	if err != nil {
		return adapter.Screen{}, err
	}
	var res struct {
		Read struct {
			Text      string `json:"text"`
			PaneID    string `json:"pane_id"`
			Workspace string `json:"workspace_id"`
			Tab       string `json:"tab_id"`
			Truncated bool   `json:"truncated"`
		} `json:"read"`
	}
	err = p.call(ctx, "pane.read", map[string]any{"pane_id": paneID, "source": "recent"}, &res)
	if methodUnavailable(err) {
		panes, err := listPanes(ctx, p)
		if err != nil {
			return adapter.Screen{}, err
		}
		workspace := ""
		for _, pane := range panes {
			if pane.PaneID == paneID {
				workspace = pane.WorkspaceID
				break
			}
		}
		if workspace == "" {
			return adapter.Screen{}, &adapter.NoSession{ID: paneID}
		}
		if err := p.call(ctx, "agent.read", map[string]any{"target": paneID, "source": "recent"}, &res); err != nil {
			return adapter.Screen{}, err
		}
		panes, err = listPanes(ctx, p)
		if err != nil {
			return adapter.Screen{}, err
		}
		for _, pane := range panes {
			if pane.PaneID == paneID && pane.WorkspaceID == workspace {
				res.Read.Workspace, res.Read.Tab = workspace, pane.TabID
				break
			}
		}
	} else if err != nil {
		return adapter.Screen{}, err
	}
	if res.Read.PaneID != paneID || res.Read.Workspace == "" {
		return adapter.Screen{}, fmt.Errorf("screen identity changed for pane %q", paneID)
	}
	return adapter.Screen{Target: paneID, Workspace: res.Read.Workspace, Tab: res.Read.Tab, Text: res.Read.Text, Truncated: res.Read.Truncated}, nil
}
