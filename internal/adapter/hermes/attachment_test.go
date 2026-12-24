package hermes

import (
	"context"
	"io"
	"testing"
)

func TestFetchAttachmentReadsThroughRemoteFileChannel(t *testing.T) {
	var gotPath string
	a := New(Config{FetchFile: func(_ context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
		gotPath = path
		_, err := dst.Write([]byte("hermes image"))
		return int64(len("hermes image")), 0, "prefix", err
	}})
	data, err := a.FetchAttachment(context.Background(), "/remote/staged/image.png", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hermes image" || gotPath != "/remote/staged/image.png" {
		t.Fatalf("fetched %q from %q", data, gotPath)
	}
}

func TestFetchAttachmentNeedsRemoteFileReader(t *testing.T) {
	if _, err := New(Config{}).FetchAttachment(context.Background(), "/remote/a.png", 1024); err == nil {
		t.Fatal("local adapter should not fetch remote attachments")
	}
}
