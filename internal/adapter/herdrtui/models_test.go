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
	if a.SupportsModels(core.Session{ID: "w1:p1", Agent: "dsh"}) {
		t.Error("a DSH pane has no mid-session model catalog here")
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

func TestCodexPaneReadsConfiguredCatalog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	writeFile := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("config.toml", "model_catalog_json = \"custom.json\"\n")
	writeFile("custom.json", `{"models":[{"slug":"gpt-x","display_name":"GPT X","visibility":"list","supported_reasoning_levels":[{"effort":"high"}]},{"slug":"gpt-y","display_name":"GPT Y","visibility":"list"}]}`)
	var prompts []string
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{{PaneID: "w1:p1", Agent: "codex"}}}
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
	session := core.Session{ID: "w1:p1", Agent: "codex", Model: "gpt-x", Provider: "openai"}
	if !a.SupportsModels(session) {
		t.Fatal("a local Codex pane with a catalog should be model-managed")
	}
	if a.SupportsEfforts(session) {
		t.Error("Codex has no mid-session effort command in this adapter")
	}
	models, err := a.Models(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "gpt-x" || models[0].Name != "GPT X" || !models[0].Current || models[1].ID != "gpt-y" || models[1].Current {
		t.Fatalf("codex models = %+v", models)
	}
	if err := a.SetModel(t.Context(), session, "gpt-y"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prompts, []string{"/model gpt-y"}) {
		t.Fatalf("prompts = %v", prompts)
	}
}

func TestRemoteCodexPaneReadsCatalogThroughRemoteFileReader(t *testing.T) {
	var fetched []string
	catalog := `{"models":[{"slug":"gpt-x","display_name":"GPT X"},{"slug":"gpt-y","display_name":"GPT Y"}]}`
	a := New(Config{
		Socket: "/nonexistent",
		FetchFileTail: func(_ context.Context, path string, _ int64, dst io.Writer) (int64, int64, error) {
			fetched = append(fetched, path)
			switch path {
			case "/home/r/.codex/config.toml":
				body := "model_catalog_json = \"/home/r/.codex/custom.json\"\n"
				_, _ = dst.Write([]byte(body))
				return int64(len(body)), 1, nil
			case "/home/r/.codex/custom.json":
				_, _ = dst.Write([]byte(catalog))
				return int64(len(catalog)), 1, nil
			}
			return 0, 0, os.ErrNotExist
		},
	})
	session := core.Session{
		ID: "w1:p2", Agent: "codex", Model: "gpt-x", Provider: "openai",
		AgentSession: &core.SessionRef{Kind: "path", Value: "/home/r/.codex/sessions/2026/12/01/rollout-x.jsonl"},
	}
	if !a.SupportsModels(session) {
		t.Fatal("a remote Codex pane with a catalog reader should be model-managed")
	}
	models, err := a.Models(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "gpt-x" || !models[0].Current {
		t.Fatalf("remote codex models = %+v", models)
	}
	if !slices.Contains(fetched, "/home/r/.codex/config.toml") || !slices.Contains(fetched, "/home/r/.codex/custom.json") {
		t.Fatalf("fetched paths = %v", fetched)
	}
}

func TestClaudePaneListsAliasesAndUsesEffortCommand(t *testing.T) {
	var prompts []string
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{{PaneID: "w1:p1", Agent: "claude"}}}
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
	session := core.Session{ID: "w1:p1", Agent: "claude", Model: "claude-sonnet-4-5"}
	if !a.SupportsModels(session) || !a.SupportsEfforts(session) {
		t.Fatal("Claude should support mid-session model and effort commands")
	}
	models, err := a.Models(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	foundSonnet, foundOpus := false, false
	for _, m := range models {
		if m.ID == "sonnet" && m.Current {
			foundSonnet = true
		}
		if m.ID == "opus" {
			foundOpus = true
		}
	}
	if !foundSonnet || !foundOpus {
		t.Fatalf("claude models = %+v", models)
	}
	if err := a.SetModel(t.Context(), session, "opus"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetEffort(t.Context(), session, "high"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prompts, []string{"/model opus", "/effort high"}) {
		t.Fatalf("prompts = %v", prompts)
	}
}

func listFreshPane(t *testing.T, agent string, cfg Config) core.Session {
	t.Helper()
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{{PaneID: "w1:p1", Agent: agent, Cwd: "/tmp/new"}}}
		}
		return map[string]any{}
	})
	cfg.Socket = sock
	cfg.Local = true
	a := New(cfg)
	defer a.Close()
	ss, err := a.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("panes = %+v", ss)
	}
	return ss[0]
}

func TestFreshPiPaneUsesConfiguredDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"defaultProvider":"magpie-local","defaultModel":"group/dsv41","defaultThinkingLevel":"high"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog := `{"providers":{"magpie-local":{"name":"Magpie","models":[{"id":"group/dsv41","name":"DSv41","contextWindow":200000,"reasoning":true,"thinkingLevelMap":{"high":"high"}}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
	s := listFreshPane(t, "pi", Config{})
	if s.Model != "group/dsv41" || s.Provider != "magpie-local" || s.ThinkingEffort != core.ReasoningHigh ||
		s.ContextUsage == nil || s.ContextUsage.Size != 200000 || s.ContextUsage.Used != 0 {
		t.Fatalf("fresh Pi session = model %q provider %q effort %q context %+v", s.Model, s.Provider, s.ThinkingEffort, s.ContextUsage)
	}
}

func TestFreshCodexPaneUsesConfigAndCatalogDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.toml", "model = \"group/zzz\"\nmodel_provider = \"magpie\"\nmodel_reasoning_effort = \"high\"\nmodel_catalog_json = \"custom.json\"\n")
	write("custom.json", `{"models":[{"slug":"group/zzz","display_name":"zzz","context_window":1048576,"default_reasoning_level":"medium"}]}`)
	s := listFreshPane(t, "codex", Config{})
	if s.Model != "group/zzz" || s.Provider != "magpie" || s.ThinkingEffort != core.ReasoningHigh ||
		s.ContextUsage == nil || s.ContextUsage.Size != 1048576 || s.ContextUsage.Used != 0 {
		t.Fatalf("fresh Codex session = model %q provider %q effort %q context %+v", s.Model, s.Provider, s.ThinkingEffort, s.ContextUsage)
	}
}

func TestFreshClaudePaneUsesSettingsDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"model":"claude-sonnet-4-5","effortLevel":"high"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := listFreshPane(t, "claude", Config{})
	if s.Model != "claude-sonnet-4-5" || s.ThinkingEffort != core.ReasoningHigh ||
		s.ContextUsage == nil || s.ContextUsage.Size != 200000 || s.ContextUsage.Used != 0 {
		t.Fatalf("fresh Claude session = model %q effort %q context %+v", s.Model, s.ThinkingEffort, s.ContextUsage)
	}
}
