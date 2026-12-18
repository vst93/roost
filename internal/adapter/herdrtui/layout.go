package herdrtui

import (
	"context"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Layout reads the geometry of the tab holding a pane through herdr's
// `pane.layout`. The rectangles are the runtime's own terminal cells, and every
// pane and split in the tab is listed with its place, which is what lets this
// window draw a split screen as the single screen the terminal has.
func (a *Adapter) Layout(ctx context.Context, s core.Session) (adapter.Layout, error) {
	if s.ID == "" {
		return adapter.Layout{}, &adapter.NoSession{ID: s.ID}
	}
	p, err := a.rpc()
	if err != nil {
		return adapter.Layout{}, err
	}
	type rect struct {
		X uint16 `json:"x"`
		Y uint16 `json:"y"`
		W uint16 `json:"width"`
		H uint16 `json:"height"`
	}
	var reply struct {
		Layout struct {
			WorkspaceID   string `json:"workspace_id"`
			TabID         string `json:"tab_id"`
			Zoomed        bool   `json:"zoomed"`
			FocusedPaneID string `json:"focused_pane_id"`
			Area          rect   `json:"area"`
			Panes         []struct {
				PaneID  string `json:"pane_id"`
				Focused bool   `json:"focused"`
				Rect    rect   `json:"rect"`
			} `json:"panes"`
			Splits []struct {
				ID        string  `json:"id"`
				Direction string  `json:"direction"`
				Ratio     float64 `json:"ratio"`
				Rect      rect    `json:"rect"`
			} `json:"splits"`
		} `json:"layout"`
	}
	if err := p.call(ctx, "pane.layout", map[string]any{"pane_id": s.ID}, &reply); err != nil {
		if methodUnavailable(err) {
			return adapter.Layout{}, &adapter.Unsupported{What: "herdr pane.layout"}
		}
		return adapter.Layout{}, err
	}
	if reply.Layout.TabID == "" && len(reply.Layout.Panes) == 0 {
		return adapter.Layout{}, &adapter.Unsupported{What: "herdr pane.layout"}
	}
	toRect := func(r rect) adapter.LayoutRect {
		return adapter.LayoutRect{X: int(r.X), Y: int(r.Y), W: int(r.W), H: int(r.H)}
	}
	out := adapter.Layout{
		Workspace:     reply.Layout.WorkspaceID,
		Tab:           reply.Layout.TabID,
		Zoomed:        reply.Layout.Zoomed,
		FocusedPaneID: reply.Layout.FocusedPaneID,
		Area:          toRect(reply.Layout.Area),
	}
	for _, pane := range reply.Layout.Panes {
		out.Panes = append(out.Panes, adapter.LayoutPane{ID: pane.PaneID, Rect: toRect(pane.Rect), Focused: pane.Focused})
	}
	for _, split := range reply.Layout.Splits {
		out.Splits = append(out.Splits, adapter.LayoutSplit{ID: split.ID, Direction: split.Direction, Ratio: split.Ratio, Rect: toRect(split.Rect)})
	}
	return out, nil
}
