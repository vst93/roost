package history

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vst93/roost/internal/core"
)

// attachmentsFromContent reads the file and image blocks every one of these
// agents stores in a message body. The text flattening above deliberately
// keeps its short placeholders for tool output; this returns the real rows the
// transcript draws beside the message.
func attachmentsFromContent(v any) []core.Attachment {
	if m, ok := v.(map[string]any); ok {
		if inner, ok := m["content"]; ok {
			return attachmentsFromContent(inner)
		}
		if inner, ok := m["output"]; ok {
			return attachmentsFromContent(inner)
		}
		return nil
	}
	blocks, _ := v.([]any)
	var out []core.Attachment
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block == nil {
			continue
		}
		typ, _ := block["type"].(string)
		switch typ {
		case "image", "input_image", "image_url", "local_image":
			if att, ok := historyImageAttachment(block); ok {
				out = append(out, att)
			}
		case "file", "input_file", "resource_link", "resource", "document":
			if att, ok := historyFileAttachment(block); ok {
				out = append(out, att)
			}
		}
	}
	return out
}

func historyImageAttachment(block map[string]any) (core.Attachment, bool) {
	att := core.Attachment{Kind: core.AttachmentImage}
	att.Name, _ = block["name"].(string)
	if att.Name == "" {
		att.Name, _ = block["filename"].(string)
	}
	att.MIME, _ = block["mimeType"].(string)
	if att.MIME == "" {
		att.MIME, _ = block["mime_type"].(string)
	}
	if att.MIME == "" {
		att.MIME, _ = block["media_type"].(string)
	}
	if path, _ := block["path"].(string); path != "" {
		att.Path = path
	}
	if u, _ := block["url"].(string); u != "" {
		att.URL = u
	}
	if s, _ := block["image_url"].(string); s != "" && att.URL == "" {
		att.URL = s
	} else if obj, _ := block["image_url"].(map[string]any); obj != nil && att.URL == "" {
		att.URL, _ = obj["url"].(string)
	}
	if src, _ := block["source"].(map[string]any); src != nil {
		if att.MIME == "" {
			att.MIME, _ = src["media_type"].(string)
			if att.MIME == "" {
				att.MIME, _ = src["mime_type"].(string)
			}
		}
		if data, _ := src["data"].(string); data != "" {
			mime := att.MIME
			if mime == "" {
				mime = "image/png"
			}
			att.URL = "data:" + mime + ";base64," + data
		} else if u, _ := src["url"].(string); u != "" && att.URL == "" {
			att.URL = u
		}
	}
	if data, _ := block["data"].(string); data != "" && att.URL == "" && att.Path == "" {
		mime := att.MIME
		if mime == "" {
			mime = "image/png"
		}
		att.URL = "data:" + mime + ";base64," + data
	}
	if att.MIME == "" && strings.HasPrefix(att.URL, "data:") {
		if i := strings.IndexByte(att.URL, ';'); i > 5 {
			att.MIME = att.URL[5:i]
		}
	}
	if att.URL == "" && att.Path == "" {
		return core.Attachment{}, false
	}
	if att.Name == "" {
		if att.Path != "" {
			att.Name = filepath.Base(att.Path)
		} else {
			att.Name = "image"
		}
	}
	return att, true
}

func historyFileAttachment(block map[string]any) (core.Attachment, bool) {
	att := core.Attachment{Kind: core.AttachmentFile}
	att.Name, _ = block["name"].(string)
	if att.Name == "" {
		att.Name, _ = block["filename"].(string)
	}
	att.MIME, _ = block["mimeType"].(string)
	if att.MIME == "" {
		att.MIME, _ = block["mime_type"].(string)
	}
	if path, _ := block["path"].(string); path != "" {
		att.Path = path
	}
	if u, _ := block["url"].(string); u != "" {
		att.URL = u
	}
	if s, _ := block["file_url"].(string); s != "" && att.URL == "" {
		att.URL = s
	}
	if s, _ := block["file_data"].(string); s != "" && att.URL == "" {
		att.URL = s
	}
	if uri, _ := block["uri"].(string); uri != "" {
		if p := historyFileURI(uri); p != "" {
			att.Path = p
		} else {
			att.URL = uri
		}
	}
	if res, _ := block["resource"].(map[string]any); res != nil {
		if uri, _ := res["uri"].(string); uri != "" {
			if p := historyFileURI(uri); p != "" {
				att.Path = p
			} else {
				att.URL = uri
			}
		}
	}
	if f, _ := block["file"].(map[string]any); f != nil {
		if att.Name == "" {
			att.Name, _ = f["filename"].(string)
			if att.Name == "" {
				att.Name, _ = f["name"].(string)
			}
		}
		if att.Path == "" {
			att.Path, _ = f["path"].(string)
		}
		if att.URL == "" {
			att.URL, _ = f["file_data"].(string)
		}
	}
	if att.URL == "" && att.Path == "" {
		return core.Attachment{}, false
	}
	if att.Name == "" {
		if att.Path != "" {
			att.Name = filepath.Base(att.Path)
		} else {
			att.Name = "file"
		}
	}
	return att, true
}

func historyFileURI(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return ""
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func attachToLast(out []core.Event, atts []core.Attachment) []core.Event {
	if len(atts) == 0 {
		return out
	}
	if len(out) > 0 {
		out[len(out)-1].Attachments = append(out[len(out)-1].Attachments, atts...)
		return out
	}
	return out
}

func hasTextOrAttachments(text string, atts []core.Attachment) bool {
	return strings.TrimSpace(text) != "" || len(atts) > 0
}
