package history

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestHistoryMapsImageAndFileAttachments(t *testing.T) {
	dir := t.TempDir()

	claude := filepath.Join(dir, "claude", "proj", "s.jsonl")
	write(t, claude, `{"type":"user","timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}}]}}`+"\n")
	evs, err := New(Config{Kind: Claude, Root: filepath.Join(dir, "claude")}).Transcript(context.Background(), claude, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || len(evs[0].Attachments) != 1 || evs[0].Attachments[0].Kind != core.AttachmentImage || !strings.HasPrefix(evs[0].Attachments[0].URL, "data:image/png;base64,") {
		t.Fatalf("claude attachments = %+v", evs)
	}

	codex := filepath.Join(dir, "codex", "2026", "01", "02", "rollout-a.jsonl")
	write(t, codex, `{"type":"response_item","timestamp":"2026-01-02T10:00:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"see"},{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="},{"type":"input_file","filename":"report.pdf","file_data":"data:application/pdf;base64,cGRm"}]}}`+"\n")
	evs, err = New(Config{Kind: Codex, Root: filepath.Join(dir, "codex")}).Transcript(context.Background(), codex, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || len(evs[0].Attachments) != 2 || evs[0].Attachments[1].Kind != core.AttachmentFile || evs[0].Attachments[1].Name != "report.pdf" {
		t.Fatalf("codex attachments = %+v", evs)
	}

	pi := filepath.Join(dir, "pi", "session.jsonl")
	write(t, pi, `{"type":"session","version":3}
{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"see"},{"type":"image","data":"aGVsbG8=","mimeType":"image/png"}]}}
`)
	evs, err = New(Config{Kind: Pi, Root: filepath.Join(dir, "pi")}).Transcript(context.Background(), pi, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || len(evs[0].Attachments) != 1 || evs[0].Attachments[0].MIME != "image/png" {
		t.Fatalf("pi attachments = %+v", evs)
	}

	dsh := filepath.Join(dir, "dsh", "bucket", "sess", "session.jsonl")
	write(t, dsh, `{"type":"session","version":2,"id":"sess","cwd":"/work/app"}
{"type":"user/message","time":1700000000002,"data":{"source":{"kind":"user"},"content":[{"type":"input_text","text":"see"},{"type":"image","data":"aGVsbG8=","mimeType":"image/png"}]}}
`)
	evs, err = New(Config{Kind: DSH, Root: filepath.Join(dir, "dsh")}).Transcript(context.Background(), dsh, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || len(evs[0].Attachments) != 1 || evs[0].Attachments[0].Kind != core.AttachmentImage {
		t.Fatalf("dsh attachments = %+v", evs)
	}
}
