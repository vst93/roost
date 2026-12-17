package adapter

import (
	"path/filepath"
	"strings"

	"github.com/vst93/roost/internal/core"
)

// AttachmentText appends the file references a terminal-backed runtime reads
// from a prompt. A file is an @mention; an image is a raw path when it needs
// no quoting, because Claude/Codex/Pi recognise a bracketed image path paste,
// and an @mention otherwise so the words stay separated.
func AttachmentText(text string, attachments []core.Attachment) string {
	if len(attachments) == 0 {
		return text
	}
	refs := make([]string, 0, len(attachments))
	for _, att := range attachments {
		path := att.Path
		if path == "" {
			continue
		}
		if att.IsImage() && safeRawPath(path) {
			refs = append(refs, path)
		} else {
			refs = append(refs, formatFileRef(path))
		}
	}
	if len(refs) == 0 {
		return text
	}
	joined := strings.Join(refs, "\n")
	if strings.TrimSpace(text) == "" {
		return joined
	}
	return strings.TrimRight(text, "\n") + "\n" + joined
}

func safeRawPath(path string) bool {
	for _, r := range path {
		if r <= ' ' || strings.ContainsRune("`'\"$;&|<>(){}[]*?!#", r) {
			return false
		}
	}
	return true
}

func formatFileRef(path string) string {
	path = filepath.Clean(path)
	if !strings.ContainsAny(path, " \t@") {
		return "@" + path
	}
	if !strings.Contains(path, "\"") {
		return "@\"" + path + "\""
	}
	if !strings.Contains(path, "'") {
		return "@'" + path + "'"
	}
	return "@\"" + strings.ReplaceAll(path, "\"", "\\\"") + "\""
}
