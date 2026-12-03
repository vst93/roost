package herdrtui

import (
	"context"
	"errors"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func methodUnavailable(err error) bool {
	var rpc *rpcError
	return errors.As(err, &rpc) && (rpc.Code == "unknown_method" || rpc.Code == "method_not_found")
}

func listPanes(ctx context.Context, p *pool) ([]agentEntry, error) {
	var list struct{ Panes []agentEntry }
	err := p.call(ctx, "pane.list", struct{}{}, &list)
	if !methodUnavailable(err) {
		return list.Panes, err
	}
	var legacy struct{ Agents []agentEntry }
	err = p.call(ctx, "agent.list", struct{}{}, &legacy)
	return legacy.Agents, err
}

type inventoryLabel struct {
	Label string `json:"label"`
	Order int    `json:"number"`
}

func paneLabels(ctx context.Context, p *pool) (map[string]inventoryLabel, map[string]inventoryLabel, error) {
	var workspaces struct {
		Workspaces []struct {
			ID string `json:"workspace_id"`
			inventoryLabel
		}
	}
	var tabs struct {
		Tabs []struct {
			ID string `json:"tab_id"`
			inventoryLabel
		}
	}
	// Older herdr versions only expose the IDs on the agent list.
	if err := p.call(ctx, "workspace.list", struct{}{}, &workspaces); err != nil && !methodUnavailable(err) {
		return nil, nil, err
	}
	if err := p.call(ctx, "tab.list", struct{}{}, &tabs); err != nil && !methodUnavailable(err) {
		return nil, nil, err
	}
	ws, ts := map[string]inventoryLabel{}, map[string]inventoryLabel{}
	for _, w := range workspaces.Workspaces {
		ws[w.ID] = w.inventoryLabel
	}
	for _, t := range tabs.Tabs {
		ts[t.ID] = t.inventoryLabel
	}
	return ws, ts, nil
}

// SendTerminalInput sends a single explicit input to the existing pane.
func (a *Adapter) SendTerminalInput(ctx context.Context, s core.Session, text string) error {
	return a.SendTerminalKeys(ctx, s, text, "Enter")
}

func (a *Adapter) SendTerminalKeys(ctx context.Context, s core.Session, text string, keys ...string) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return err
	}
	for _, pane := range panes {
		if pane.PaneID == s.ID && pane.WorkspaceID == s.Workspace && pane.TabID == s.Tab && pane.TerminalID == s.TerminalID {
			return a.sendKeys(ctx, s.ID, text, keys...)
		}
	}
	return &adapter.NoSession{ID: s.ID}
}
