package herdrtui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// CloneSession starts a new workspace in the same directory as from and runs
// the same agent tool there. The header's New control uses it so a person can
// begin another conversation with the current pane's context in one click.
func (a *Adapter) CloneSession(ctx context.Context, from core.Session) (core.Session, error) {
	agent := strings.TrimSpace(from.Agent)
	if agent == "" {
		return core.Session{}, errors.New("herdr: this pane has no agent to start again")
	}
	p, err := a.rpc()
	if err != nil {
		return core.Session{}, err
	}
	params := map[string]any{"label": agent + " · Roost"}
	cwd := strings.TrimSpace(from.Cwd)
	if cwd != "" {
		if filepath.IsAbs(cwd) && a.localFilesystem() {
			if st, err := os.Stat(cwd); err == nil && st.IsDir() {
				params["cwd"] = cwd
			}
		} else if !a.localFilesystem() {
			params["cwd"] = cwd
		}
	}
	var created struct {
		Workspace struct {
			ID string `json:"workspace_id"`
		} `json:"workspace"`
		Root agentEntry `json:"root_pane"`
	}
	if err := p.call(ctx, "workspace.create", params, &created); err != nil {
		if methodUnavailable(err) {
			return core.Session{}, &adapter.Unsupported{What: "herdr workspace.create"}
		}
		return core.Session{}, err
	}
	if created.Workspace.ID == "" || created.Root.PaneID == "" || created.Root.TerminalID == "" {
		return core.Session{}, errors.New("herdr did not identify the new workspace and terminal")
	}
	start := map[string]any{
		"name":    fmt.Sprintf("roost-%s-%x", agent, time.Now().UnixNano()),
		"kind":    agent,
		"pane_id": created.Root.PaneID,
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := p.call(ctx, "agent.start", start, nil)
		if err == nil {
			break
		}
		var refused *rpcError
		if !errors.As(err, &refused) {
			return core.Session{}, err
		}
		if refused.Code != "agent_pane_busy" || time.Now().After(deadline) {
			if sameNewPane(ctx, p, created.Root, created.Workspace.ID, true) {
				_ = p.call(ctx, "workspace.close", map[string]string{"workspace_id": created.Workspace.ID}, nil)
			}
			if methodUnavailable(err) {
				return core.Session{}, &adapter.Unsupported{What: "herdr agent.start"}
			}
			return core.Session{}, err
		}
		select {
		case <-ctx.Done():
			return core.Session{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		// Herdr can report busy while the new pane's login shell starts.
		if !sameNewPane(ctx, p, created.Root, created.Workspace.ID, false) {
			return core.Session{}, err
		}
	}
	if err := p.call(ctx, "workspace.focus", map[string]string{"workspace_id": created.Workspace.ID}, nil); err != nil {
		return core.Session{}, err
	}
	a.invalidateLayoutCache()
	return core.Session{
		ID:         created.Root.PaneID,
		Source:     a.cfg.SourceID,
		Cwd:        cwd,
		Agent:      agent,
		Runtime:    "tui",
		Workspace:  created.Workspace.ID,
		Tab:        created.Root.TabID,
		TerminalID: created.Root.TerminalID,
		Status:     core.StatusIdle,
		Writable:   true,
		Updated:    time.Now(),
	}, nil
}
