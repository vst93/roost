package herdrtui

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/vst93/roost/internal/adapter"
)

var sgr = regexp.MustCompile(`\x1b\[[0-9:;]*m`)

func (a *Adapter) ReadScreen(ctx context.Context, paneID string) (adapter.Screen, error) {
	return a.readSnapshot(ctx, paneID, true)
}

func (a *Adapter) readSnapshot(ctx context.Context, paneID string, styled bool) (adapter.Screen, error) {
	p, err := a.rpc()
	if err != nil {
		return adapter.Screen{}, err
	}
	var res struct {
		Read struct {
			Format    string `json:"format"`
			Text      string `json:"text"`
			PaneID    string `json:"pane_id"`
			Workspace string `json:"workspace_id"`
			Tab       string `json:"tab_id"`
			Truncated bool   `json:"truncated"`
		} `json:"read"`
	}
	params := map[string]any{"pane_id": paneID, "source": "recent"}
	if styled {
		params["source"], params["format"], params["strip_ansi"], params["lines"] = "recent_unwrapped", "ansi", false, 400
	}
	err = p.call(ctx, "pane.read", params, &res)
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
	screen := adapter.Screen{Target: paneID, Workspace: res.Read.Workspace, Tab: res.Read.Tab, Text: res.Read.Text, Truncated: res.Read.Truncated}
	if res.Read.Format == "ansi" {
		scanner := OSC7501Scanner{}
		clean, reports := scanner.Feed([]byte(screen.Text))
		clean = append(clean, scanner.Flush()...)
		for _, report := range reports {
			a.handleOSC7501(paneID, report)
		}
		screen.ANSI = string(clean)
		screen.Text = strings.ReplaceAll(sgr.ReplaceAllString(string(clean), ""), "\r\n", "\n")
	}
	return screen, nil
}
