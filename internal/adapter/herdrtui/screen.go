package herdrtui

import (
	"context"
	"fmt"

	"github.com/vst93/roost/internal/adapter"
)

// ReadScreen uses the same existing agent.list/agent.read protocol as List and
// readPane, but never consults the agent's transcript file.
func (a *Adapter) ReadScreen(ctx context.Context, paneID string) (adapter.Screen, error) {
	p, err := a.rpc()
	if err != nil {
		return adapter.Screen{}, err
	}
	var list struct {
		Agents []agentEntry `json:"agents"`
	}
	if err := p.call(ctx, "agent.list", struct{}{}, &list); err != nil {
		return adapter.Screen{}, err
	}
	workspace := ""
	for _, entry := range list.Agents {
		if entry.PaneID == paneID {
			workspace = entry.WorkspaceID
			break
		}
	}
	if workspace == "" {
		return adapter.Screen{}, &adapter.NoSession{ID: paneID, Err: fmt.Errorf("pane is missing or its workspace is unavailable")}
	}
	var res struct {
		Read struct {
			Text      string `json:"text"`
			PaneID    string `json:"pane_id"`
			Truncated bool   `json:"truncated"`
		} `json:"read"`
	}
	if err := p.call(ctx, "agent.read", map[string]any{"target": paneID, "source": "recent"}, &res); err != nil {
		return adapter.Screen{}, err
	}
	if res.Read.PaneID != paneID {
		return adapter.Screen{}, fmt.Errorf("screen target mismatch: requested %q, got %q", paneID, res.Read.PaneID)
	}
	// Reject a pane moved/removed while reading. This is a consistency check,
	// not a server-side lease; the view remains an explicitly timed snapshot.
	list.Agents = nil
	if err := p.call(ctx, "agent.list", struct{}{}, &list); err != nil {
		return adapter.Screen{}, err
	}
	for _, entry := range list.Agents {
		if entry.PaneID == paneID && entry.WorkspaceID == workspace {
			return adapter.Screen{Target: paneID, Workspace: workspace, Text: res.Read.Text, Truncated: res.Read.Truncated}, nil
		}
	}
	return adapter.Screen{}, fmt.Errorf("pane %q changed workspace or disappeared during screen read", paneID)
}
