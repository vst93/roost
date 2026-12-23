package herdrtui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestCloneSessionStartsSameAgentToolInCurrentDirectory(t *testing.T) {
	cwd := t.TempDir()
	var workspaceParams map[string]any
	var startParams map[string]any
	var focused string
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "workspace.create":
			_ = json.Unmarshal(params, &workspaceParams)
			return map[string]any{
				"workspace": map[string]any{"workspace_id": "w9"},
				"root_pane": map[string]any{"pane_id": "w9:p1", "tab_id": "w9:t1", "terminal_id": "term9"},
			}
		case "agent.start":
			_ = json.Unmarshal(params, &startParams)
			return map[string]any{}
		case "workspace.focus":
			var p struct {
				WorkspaceID string `json:"workspace_id"`
			}
			_ = json.Unmarshal(params, &p)
			focused = p.WorkspaceID
			return map[string]any{}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "herdr"})
	defer a.Close()
	created, err := a.CloneSession(t.Context(), core.Session{ID: "w1:p2", Cwd: cwd, Agent: "pi"})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "w9:p1" || created.Agent != "pi" || created.Cwd != cwd || created.Workspace != "w9" {
		t.Fatalf("created = %+v", created)
	}
	if workspaceParams["cwd"] != cwd {
		t.Errorf("workspace cwd = %v, want %q", workspaceParams["cwd"], cwd)
	}
	if startParams["kind"] != "pi" || startParams["pane_id"] != "w9:p1" {
		t.Errorf("agent.start params = %+v", startParams)
	}
	if _, hasArgs := startParams["args"]; hasArgs {
		t.Errorf("clone should let the agent start natively, got args %v", startParams["args"])
	}
	if focused != "w9" {
		t.Errorf("focused workspace = %q", focused)
	}
}

func TestCloneSessionRefusesAPaneWithoutAnAgent(t *testing.T) {
	a := New(Config{Socket: fakeHerdrSocket(t, nil), SourceID: "herdr"})
	defer a.Close()
	if _, err := a.CloneSession(t.Context(), core.Session{ID: "w1:p1"}); err == nil {
		t.Fatal("a shell pane was cloned as an agent session")
	}
}

func TestSendUploadsAttachmentsForRemoteAgent(t *testing.T) {
	local := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(local, []byte("png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	var uploadedName string
	var uploadedData []byte
	prompts := make(chan string, 1)
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		switch method {
		case "agent.prompt":
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(params, &p)
			prompts <- p.Text
			return map[string]any{"type": "agent_prompted"}
		}
		return nil
	})
	a := New(Config{
		Socket: sock, SourceID: "herdr",
		Upload: func(_ context.Context, name string, data []byte) (string, error) {
			uploadedName, uploadedData = name, data
			return "/tmp/roost-uploads-1000/roost-abc-" + name, nil
		},
	})
	defer a.Close()
	err := a.Send(t.Context(), core.SendRequest{
		Session: "w1:p2", Text: "look at this",
		Attachments: []core.Attachment{{Kind: core.AttachmentImage, Name: "shot.png", Path: local}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if uploadedName != "shot.png" || string(uploadedData) != "png-bytes" {
		t.Fatalf("uploaded %q %q", uploadedName, uploadedData)
	}
	promptText := <-prompts
	if !strings.Contains(promptText, "/tmp/roost-uploads-1000/roost-abc-shot.png") {
		t.Fatalf("prompt = %q, want the uploaded path", promptText)
	}
	if strings.Contains(promptText, local) {
		t.Fatalf("prompt leaked the local path: %q", promptText)
	}
}
