package herdrtui

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func writePiCatalog(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	catalog := `{
  "providers": {
    "p1": {
      "name": "Provider One",
      "models": [
        {"id": "m1", "name": "Model One", "reasoning": true,
         "thinkingLevelMap": {"off": null, "low": "low", "medium": null, "high": "high", "xhigh": "xhigh"}},
        {"id": "m2", "name": "Model Two", "reasoning": false}
      ]
    },
    "p2": {
      "models": [{"id": "m3", "name": "Model Three", "reasoning": true}]
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPiPaneListsModelsProvidersAndThinkingLevels(t *testing.T) {
	writePiCatalog(t)
	var prompts []string
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{{PaneID: "w1:p1", Agent: "pi"}}}
		case "agent.prompt":
			var p struct{ Text string }
			_ = json.Unmarshal(params, &p)
			prompts = append(prompts, p.Text)
			return map[string]any{"type": "agent_prompted"}
		}
		return map[string]any{}
	})
	a := New(Config{Socket: sock, Local: true})
	defer a.Close()
	session := core.Session{ID: "w1:p1", Agent: "pi", Model: "m1", Provider: "p1", ThinkingEffort: "high"}

	if !a.SupportsModels(session) {
		t.Fatal("a local Pi pane should be model-managed")
	}
	if a.SupportsModels(core.Session{ID: "w1:p1", Agent: "codex"}) {
		t.Error("a Codex pane cannot switch provider through roost")
	}
	remote := New(Config{Socket: sock})
	defer remote.Close()
	if remote.SupportsModels(session) {
		t.Error("a tunneled Pi pane's catalog is not this machine's")
	}

	models, err := a.Models(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("models = %+v, want 3", models)
	}
	if models[0].ID != "p1/m1" || models[0].Name != "Model One" || models[0].Provider != "Provider One" || !models[0].Current {
		t.Errorf("first model = %+v", models[0])
	}
	if models[1].ID != "p1/m2" || models[1].Current {
		t.Errorf("second model = %+v", models[1])
	}
	if models[2].ID != "p2/m3" || models[2].Provider != "p2" {
		t.Errorf("third model = %+v", models[2])
	}

	if err := a.SetModel(t.Context(), session, "p1/m2"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prompts, []string{"/model p1/m2"}) {
		t.Fatalf("prompts = %v, want /model p1/m2", prompts)
	}

	efforts, err := a.Efforts(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	var levels []string
	for _, opt := range efforts {
		levels = append(levels, opt.Level)
		if opt.Level == "high" && !opt.Current {
			t.Error("current depth high not marked")
		}
	}
	// pi's getSupportedThinkingLevels: null map entries remove levels, xhigh
	// and max exist only when the map names them.
	if !slices.Equal(levels, []string{"minimal", "low", "high", "xhigh"}) {
		t.Fatalf("efforts = %v", levels)
	}
	if err := a.SetEffort(t.Context(), session, "high"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prompts, []string{"/model p1/m2", "/thinking high"}) {
		t.Fatalf("prompts = %v, want /model then /thinking", prompts)
	}

	// A model without reasoning offers only off; no map on a reasoning model
	// offers off through high.
	noReason, _ := a.Efforts(t.Context(), core.Session{ID: "w1:p1", Agent: "pi", Model: "m2", Provider: "p1"})
	if len(noReason) != 1 || noReason[0].Level != core.ReasoningOff {
		t.Errorf("non-reasoning model efforts = %+v", noReason)
	}
	noMap, _ := a.Efforts(t.Context(), core.Session{ID: "w1:p1", Agent: "pi", Model: "m3", Provider: "p2"})
	levels = nil
	for _, opt := range noMap {
		levels = append(levels, opt.Level)
	}
	if !slices.Equal(levels, []string{"off", "minimal", "low", "medium", "high"}) {
		t.Errorf("unmapped model efforts = %v", levels)
	}
}

// A remote Pi pane reads its catalog from the host that runs it, so model and
// reasoning switching stay in the window like a local pane instead of forcing
// the terminal open.
func TestRemotePiPaneReadsCatalogThroughRemoteFileReader(t *testing.T) {
	var prompts []string
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{{
				PaneID: "w1:p1", Agent: "pi",
				AgentSession: sessionRef{Kind: "path", Value: "/home/remote/.pi/agent/sessions/--srv-app--/s.jsonl"},
			}}}
		case "agent.prompt":
			var p struct{ Text string }
			_ = json.Unmarshal(params, &p)
			prompts = append(prompts, p.Text)
			return map[string]any{"type": "agent_prompted"}
		}
		return map[string]any{}
	})
	catalog := `{"providers":{"p1":{"name":"Provider One","models":[{"id":"m1","name":"Model One","reasoning":true,"thinkingLevelMap":{"off":null,"low":"low","high":"high"}}]}}}`
	var fetchedPath string
	a := New(Config{
		Socket: sock,
		FetchFileTail: func(_ context.Context, path string, _ int64, dst io.Writer) (int64, int64, error) {
			fetchedPath = path
			_, _ = dst.Write([]byte(catalog))
			return int64(len(catalog)), 1, nil
		},
	})
	defer a.Close()
	session := core.Session{
		ID: "w1:p1", Agent: "pi", Model: "m1", Provider: "p1",
		AgentSession: &core.SessionRef{Kind: "path", Value: "/home/remote/.pi/agent/sessions/--srv-app--/s.jsonl"},
	}
	if !a.SupportsModels(session) {
		t.Fatal("a remote Pi pane with a catalog reader should be model-managed")
	}
	models, err := a.Models(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	if fetchedPath != "/home/remote/.pi/agent/models.json" {
		t.Fatalf("catalog path = %q", fetchedPath)
	}
	if len(models) != 1 || models[0].ID != "p1/m1" || models[0].Name != "Model One" || !models[0].Current {
		t.Fatalf("remote models = %+v", models)
	}
	if err := a.SetModel(t.Context(), session, "p1/m1"); err != nil {
		t.Fatal(err)
	}
	efforts, err := a.Efforts(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	foundHigh := false
	for _, opt := range efforts {
		if opt.Level == core.ReasoningHigh {
			foundHigh = true
		}
	}
	if !foundHigh {
		t.Fatalf("remote efforts = %+v", efforts)
	}
	if err := a.SetEffort(t.Context(), session, "high"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prompts, []string{"/model p1/m1", "/thinking high"}) {
		t.Fatalf("prompts = %v", prompts)
	}
	if Supports := a.SupportsModels(core.Session{ID: "w1:p1", Agent: "pi"}); Supports {
		t.Error("a remote Pi pane with no session path cannot locate its catalog")
	}
}
