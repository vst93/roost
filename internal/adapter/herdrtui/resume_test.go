package herdrtui

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func TestOpenSavedSessionUsesNativeArgumentsAndReusesPane(t *testing.T) {
	const id = "01a1a587-19e0-7452-9593-323db642c877"
	cwd := t.TempDir()
	path := filepath.Join(cwd, "agent session's file.jsonl")
	for _, tc := range []struct {
		kind core.SourceKind
		args []string
	}{
		{core.KindPi, []string{"--session", path}},
		{core.KindCodex, []string{"resume", id}},
		{core.KindClaude, []string{"--resume", id}},
		{core.KindDSH, []string{"--backend=dsh", "--resume", id}},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			var launched bool
			sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, method)
				switch method {
				case "pane.list":
					if !launched {
						return map[string]any{"panes": []agentEntry{}}
					}
					return map[string]any{"panes": []agentEntry{{PaneID: "w9:p1", Agent: string(tc.kind),
						AgentSession: sessionRef{Agent: string(tc.kind), Source: "herdr:" + string(tc.kind), Kind: "id", Value: id}}}}
				case "workspace.create":
					var p struct{ Cwd string }
					_ = json.Unmarshal(params, &p)
					if p.Cwd != cwd {
						t.Errorf("workspace cwd = %q", p.Cwd)
					}
					return map[string]any{"workspace": map[string]string{"workspace_id": "w9"}, "root_pane": agentEntry{PaneID: "w9:p1", TerminalID: "t1"}}
				case "agent.start":
					var p struct {
						Kind   core.SourceKind
						PaneID string `json:"pane_id"`
						Args   []string
					}
					_ = json.Unmarshal(params, &p)
					if p.Kind != tc.kind || p.PaneID != "w9:p1" || !slices.Equal(p.Args, tc.args) {
						t.Errorf("agent.start args = %+v", p)
					}
					launched = true
				case "agent.focus":
					var p struct{ Target string }
					_ = json.Unmarshal(params, &p)
					if p.Target != "w9:p1" {
						t.Errorf("focus target = %q", p.Target)
					}
				}
				return struct{}{}
			})
			a := New(Config{Socket: sock})
			defer a.Close()
			for range 2 {
				pane, err := a.OpenSavedSession(t.Context(), adapter.SavedSession{Kind: tc.kind, ID: id, Path: path, Cwd: cwd})
				if err != nil {
					t.Fatal(err)
				}
				// The caller needs the pane to follow the conversation there.
				if pane.PaneID != "w9:p1" || pane.Empty() {
					t.Errorf("resumed pane = %+v, want w9:p1", pane)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if want := []string{"pane.list", "workspace.create", "agent.start", "workspace.focus", "pane.list", "agent.focus"}; !slices.Equal(calls, want) {
				t.Errorf("methods = %v, want %v", calls, want)
			}
		})
	}
}
