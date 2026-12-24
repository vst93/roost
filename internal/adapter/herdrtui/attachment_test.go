package herdrtui

import (
	"context"
	"io"
	"testing"
)

func TestFetchAttachmentReadsThroughRemoteFileChannel(t *testing.T) {
	var gotPath string
	var gotOffset int64
	var gotHash string
	a := &Adapter{cfg: Config{FetchFile: func(_ context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
		gotPath, gotOffset, gotHash = path, offset, prefixHash
		_, err := dst.Write([]byte("remote image bytes"))
		return int64(len("remote image bytes")), 0, "prefix", err
	}}}
	data, err := a.FetchAttachment(context.Background(), "/remote/roost-uploads/a.png", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "remote image bytes" {
		t.Fatalf("fetched %q", data)
	}
	if gotPath != "/remote/roost-uploads/a.png" || gotOffset != 0 || gotHash != "" {
		t.Fatalf("fetch args = %q %d %q", gotPath, gotOffset, gotHash)
	}
}

func TestFetchAttachmentNeedsRemoteFileReader(t *testing.T) {
	a := &Adapter{}
	if _, err := a.FetchAttachment(context.Background(), "/remote/a.png", 1024); err == nil {
		t.Fatal("local adapter should not fetch remote attachments")
	}
}
