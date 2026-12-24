package herdrtui

import (
	"context"
	"io"

	"github.com/vst93/roost/internal/adapter"
)

// FetchAttachment implements adapter.AttachmentFetcher: a remote herdr host
// stages uploaded attachments under its own temp directory and the transcript
// only keeps that path, so read it back through the same file channel used for
// remote session files.
func (a *Adapter) FetchAttachment(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	fetch := a.cfg.FetchFile
	if fetch == nil && a.cfg.FetchFileMeta != nil {
		meta := a.cfg.FetchFileMeta
		fetch = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
			return meta(ctx, path, offset, prefixHash, -1, dst)
		}
	}
	if fetch == nil {
		return nil, &adapter.Unsupported{What: "attachment fetch"}
	}
	return adapter.FetchAttachmentBytes(maxBytes, func(dst io.Writer) error {
		_, _, _, err := fetch(ctx, path, 0, "", dst)
		return err
	})
}
