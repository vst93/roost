package herdrtui

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The layout read carries herdr's own geometry: the area, every pane and split
// with its rectangle, and which pane is focused.
func TestLayoutReadsPaneGeometry(t *testing.T) {
	sock := fakeHerdrSocket(t, func(method string, raw json.RawMessage) any {
		if method != "pane.layout" {
			return nil
		}
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["pane_id"] != "w1:p1" {
			t.Errorf("pane.layout asked for %v, want w1:p1", p["pane_id"])
		}
		return map[string]any{"layout": map[string]any{
			"workspace_id":    "w1",
			"tab_id":          "w1:t1",
			"zoomed":          false,
			"area":            map[string]any{"x": 0, "y": 0, "width": 100, "height": 40},
			"focused_pane_id": "w1:p1",
			"panes": []map[string]any{
				{"pane_id": "w1:p1", "focused": true, "rect": map[string]any{"x": 0, "y": 0, "width": 50, "height": 40}},
				{"pane_id": "w1:p2", "focused": false, "rect": map[string]any{"x": 50, "y": 0, "width": 50, "height": 40}},
			},
			"splits": []map[string]any{
				{"id": "s1", "direction": "right", "ratio": 0.5, "rect": map[string]any{"x": 0, "y": 0, "width": 100, "height": 40}},
			},
		}}
	})
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	layout, err := a.Layout(context.Background(), core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:t1"})
	if err != nil {
		t.Fatalf("layout: %v", err)
	}
	if layout.Tab != "w1:t1" || layout.FocusedPaneID != "w1:p1" || layout.Zoomed {
		t.Errorf("layout header = %+v", layout)
	}
	if layout.Area.W != 100 || layout.Area.H != 40 {
		t.Errorf("area = %+v, want 100x40", layout.Area)
	}
	if len(layout.Panes) != 2 || layout.Panes[1].ID != "w1:p2" || layout.Panes[1].Rect.X != 50 {
		t.Errorf("panes = %+v", layout.Panes)
	}
	if len(layout.Splits) != 1 || layout.Splits[0].Direction != "right" || layout.Splits[0].Ratio != 0.5 {
		t.Errorf("splits = %+v", layout.Splits)
	}
}

// Moving a split divider sends herdr's pane.resize with the pane, direction and
// ratio delta, and reads back the tab's new geometry.
func TestResizeSplitSendsPaneResizeAndReadsLayout(t *testing.T) {
	var params map[string]any
	sock := fakeHerdrSocket(t, func(method string, raw json.RawMessage) any {
		if method != "pane.resize" {
			return nil
		}
		_ = json.Unmarshal(raw, &params)
		return map[string]any{"resize": map[string]any{
			"changed": true,
			"layout": map[string]any{
				"workspace_id":    "w1",
				"tab_id":          "w1:t1",
				"zoomed":          false,
				"area":            map[string]any{"x": 0, "y": 0, "width": 100, "height": 40},
				"focused_pane_id": "w1:p1",
				"panes": []map[string]any{
					{"pane_id": "w1:p1", "focused": true, "rect": map[string]any{"x": 0, "y": 0, "width": 60, "height": 40}},
					{"pane_id": "w1:p2", "focused": false, "rect": map[string]any{"x": 60, "y": 0, "width": 40, "height": 40}},
				},
				"splits": []map[string]any{
					{"id": "s1", "direction": "right", "ratio": 0.6, "rect": map[string]any{"x": 0, "y": 0, "width": 100, "height": 40}},
				},
			},
		}}
	})
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	layout, err := a.ResizeSplit(context.Background(), core.Session{ID: "w1:p1"}, adapter.SplitResizeRight, 0.1)
	if err != nil {
		t.Fatalf("resize: %v", err)
	}
	if params["pane_id"] != "w1:p1" || params["direction"] != "right" || params["amount"] != 0.1 {
		t.Errorf("pane.resize params = %v", params)
	}
	if len(layout.Panes) != 2 || layout.Panes[0].Rect.W != 60 || len(layout.Splits) != 1 || layout.Splits[0].Ratio != 0.6 {
		t.Errorf("layout = %+v", layout)
	}
}

// A runtime without pane.layout answers Unsupported rather than an empty layout.
func TestLayoutUnsupportedOnOlderRuntime(t *testing.T) {
	sock := fakeHerdrSocket(t, func(method string, raw json.RawMessage) any {
		return map[string]any{"error": map[string]any{"code": "unknown_method", "message": "no pane.layout"}}
	})
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	_, err := a.Layout(context.Background(), core.Session{ID: "w1:p1"})
	if err == nil {
		t.Fatal("an unsupported layout read succeeded")
	}
	var unsupported *adapter.Unsupported
	if !errors.As(err, &unsupported) {
		t.Errorf("error = %v, want Unsupported", err)
	}
}
