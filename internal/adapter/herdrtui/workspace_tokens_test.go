package herdrtui

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestListWorkspaceTokens(t *testing.T) {
	path := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1",
				"agent": "pi", "agent_status": "idle", "cwd": "/tmp/work",
			}}}
		case "workspace.list":
			return map[string]any{"workspaces": []map[string]any{{
				"workspace_id": "w1", "label": "renamed", "number": 1,
				"tokens": map[string]any{core.WorkspaceTokenTask: "tk_1"},
			}}}
		case "tab.list":
			return map[string]any{"tabs": []map[string]any{{
				"tab_id": "w1:t1", "label": "main", "number": 1,
			}}}
		}
		return nil
	})
	a := New(Config{Socket: path, SourceID: "tui"})
	defer a.Close()
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	if got := sessions[0].WorkspaceTokens[core.WorkspaceTokenTask]; got != "tk_1" {
		t.Fatalf("workspace token = %q, want task id tk_1", got)
	}
	if !sessions[0].IsTaskWorkspace() {
		t.Fatal("workspace marked by herdr metadata is not recognized as a task workspace")
	}
}
