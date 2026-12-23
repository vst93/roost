package adapter

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/vst93/roost/internal/core"
)

// MaxAttachmentUploadBytes bounds one attachment a client uploads to a remote
// runtime. It matches the composer's attachment limit.
const MaxAttachmentUploadBytes = 20 << 20

// AttachmentUploader stages one file's bytes on the host that runs the
// runtime and returns the path that host can read.
type AttachmentUploader func(ctx context.Context, name string, data []byte) (string, error)

// StageAttachments uploads every attachment through upload and replaces its
// local path with the returned remote path. Terminal-backed runtimes only
// receive a path in the prompt, so without this a remote agent would be told
// to open a file that exists only on this machine. A nil uploader leaves the
// attachments untouched (the runtime is local).
func StageAttachments(ctx context.Context, attachments []core.Attachment, upload AttachmentUploader) ([]core.Attachment, error) {
	if upload == nil || len(attachments) == 0 {
		return attachments, nil
	}
	out := make([]core.Attachment, len(attachments))
	copy(out, attachments)
	for i := range out {
		att := &out[i]
		name := attachmentUploadName(*att)
		data, err := attachmentUploadBytes(*att)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		path, err := upload(ctx, name, data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		att.Path = path
		att.Data = nil
	}
	return out, nil
}

func attachmentUploadName(att core.Attachment) string {
	if att.Name != "" {
		return att.Name
	}
	if att.Path != "" {
		return filepath.Base(att.Path)
	}
	return "attachment"
}

func attachmentUploadBytes(att core.Attachment) ([]byte, error) {
	if len(att.Data) > 0 {
		if len(att.Data) > MaxAttachmentUploadBytes {
			return nil, fmt.Errorf("file is too large (limit %d MB)", MaxAttachmentUploadBytes>>20)
		}
		return att.Data, nil
	}
	if att.Path == "" {
		return nil, fmt.Errorf("no local file to upload")
	}
	f, err := os.Open(att.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxAttachmentUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxAttachmentUploadBytes {
		return nil, fmt.Errorf("file is too large (limit %d MB)", MaxAttachmentUploadBytes>>20)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("file is empty")
	}
	return data, nil
}
