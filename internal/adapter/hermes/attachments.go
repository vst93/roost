package hermes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/vst93/roost/internal/core"
)

const maxHermesAttachmentBytes = 20 << 20

// Send implements adapter.Sender: resume the session, stage attachments with
// the gateway's own verbs, then submit the prompt. Images are queued for the
// next turn with image.attach(_bytes); files are staged with file.attach and
// their returned @file: refs ride in the prompt text, which is what Hermes's
// own desktop client does.
func (a *Adapter) Send(ctx context.Context, req core.SendRequest) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	s, err := a.attach(ctx, w, req.Session)
	if err != nil {
		return err
	}
	text := req.Text
	var images []core.Attachment
	for _, att := range req.Attachments {
		if att.IsImage() {
			images = append(images, att)
			continue
		}
		ref, err := a.stageFile(s, att)
		if err != nil {
			return err
		}
		if ref != "" {
			if strings.TrimSpace(text) == "" {
				text = ref
			} else {
				text = strings.TrimRight(text, "\n") + "\n" + ref
			}
		}
	}
	var stagedImages []string
	detachImages := func() {
		for _, path := range stagedImages {
			_, _ = s.w.call(context.Background(), "image.detach", map[string]any{"session_id": s.id(), "path": path})
		}
	}
	for _, att := range images {
		path, err := a.stageImage(s, att)
		if err != nil {
			detachImages()
			return err
		}
		if path != "" {
			stagedImages = append(stagedImages, path)
		}
	}
	if strings.TrimSpace(text) == "" && len(images) > 0 {
		names := make([]string, 0, len(images))
		for _, att := range images {
			name := att.Name
			if name == "" {
				name = "image"
			}
			names = append(names, name)
		}
		if len(names) == 1 {
			text = fmt.Sprintf("[User attached image: %s]", names[0])
		} else {
			text = fmt.Sprintf("[User attached images: %s]", strings.Join(names, ", "))
		}
	}
	raw, err := s.call("prompt.submit", func(runtime string) map[string]any {
		return submitParams(runtime, text)
	})
	if err != nil {
		detachImages()
		return err
	}
	a.noteSubmitStatus(req.Session, raw)
	return nil
}

func attachmentBytes(att core.Attachment) ([]byte, error) {
	if len(att.Data) > 0 {
		if len(att.Data) > maxHermesAttachmentBytes {
			return nil, fmt.Errorf("%s is too large (limit %d MB)", att.Name, maxHermesAttachmentBytes>>20)
		}
		return att.Data, nil
	}
	if att.Path == "" {
		return nil, fmt.Errorf("%s has no local file or data", att.Name)
	}
	f, err := os.Open(att.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxHermesAttachmentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxHermesAttachmentBytes {
		return nil, fmt.Errorf("%s is too large (limit %d MB)", att.Name, maxHermesAttachmentBytes>>20)
	}
	return data, nil
}

func attachmentMIME(att core.Attachment, data []byte) string {
	if att.MIME != "" {
		return att.MIME
	}
	if att.Path != "" {
		if m := mimeByExt(filepath.Ext(att.Path)); m != "" {
			return m
		}
	}
	return http.DetectContentType(data)
}

func mimeByExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".log", ".go", ".py", ".js", ".ts", ".json", ".yaml", ".yml", ".toml":
		return "text/plain"
	}
	return ""
}

func attachmentName(att core.Attachment) string {
	if att.Name != "" {
		return att.Name
	}
	if att.Path != "" {
		return filepath.Base(att.Path)
	}
	return "attachment"
}

func (a *Adapter) stageImage(s *attachedSession, att core.Attachment) (string, error) {
	name := attachmentName(att)
	parsePath := func(raw json.RawMessage) string {
		var reply struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(raw, &reply)
		return reply.Path
	}
	// A gateway on this machine can read the file itself; remote gateways get
	// the bytes, which is the only path that works across machines. A tunneled
	// gateway also answers on 127.0.0.1 but its filesystem is the far host's.
	if a.cfg.SharesFilesystem() && att.Path != "" {
		if raw, err := s.call("image.attach", func(runtime string) map[string]any {
			return map[string]any{"session_id": runtime, "path": att.Path}
		}); err == nil {
			return parsePath(raw), nil
		} else if !isMethodNotFound(err) {
			// Fall back to bytes: a path outside the gateway's allowed roots is
			// refused while the bytes upload still succeeds.
		}
	}
	data, err := attachmentBytes(att)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("%s is empty", name)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	raw, err := s.call("image.attach_bytes", func(runtime string) map[string]any {
		params := map[string]any{
			"session_id":     runtime,
			"content_base64": base64.StdEncoding.EncodeToString(data),
			"filename":       name,
		}
		if ext != "" {
			params["ext"] = "." + ext
		}
		return params
	})
	if err != nil {
		return "", err
	}
	return parsePath(raw), nil
}

func (a *Adapter) stageFile(s *attachedSession, att core.Attachment) (string, error) {
	name := attachmentName(att)
	parseReply := func(raw json.RawMessage) (string, error) {
		var reply struct {
			RefText string `json:"ref_text"`
			RefPath string `json:"ref_path"`
			Path    string `json:"path"`
			Name    string `json:"name"`
		}
		if json.Unmarshal(raw, &reply) != nil {
			return "", fmt.Errorf("file.attach returned an unreadable answer")
		}
		if reply.RefText != "" {
			return reply.RefText, nil
		}
		if reply.RefPath != "" {
			return "@file:" + reply.RefPath, nil
		}
		if reply.Path != "" {
			return "@" + reply.Path, nil
		}
		return "@" + name, nil
	}
	if a.cfg.SharesFilesystem() && att.Path != "" {
		raw, err := s.call("file.attach", func(runtime string) map[string]any {
			return map[string]any{"session_id": runtime, "name": name, "path": att.Path}
		})
		if err == nil {
			return parseReply(raw)
		}
		if isMethodNotFound(err) {
			// Older gateways without file.attach still let a local path be named.
			return "@" + att.Path, nil
		}
		// A path the gateway cannot read (outside its allowed roots) still
		// uploads as bytes below.
	}
	data, err := attachmentBytes(att)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("%s is empty", name)
	}
	raw, err := s.call("file.attach", func(runtime string) map[string]any {
		return map[string]any{
			"session_id": runtime,
			"name":       name,
			"data_url":   "data:" + attachmentMIME(att, data) + ";base64," + base64.StdEncoding.EncodeToString(data),
		}
	})
	if err != nil {
		if isMethodNotFound(err) && a.cfg.SharesFilesystem() && att.Path != "" {
			return "@" + att.Path, nil
		}
		return "", err
	}
	return parseReply(raw)
}

func isMethodNotFound(err error) bool {
	var rf *rpcFailureError
	return errors.As(err, &rf) && rf.code == -32601
}
