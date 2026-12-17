package herdrtui

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type reorderCall struct {
	method string
	params map[string]any
}

// A drop reaches herdr with the pane's neighbour resolved to its tab: the list
// row names a pane, while tab.move takes the tab holding it.
func TestReorderCallsHerdrForPaneNeighbour(t *testing.T) {
	calls := make(chan reorderCall, 4)
	sock := fakeHerdrSocket(t, func(method string, raw json.RawMessage) any {
		switch method {
		case "workspace.list":
			return map[string]any{"workspaces": []map[string]any{
				{"workspace_id": "w1", "number": 1},
				{"workspace_id": "w2", "number": 2},
			}}
		case "tab.list":
			return map[string]any{"tabs": []map[string]any{
				{"tab_id": "w1:t1", "workspace_id": "w1", "number": 1},
				{"tab_id": "w1:t2", "workspace_id": "w1", "number": 2},
				{"tab_id": "w2:t1", "workspace_id": "w2", "number": 1},
			}}
		case "pane.list":
			return map[string]any{"panes": []map[string]any{
				{"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1"},
				{"pane_id": "w1:p2", "workspace_id": "w1", "tab_id": "w1:t2"},
				{"pane_id": "w2:p1", "workspace_id": "w2", "tab_id": "w2:t1"},
			}}
		case "tab.move", "workspace.move":
			var p map[string]any
			_ = json.Unmarshal(raw, &p)
			calls <- reorderCall{method, p}
			return map[string]any{"type": "ok"}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	s := core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:t1"}
	if err := a.Reorder(context.Background(), adapter.ReorderRequest{Session: s, Before: "w1:p2"}); err != nil {
		t.Fatalf("reorder within workspace: %v", err)
	}
	got := <-calls
	if got.method != "tab.move" || got.params["tab_id"] != "w1:t1" || got.params["insert_index"] != float64(1) {
		t.Errorf("pane neighbour called %s %v, want tab.move w1:t1 at 1", got.method, got.params)
	}
	if err := a.Reorder(context.Background(), adapter.ReorderRequest{Session: s, Before: "w2:p1"}); err != nil {
		t.Fatalf("reorder across workspaces: %v", err)
	}
	got = <-calls
	if got.method != "workspace.move" || got.params["workspace_id"] != "w1" || got.params["insert_index"] != float64(1) {
		t.Errorf("cross-workspace neighbour called %s %v, want workspace.move w1 at 1", got.method, got.params)
	}
	if err := a.Reorder(context.Background(), adapter.ReorderRequest{Session: s, Before: "", WithinWorkspace: true}); err != nil {
		t.Fatalf("reorder to end of workspace: %v", err)
	}
	got = <-calls
	if got.method != "tab.move" || got.params["tab_id"] != "w1:t1" || got.params["insert_index"] != float64(2) {
		t.Errorf("end of workspace called %s %v, want tab.move w1:t1 at 2", got.method, got.params)
	}
}
