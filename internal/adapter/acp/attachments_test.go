package acp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestPromptBlocksCarryImagesAndFileLinks(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocks, err := promptBlocks("look", []core.Attachment{
		{Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png", Data: []byte("png")},
		{Kind: core.AttachmentFile, Name: "notes.txt", Path: file},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 3 || blocks[1]["type"] != "image" || blocks[1]["mimeType"] != "image/png" || blocks[2]["type"] != "resource_link" {
		t.Fatalf("blocks = %+v", blocks)
	}
	blocks, err = promptBlocks("look", []core.Attachment{{Kind: core.AttachmentImage, Name: "shot.png", Path: file}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if blocks[1]["type"] != "text" || !strings.Contains(blocks[1]["text"].(string), file) {
		t.Fatalf("non-image peer fallback = %+v", blocks)
	}
}

func TestContentAttachmentReadsImageAndResourceLink(t *testing.T) {
	att, ok := contentAttachment(content{Type: "image", MIMEType: "image/png", Data: "aGVsbG8="})
	if !ok || att.Kind != core.AttachmentImage || !strings.HasPrefix(att.URL, "data:image/png;base64,") {
		t.Fatalf("image attachment = %+v ok=%v", att, ok)
	}
	att, ok = contentAttachment(content{Type: "resource_link", URI: "file:///tmp/notes.txt", Name: "notes.txt"})
	if !ok || att.Kind != core.AttachmentFile || att.Path != filepath.FromSlash("/tmp/notes.txt") {
		t.Fatalf("resource link = %+v ok=%v", att, ok)
	}
}

func TestModelConfigOptionsExposeChoices(t *testing.T) {
	opts := []configOption{{ID: "model", Category: "model", Current: []byte(`"model-b"`), Options: []byte(`[{"value":"model-a","name":"Model A"},{"value":"model-b","name":"Model B"}]`)}}
	if opt := modelConfigOption(opts); opt == nil || len(opt.selectChoices()) != 2 {
		t.Fatalf("model option = %+v", opt)
	}
}

func TestEffortConfigOptionsExposeChoices(t *testing.T) {
	opts := []configOption{
		{ID: "speed", Category: "speed", Current: []byte(`"fast"`), Options: []byte(`[{"value":"fast"}]`)},
		{ID: "thought_level", Category: "thought_level", Current: []byte(`"high"`),
			Options: []byte(`[{"value":"low","name":"Low"},{"value":"high","name":"High"}]`)},
	}
	opt := effortConfigOption(opts)
	if opt == nil || len(opt.selectChoices()) != 2 {
		t.Fatalf("effort option = %+v", opt)
	}
	if got := currentConfigString(opt.Current); got != "high" {
		t.Fatalf("current effort = %q, want high", got)
	}
}
