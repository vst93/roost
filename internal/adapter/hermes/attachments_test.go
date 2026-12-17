package hermes

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestStructuredContentExtractsAttachments(t *testing.T) {
	raw := json.RawMessage(`[{"type":"text","text":"look"},{"type":"image","source":{"media_type":"image/png","data":"aGVsbG8="}},{"type":"file","name":"report.pdf","mime_type":"application/pdf","path":"/tmp/report.pdf"}]`)
	atts := contentAttachments(raw)
	if len(atts) != 2 || atts[0].Kind != core.AttachmentImage || !strings.HasPrefix(atts[0].URL, "data:image/png;base64,") || atts[1].Kind != core.AttachmentFile || atts[1].Path != "/tmp/report.pdf" {
		t.Fatalf("attachments = %+v", atts)
	}
	evs := eventsOf(messageRow{ID: 1, Role: "user", Content: json.RawMessage(`[{"type":"image","source":{"media_type":"image/png","data":"aGVsbG8="}}]`)})
	if len(evs) != 1 || len(evs[0].Attachments) != 1 || evs[0].Text != "" {
		t.Fatalf("image-only user event = %+v", evs)
	}
}
