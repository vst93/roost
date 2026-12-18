package herdrtui

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestNewTerminalFollowsPaneDirectoryAndKeepsWorkspace(t *testing.T) {
	cwd := t.TempDir()
	pane := agentEntry{PaneID: "w4:p2", WorkspaceID: "w4", TabID: "w4:t1", TerminalID: "t9",
		Agent: "pi", Cwd: cwd, Foreground: cwd, AgentSession: sessionRef{Kind: "path", Value: filepath.Join(cwd, "s.jsonl")}}
	var created map[string]any
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{pane}}
		case "tab.create":
			if err := json.Unmarshal(params, &created); err != nil {
				t.Error(err)
			}
			return map[string]any{"root_pane": agentEntry{PaneID: "w4:p3"}}
		}
		return struct{}{}
	})
	a := New(Config{Socket: sock})
	defer a.Close()
	from := core.Session{ID: "w4:p2", Workspace: "w4", Tab: "w4:t1", TerminalID: "t9", Agent: "pi"}
	id, err := a.CreateTerminal(t.Context(), from)
	if err != nil || id != "w4:p3" {
		t.Fatalf("CreateTerminal = %q, %v", id, err)
	}
	if created["cwd"] != cwd || created["workspace_id"] != "w4" || created["focus"] != true {
		t.Fatalf("tab.create params = %v", created)
	}
	// A pane that vanished must not silently start a terminal somewhere else.
	if _, err := a.CreateTerminal(t.Context(), core.Session{ID: "w4:p9", Workspace: "w4"}); err == nil {
		t.Fatal("a missing source pane created a tab")
	}
}

func TestNewTerminalWithoutPaneUsesWorkspaceDefault(t *testing.T) {
	var created map[string]any
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		if method == "tab.create" {
			_ = json.Unmarshal(params, &created)
			return map[string]any{"root_pane": agentEntry{PaneID: "w2:p1"}}
		}
		return struct{}{}
	})
	a := New(Config{Socket: sock})
	defer a.Close()
	if _, err := a.CreateTerminal(t.Context(), core.Session{Workspace: "w2"}); err != nil {
		t.Fatal(err)
	}
	if _, hasCwd := created["cwd"]; hasCwd || created["workspace_id"] != "w2" {
		t.Fatalf("an unknown directory must defer to herdr's default: %v", created)
	}
}

func TestPiContextNeedsTheCurrentSessionFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	pane := agentEntry{Agent: "pi", AgentSession: sessionRef{Kind: "path", Value: path}, Tokens: map[string]string{
		"roost_pi_session": piSessionToken(path), "roost_pi_used": "42000", "roost_pi_size": "100000",
		"roost_pi_model": "gpt-5.4", "roost_pi_provider": "openai-codex", "roost_pi_effort": "xhigh",
	}}
	var s core.Session
	applyAgentContext(&s, pane)
	if s.ContextUsage == nil || *s.ContextUsage != (core.ContextUsage{Used: 42000, Size: 100000}) ||
		s.Model != "gpt-5.4" || s.Provider != "openai-codex" {
		t.Fatalf("context = %+v / %s / %s", s.ContextUsage, s.Model, s.Provider)
	}
	// pi reports its thinking level as its own word ("off" … "max"); it is
	// normalised here so the composer's metadata line is comparable with the
	// other runtimes'.
	if s.ThinkingEffort != core.ReasoningXHigh || s.ThinkingRaw != "xhigh" {
		t.Fatalf("thinking depth = %q / %q, want xhigh / xhigh", s.ThinkingEffort, s.ThinkingRaw)
	}
	stale := pane
	stale.AgentSession.Value = filepath.Join(filepath.Dir(path), "other.jsonl")
	var old core.Session
	applyAgentContext(&old, stale)
	if old.ContextUsage != nil || old.Model != "" {
		t.Fatalf("a stale report described another session: %+v", old)
	}
	// A pane whose herdr integration is absent still reports through the
	// extension, and there is no reference to contradict it.
	untracked := agentEntry{Agent: "pi", Tokens: pane.Tokens}
	var loose core.Session
	applyAgentContext(&loose, untracked)
	if loose.ContextUsage == nil || *loose.ContextUsage != (core.ContextUsage{Used: 42000, Size: 100000}) {
		t.Fatalf("an untracked pane lost its reading: %+v", loose.ContextUsage)
	}
	missing := agentEntry{Agent: "pi", AgentSession: pane.AgentSession}
	var silent core.Session
	applyAgentContext(&silent, missing)
	if silent.ContextUsage != nil {
		t.Fatal("a pane with no report received a context reading")
	}
}

func TestCommandsUseTheAgentVocabulary(t *testing.T) {
	var sent []string
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []agentEntry{{PaneID: "w1:p1", Agent: "claude"}}}
		case "agent.prompt":
			var p struct{ Text string }
			_ = json.Unmarshal(params, &p)
			sent = append(sent, p.Text)
		}
		return struct{}{}
	})
	a := New(Config{Socket: sock})
	defer a.Close()
	if _, err := a.RunCommand(t.Context(), core.Session{ID: "w1:p1", Agent: "claude"}, "new", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunCommand(t.Context(), core.Session{ID: "w1:p1", Agent: "claude"}, "model", "opus"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{"/clear", "/model opus"}) {
		t.Fatalf("commands = %v", sent)
	}
	if _, err := a.RunCommand(t.Context(), core.Session{ID: "w1:p1", Agent: "claude"}, "compact", ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{"/clear", "/model opus", "/compact"}) {
		t.Fatalf("commands = %v", sent)
	}
}
