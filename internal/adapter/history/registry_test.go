package history

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestAgentCatalogListsFocusAgentsAndAliases(t *testing.T) {
	want := map[core.SourceKind]string{
		core.KindPi:     "Pi",
		core.KindCodex:  "Codex",
		core.KindClaude: "Claude Code",
		core.KindDSH:    "DSH",
	}
	got := map[core.SourceKind]string{}
	for _, info := range Agents() {
		got[info.SourceKind] = info.Label
	}
	for kind, label := range want {
		if got[kind] != label {
			t.Errorf("catalog %s label = %q, want %q", kind, got[kind], label)
		}
		if historyKind, ok := KindForSourceKind(kind); !ok || AgentLabel(historyKind) != label {
			t.Errorf("KindForSourceKind(%s) = %v/%v", kind, historyKind, ok)
		}
	}
	for alias, wantKind := range map[string]Kind{
		"dsh":              DSH,
		"deepseek":         DSH,
		"deepseek-harness": DSH,
		"codex":            Codex,
		"openai-codex":     Codex,
		"claude-code":      Claude,
		"pi-coding-agent":  Pi,
	} {
		if got, ok := AgentKind(alias); !ok || got != wantKind {
			t.Errorf("AgentKind(%q) = %v/%v, want %v", alias, got, ok, wantKind)
		}
	}
}
