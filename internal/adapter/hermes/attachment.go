package hermes

import (
	"context"
	"io"

	"github.com/vst93/roost/internal/adapter"
)

// FetchAttachment implements adapter.AttachmentFetcher: a remote gateway stages
// uploaded images and files on its own host, and its transcript blocks carry
// those paths. Read them back over the SSH file channel used for the source.
func (a *Adapter) FetchAttachment(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	if a.cfg.FetchFile == nil {
		return nil, &adapter.Unsupported{What: "attachment fetch"}
	}
	return adapter.FetchAttachmentBytes(maxBytes, func(dst io.Writer) error {
		_, _, _, err := a.cfg.FetchFile(ctx, path, 0, "", dst)
		return err
	})
}
