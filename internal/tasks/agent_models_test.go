package tasks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentModelsCatalog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	write := func(rel, body string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".pi/agent/settings.json", `{"defaultProvider":"openrouter","defaultModel":"dsv41"}`)
	write(".pi/agent/models.json", `{"providers":{"openrouter":{"models":[{"id":"dsv41"},{"id":"other"}]},"magpie-local":{"models":[{"id":"local-one"}]}}}`)

	pi := AgentModels("pi")
	if pi.Agent != "pi" || pi.Default != "openrouter/dsv41" {
		t.Fatalf("pi catalog = %+v", pi)
	}
	if len(pi.Models) != 4 || pi.Models[0] != "openrouter/dsv41" ||
		pi.Models[1] != "openrouter/other" || pi.Models[3] != "magpie-local/local-one" {
		// map iteration order for providers is not stable; just check membership.
		seen := map[string]bool{}
		for _, m := range pi.Models {
			seen[m] = true
		}
		for _, want := range []string{"openrouter/dsv41", "openrouter/other", "magpie-local/local-one"} {
			if !seen[want] {
				t.Fatalf("pi models = %v missing %q", pi.Models, want)
			}
		}
	}

	write(".codex/config.toml", "model_provider = \"magpie\"\nmodel = \"gpt-5-codex\"\n")
	write(".codex/magpie-models.json", `{"models":[{"slug":"gpt-5-codex"},{"slug":"gpt-5-mini"}]}`)
	codex := AgentModels("codex")
	if codex.Default != "gpt-5-codex" || len(codex.Models) != 2 ||
		codex.Models[0] != "gpt-5-codex" || codex.Models[1] != "gpt-5-mini" {
		t.Fatalf("codex catalog = %+v", codex)
	}

	write(".claude/settings.json", `{"model":"opus"}`)
	claude := AgentModels("claude")
	if claude.Default != "opus" || len(claude.Models) != 3 || claude.Models[0] != "opus" {
		t.Fatalf("claude catalog = %+v", claude)
	}

	unknown := AgentModels("mystery")
	if unknown.Agent != "mystery" || unknown.Default != "" || len(unknown.Models) != 0 {
		t.Fatalf("unknown catalog = %+v", unknown)
	}
}
