package acp

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vst93/roost/internal/core"
)

const maxACPAttachmentBytes = 20 << 20

func commandInputHint(input *struct {
	Hint string `json:"hint"`
}) string {
	if input == nil {
		return ""
	}
	return input.Hint
}

func contentAttachment(block content) (core.Attachment, bool) {
	switch block.Type {
	case "image":
		if block.Data == "" && block.URI == "" {
			return core.Attachment{}, false
		}
		att := core.Attachment{
			Kind: core.AttachmentImage,
			Name: firstNonEmpty(block.Name, "image"),
			MIME: block.MIMEType,
		}
		if att.MIME == "" {
			att.MIME = "image/png"
		}
		if block.URI != "" {
			att.URL = block.URI
		} else {
			att.URL = "data:" + att.MIME + ";base64," + block.Data
		}
		return att, true
	case "resource_link":
		if block.URI == "" {
			return core.Attachment{}, false
		}
		att := core.Attachment{Kind: core.AttachmentFile, Name: firstNonEmpty(block.Name, "file"), MIME: block.MIMEType}
		if path := fileURIPath(block.URI); path != "" {
			att.Path = path
			if att.Name == "file" || att.Name == "" {
				att.Name = filepath.Base(path)
			}
		} else {
			att.URL = block.URI
		}
		return att, true
	case "resource":
		if block.Resource == nil {
			return core.Attachment{}, false
		}
		if path := fileURIPath(block.Resource.URI); path != "" {
			return core.Attachment{Kind: core.AttachmentFile, Name: filepath.Base(path), Path: path}, true
		}
		if block.Resource.URI != "" {
			return core.Attachment{Kind: core.AttachmentFile, Name: firstNonEmpty(block.Name, "file"), URL: block.Resource.URI}, true
		}
	}
	return core.Attachment{}, false
}

func fileURIPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if p == "" {
		return ""
	}
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func fileURI(path string) string {
	slash := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

func promptBlocks(text string, attachments []core.Attachment, acceptsImages bool) ([]map[string]any, error) {
	blocks := make([]map[string]any, 0, len(attachments)+1)
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, att := range attachments {
		if att.IsImage() {
			data, err := acpAttachmentBytes(att)
			if err == nil && len(data) > 0 && acceptsImages {
				mime := att.MIME
				if mime == "" {
					mime = "image/png"
				}
				blocks = append(blocks, map[string]any{
					"type":     "image",
					"mimeType": mime,
					"data":     base64.StdEncoding.EncodeToString(data),
				})
				continue
			}
			if att.Path != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": "@" + att.Path})
			} else {
				name := att.Name
				if name == "" {
					name = "image"
				}
				blocks = append(blocks, map[string]any{"type": "text", "text": "[Image: " + name + "]"})
			}
			continue
		}
		name := att.Name
		if name == "" && att.Path != "" {
			name = filepath.Base(att.Path)
		}
		if name == "" {
			name = "file"
		}
		if att.Path != "" {
			blocks = append(blocks, map[string]any{
				"type": "resource_link",
				"uri":  fileURI(att.Path),
				"name": name,
			})
		} else {
			blocks = append(blocks, map[string]any{"type": "text", "text": "@file:" + name})
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	return blocks, nil
}

func acpAttachmentBytes(att core.Attachment) ([]byte, error) {
	if len(att.Data) > 0 {
		if len(att.Data) > maxACPAttachmentBytes {
			return nil, fmt.Errorf("%s is too large", att.Name)
		}
		return att.Data, nil
	}
	if att.Path == "" {
		return nil, fmt.Errorf("%s has no bytes", att.Name)
	}
	data, err := os.ReadFile(att.Path)
	if err != nil {
		return nil, err
	}
	if len(data) > maxACPAttachmentBytes {
		return nil, fmt.Errorf("%s is too large", att.Name)
	}
	return data, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
