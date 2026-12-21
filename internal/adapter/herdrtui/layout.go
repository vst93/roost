package herdrtui

import (
	"context"
	"time"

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
	if layout, ok := a.cachedLayoutFor(s); ok {
		return layout, nil
	}
	p, err := a.rpc()
	if err != nil {
		return adapter.Layout{}, err
	}
	var reply struct {
		Layout layoutSnapshot `json:"layout"`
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
	layout := reply.Layout.adapterLayout()
	a.rememberLayout(s, layout)
	return layout, nil
}

func layoutCacheKey(s core.Session) string {
	if s.Tab != "" {
		return s.Workspace + "\x00" + s.Tab
	}
	return "pane\x00" + s.ID
}

func (a *Adapter) cachedLayoutFor(s core.Session) (adapter.Layout, bool) {
	a.layoutMu.Lock()
	defer a.layoutMu.Unlock()
	entry, ok := a.layouts[layoutCacheKey(s)]
	if !ok || time.Since(entry.at) >= layoutCacheTTL {
		return adapter.Layout{}, false
	}
	return entry.layout, true
}

func (a *Adapter) rememberLayout(s core.Session, layout adapter.Layout) {
	a.layoutMu.Lock()
	if a.layouts == nil {
		a.layouts = map[string]cachedLayout{}
	}
	entry := cachedLayout{layout: layout, at: time.Now()}
	a.layouts[layoutCacheKey(s)] = entry
	for _, pane := range layout.Panes {
		a.layouts[layoutCacheKey(core.Session{Workspace: layout.Workspace, Tab: layout.Tab, ID: pane.ID})] = entry
	}
	a.layoutMu.Unlock()
}

func (a *Adapter) invalidateLayoutCache() {
	a.layoutMu.Lock()
	a.layouts = nil
	a.layoutMu.Unlock()
}

// ResizeSplit moves the divider beside a pane through herdr's `pane.resize`.
// The direction is the side the pane grows toward and amount is the fraction of
// the split's area it takes from its neighbour; the returned layout is the
// runtime's own geometry after the change.
func (a *Adapter) ResizeSplit(ctx context.Context, s core.Session, direction adapter.SplitResizeDirection, amount float64) (adapter.Layout, error) {
	if s.ID == "" {
		return adapter.Layout{}, &adapter.NoSession{ID: s.ID}
	}
	p, err := a.rpc()
	if err != nil {
		return adapter.Layout{}, err
	}
	dir := "right"
	switch direction {
	case adapter.SplitResizeLeft:
		dir = "left"
	case adapter.SplitResizeUp:
		dir = "up"
	case adapter.SplitResizeDown:
		dir = "down"
	}
	var reply struct {
		Resize struct {
			Changed bool           `json:"changed"`
			Layout  layoutSnapshot `json:"layout"`
		} `json:"resize"`
	}
	if err := p.call(ctx, "pane.resize", map[string]any{
		"pane_id":   s.ID,
		"direction": dir,
		"amount":    amount,
	}, &reply); err != nil {
		if methodUnavailable(err) {
			return adapter.Layout{}, &adapter.Unsupported{What: "herdr pane.resize"}
		}
		return adapter.Layout{}, err
	}
	if reply.Resize.Layout.TabID == "" && len(reply.Resize.Layout.Panes) == 0 {
		return adapter.Layout{}, &adapter.Unsupported{What: "herdr pane.resize"}
	}
	layout := reply.Resize.Layout.adapterLayout()
	a.invalidateLayoutCache()
	a.rememberLayout(s, layout)
	return layout, nil
}

type layoutRect struct {
	X uint16 `json:"x"`
	Y uint16 `json:"y"`
	W uint16 `json:"width"`
	H uint16 `json:"height"`
}

type layoutSnapshot struct {
	WorkspaceID   string     `json:"workspace_id"`
	TabID         string     `json:"tab_id"`
	Zoomed        bool       `json:"zoomed"`
	FocusedPaneID string     `json:"focused_pane_id"`
	Area          layoutRect `json:"area"`
	Panes         []struct {
		PaneID  string     `json:"pane_id"`
		Focused bool       `json:"focused"`
		Rect    layoutRect `json:"rect"`
	} `json:"panes"`
	Splits []struct {
		ID        string     `json:"id"`
		Direction string     `json:"direction"`
		Ratio     float64    `json:"ratio"`
		Rect      layoutRect `json:"rect"`
	} `json:"splits"`
}

func (l layoutSnapshot) adapterLayout() adapter.Layout {
	toRect := func(r layoutRect) adapter.LayoutRect {
		return adapter.LayoutRect{X: int(r.X), Y: int(r.Y), W: int(r.W), H: int(r.H)}
	}
	out := adapter.Layout{
		Workspace:     l.WorkspaceID,
		Tab:           l.TabID,
		Zoomed:        l.Zoomed,
		FocusedPaneID: l.FocusedPaneID,
		Area:          toRect(l.Area),
	}
	for _, pane := range l.Panes {
		out.Panes = append(out.Panes, adapter.LayoutPane{ID: pane.PaneID, Rect: toRect(pane.Rect), Focused: pane.Focused})
	}
	for _, split := range l.Splits {
		out.Splits = append(out.Splits, adapter.LayoutSplit{ID: split.ID, Direction: split.Direction, Ratio: split.Ratio, Rect: toRect(split.Rect)})
	}
	return out
}
