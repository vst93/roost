package herdrtui

import (
	"context"
	"errors"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// CreateWorkspace asks herdr to open a new workspace: the level above a tab.
//
// This is herdr's own "new workspace" gesture, and it is a different request from
// CreateTerminal's tab.create. A workspace holds tabs; a person who wants somewhere
// new to work wants a workspace, and a client that gave them another tab in the
// workspace they were already in left them with no way to make one at all.
//
// The new workspace starts where the current one is: herdr resolves its configured
// default when no directory is given, and a person working in a repository expects
// the new workspace to be in that repository rather than in their home directory.
func (a *Adapter) CreateWorkspace(ctx context.Context, from core.Session) (string, error) {
	p, err := a.rpc()
	if err != nil {
		return "", err
	}
	params := map[string]any{"focus": true}
	if cwd := a.cwdOf(ctx, p, from); cwd != "" {
		params["cwd"] = cwd
	}
	var reply struct {
		Workspace struct {
			ID string `json:"workspace_id"`
		} `json:"workspace"`
		Root agentEntry `json:"root_pane"`
	}
	if err := p.call(ctx, "workspace.create", params, &reply); err != nil {
		if methodUnavailable(err) {
			return "", &adapter.Unsupported{What: "herdr workspace.create"}
		}
		return "", err
	}
	if reply.Root.PaneID == "" {
		return "", errors.New("herdr returned no root pane for the new workspace")
	}
	a.invalidateLayoutCache()
	return reply.Root.PaneID, nil
}

// cwdOf is where a new workspace should start: the directory the source pane is
// actually in, falling back to the one it was started in.
//
// The runtime's answer is preferred over the session's own field because a person
// who has cd'd somewhere in their terminal means that somewhere. A session whose
// pane the runtime no longer lists contributes nothing, which is not an error: the
// request can still be made without a directory.
func (a *Adapter) cwdOf(ctx context.Context, p *pool, from core.Session) string {
	if from.ID != "" {
		if panes, err := listPanes(ctx, p); err == nil {
			for _, pane := range panes {
				if pane.PaneID == from.ID {
					return firstNonEmpty(pane.Foreground, pane.Cwd)
				}
			}
		}
	}
	return from.Cwd
}
