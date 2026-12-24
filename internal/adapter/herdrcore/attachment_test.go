package herdrcore

import (
	"context"
	"io"
	"testing"
)

func TestFetchAttachmentReadsThroughRemoteFileChannel(t *testing.T) {
	a := &Adapter{cfg: Config{FetchFile: func(_ context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
		_, err := dst.Write([]byte("core file"))
		return int64(len("core file")), 0, "prefix", err
	}}}
	data, err := a.FetchAttachment(context.Background(), "/remote/a.png", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "core file" {
		t.Fatalf("fetched %q", data)
	}
}

func TestFetchAttachmentNeedsRemoteFileReader(t *testing.T) {
	a := &Adapter{}
	if _, err := a.FetchAttachment(context.Background(), "/remote/a.png", 1024); err == nil {
		t.Fatal("local adapter should not fetch remote attachments")
	}
}
