package history

import (
	"io"
	"os"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Codex archives idle rollouts as .jsonl.zst and restores the plain file when
// resuming. The history readers accept either form so an archived conversation
// still opens instead of falling back to a terminal screen.
func isCompressedTranscript(path string) bool {
	return strings.HasSuffix(path, ".jsonl.zst") || strings.HasSuffix(path, ".jsonl.zstd")
}

func compressedBase(path string) string {
	if strings.HasSuffix(path, ".zst") {
		return strings.TrimSuffix(path, ".zst")
	}
	if strings.HasSuffix(path, ".zstd") {
		return strings.TrimSuffix(path, ".zstd")
	}
	return path
}

func openTranscript(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !isCompressedTranscript(path) {
		return f, nil
	}
	zr, err := zstd.NewReader(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &zstdTranscriptReader{zr: zr, f: f}, nil
}

type zstdTranscriptReader struct {
	zr *zstd.Decoder
	f  *os.File
}

func (z *zstdTranscriptReader) Read(p []byte) (int, error) { return z.zr.Read(p) }

func (z *zstdTranscriptReader) Close() error {
	z.zr.Close()
	return z.f.Close()
}
