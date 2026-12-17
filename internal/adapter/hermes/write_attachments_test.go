package hermes

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestHermesSendStagesAttachmentsAndUsesTheRuntimeCatalog(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var submitText, imageB64, attachedPath string
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		switch method {
		case "session.resume":
			return map[string]any{"session_id": "rt1", "stored_session_id": "s1", "execution_generation": 1}
		case "image.attach_bytes":
			mu.Lock()
			imageB64, _ = params["content_base64"].(string)
			mu.Unlock()
			return map[string]any{"attached": true, "path": "/tmp/upload.png", "count": 1}
		case "file.attach":
			mu.Lock()
			attachedPath, _ = params["path"].(string)
			mu.Unlock()
			return map[string]any{"attached": true, "ref_text": "@file:notes.txt"}
		case "prompt.submit":
			mu.Lock()
			submitText, _ = params["text"].(string)
			mu.Unlock()
			return map[string]any{"status": "streaming"}
		case "commands.catalog":
			return map[string]any{
				"pairs": [][]string{{"/compact", "Compact the conversation"}, {"/model", "Choose a model"}},
				"canon": map[string]string{"compress": "compact"},
			}
		case "model.options":
			return map[string]any{
				"providers": []map[string]any{
					{"slug": "acme", "name": "Acme", "is_current": true, "models": []any{"model-a", "model-b"}},
				},
				"model": "model-a", "provider": "acme",
			}
		case "config.set":
			return map[string]any{"key": "model", "value": "model-b"}
		case "session.stats", "session.info":
			return map[string]any{"model": "model-b", "provider": "acme"}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)
	ctx := context.Background()
	if err := a.Send(ctx, core.SendRequest{
		Session: "s1", Text: "see",
		Attachments: []core.Attachment{
			{Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png", Data: []byte("png-bytes")},
			{Kind: core.AttachmentFile, Name: "notes.txt", Path: file},
		},
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if imageB64 == "" || attachedPath != file || !strings.Contains(submitText, "@file:notes.txt") {
		t.Fatalf("staged image=%q path=%q submit=%q", imageB64, attachedPath, submitText)
	}
	mu.Unlock()
	if g.count("image.attach_bytes") != 1 || g.count("file.attach") != 1 || g.count("prompt.submit") != 1 {
		t.Fatalf("calls = image %d file %d submit %d", g.count("image.attach_bytes"), g.count("file.attach"), g.count("prompt.submit"))
	}

	cmds, err := a.Commands(ctx, core.Session{ID: "s1"})
	if err != nil || len(cmds) != 2 || len(cmds[0].Aliases) != 1 || cmds[0].Aliases[0] != "compress" {
		t.Fatalf("commands = %+v err=%v", cmds, err)
	}
	models, err := a.Models(ctx, core.Session{ID: "s1"})
	if err != nil || len(models) != 2 || !models[0].Current || models[1].Current {
		t.Fatalf("models = %+v err=%v", models, err)
	}
	if err := a.SetModel(ctx, core.Session{ID: "s1"}, "model-b"); err != nil {
		t.Fatal(err)
	}
	if g.count("config.set") != 1 {
		t.Fatalf("config.set calls = %d", g.count("config.set"))
	}
}
