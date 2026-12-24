package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withoutGzipPath replaces PATH with symlinks to the POSIX tools the remote
// scripts use, leaving out gzip so command -v gzip fails as on a minimal host.
func withoutGzipPath(t *testing.T) {
	t.Helper()
	tools := []string{
		"sh", "wc", "stat", "head", "cut", "sha256sum", "tail", "cat",
		"id", "tr", "sed", "mktemp", "chmod", "find", "rm", "mkdir",
	}
	resolved := make(map[string]string, len(tools))
	for _, name := range tools {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("test host lacks %s: %v", name, err)
		}
		resolved[name] = path
	}
	bin := t.TempDir()
	for _, name := range tools {
		if err := os.Symlink(resolved[name], filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

func runShellOutput(t *testing.T, command string) []byte {
	t.Helper()
	out, err := exec.Command("sh", "-c", command).Output()
	if err != nil {
		t.Fatalf("shell command failed: %v", err)
	}
	return out
}

func headerFields(t *testing.T, command string) []string {
	t.Helper()
	out := runShellOutput(t, command)
	line, _, ok := strings.Cut(string(out), "\n")
	if !ok {
		t.Fatalf("command output has no header line: %q", out)
	}
	return strings.Fields(line)
}

func TestFetchSSHFileCompressesAndFallsBack(t *testing.T) {
	content := bytes.Repeat([]byte("{\"role\":\"assistant\",\"text\":\"repeatable transcript line\"}\n"), 200)
	appendLine := []byte("{\"role\":\"user\",\"text\":\"appended\"}\n")
	prefix := sha256.Sum256(content)
	prefixHex := hex.EncodeToString(prefix[:])

	for _, tc := range []struct {
		name       string
		noGzip     bool
		wantMarker string
	}{
		{name: "gzip", wantMarker: "gz"},
		{name: "plain", noGzip: true, wantMarker: "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.noGzip {
				withoutGzipPath(t)
			} else if _, err := exec.LookPath("gzip"); err != nil {
				t.Skip("gzip is not installed on the test host")
			}
			f := newSSHFixture(t, "ubuntu", "s3cret", nil)
			f.withHome(t)
			f.runShell = true
			cfg := f.config("password")
			cfg.Password = "s3cret"
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			fields := headerFields(t, sshFileCommand(path, 0, "", -1))
			if len(fields) != 4 || fields[3] != tc.wantMarker {
				t.Fatalf("file header = %v, want 4 fields ending in %q", fields, tc.wantMarker)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var first bytes.Buffer
			size, mod, _, err := FetchSSHFile(ctx, cfg, path, 0, "", &first)
			if err != nil {
				t.Fatalf("first fetch: %v", err)
			}
			if size != int64(len(content)) || mod == 0 || !bytes.Equal(first.Bytes(), content) {
				t.Fatalf("first fetch = size %d mod %d body %q", size, mod, first.String())
			}

			if err := os.WriteFile(path, append(content, appendLine...), 0o600); err != nil {
				t.Fatal(err)
			}
			var second bytes.Buffer
			size, _, remotePrefix, err := FetchSSHFile(ctx, cfg, path, int64(len(content)), prefixHex, &second)
			if err != nil {
				t.Fatalf("incremental fetch: %v", err)
			}
			if size != int64(len(content)+len(appendLine)) || remotePrefix != prefixHex || !bytes.Equal(second.Bytes(), appendLine) {
				t.Fatalf("incremental fetch = size %d prefix %q body %q", size, remotePrefix, second.String())
			}
		})
	}
}

func TestFetchSSHFileTailCompressesAndFallsBack(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789-abcdefghij-lmnopqrstuv\n"), 80)
	const maxBytes = 512
	wantTail := content[len(content)-maxBytes:]

	for _, tc := range []struct {
		name       string
		noGzip     bool
		wantMarker string
	}{
		{name: "gzip", wantMarker: "gz"},
		{name: "plain", noGzip: true, wantMarker: "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.noGzip {
				withoutGzipPath(t)
			} else if _, err := exec.LookPath("gzip"); err != nil {
				t.Skip("gzip is not installed on the test host")
			}
			f := newSSHFixture(t, "ubuntu", "s3cret", nil)
			f.withHome(t)
			f.runShell = true
			cfg := f.config("password")
			cfg.Password = "s3cret"
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			fields := headerFields(t, sshFileTailCommand(path, maxBytes))
			if len(fields) != 3 || fields[2] != tc.wantMarker {
				t.Fatalf("tail header = %v, want 3 fields ending in %q", fields, tc.wantMarker)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var tail bytes.Buffer
			size, mod, err := FetchSSHFileTail(ctx, cfg, path, maxBytes, &tail)
			if err != nil {
				t.Fatalf("tail fetch: %v", err)
			}
			if size != int64(len(content)) || mod == 0 || !bytes.Equal(tail.Bytes(), wantTail) {
				t.Fatalf("tail = size %d mod %d body %q", size, mod, tail.String())
			}
		})
	}
}

func TestFetchSSHFileParsesLegacyHeaders(t *testing.T) {
	body := []byte("legacy plaintext body\n")
	const mod = int64(1234567)

	t.Run("file two columns", func(t *testing.T) {
		f := newSSHFixture(t, "ubuntu", "s3cret", nil)
		f.withHome(t)
		f.discovery = fmt.Sprintf("%d %d\n%s", len(body), mod, body)
		cfg := f.config("password")
		cfg.Password = "s3cret"
		var got bytes.Buffer
		size, gotMod, prefix, err := FetchSSHFile(context.Background(), cfg, "/remote/file", 0, "", &got)
		if err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if size != int64(len(body)) || gotMod != mod || prefix != "-" || !bytes.Equal(got.Bytes(), body) {
			t.Fatalf("fetch = size %d mod %d prefix %q body %q", size, gotMod, prefix, got.String())
		}
	})

	t.Run("file three columns", func(t *testing.T) {
		f := newSSHFixture(t, "ubuntu", "s3cret", nil)
		f.withHome(t)
		const hash = "abcdef0123456789"
		f.discovery = fmt.Sprintf("%d %d %s\n%s", len(body), mod, hash, body)
		cfg := f.config("password")
		cfg.Password = "s3cret"
		var got bytes.Buffer
		size, gotMod, prefix, err := FetchSSHFile(context.Background(), cfg, "/remote/file", 0, "", &got)
		if err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if size != int64(len(body)) || gotMod != mod || prefix != hash || !bytes.Equal(got.Bytes(), body) {
			t.Fatalf("fetch = size %d mod %d prefix %q body %q", size, gotMod, prefix, got.String())
		}
	})

	t.Run("tail two columns", func(t *testing.T) {
		f := newSSHFixture(t, "ubuntu", "s3cret", nil)
		f.withHome(t)
		f.discovery = fmt.Sprintf("%d %d\n%s", len(body), mod, body)
		cfg := f.config("password")
		cfg.Password = "s3cret"
		var got bytes.Buffer
		size, gotMod, err := FetchSSHFileTail(context.Background(), cfg, "/remote/file", int64(len(body)), &got)
		if err != nil {
			t.Fatalf("tail fetch: %v", err)
		}
		if size != int64(len(body)) || gotMod != mod || !bytes.Equal(got.Bytes(), body) {
			t.Fatalf("tail = size %d mod %d body %q", size, gotMod, got.String())
		}
	})
}

func TestUploadSSHFileCompressesAndFallsBack(t *testing.T) {
	large := bytes.Repeat([]byte("compressible attachment payload "), 500)

	t.Run("gzip", func(t *testing.T) {
		if _, err := exec.LookPath("gzip"); err != nil {
			t.Skip("gzip is not installed on the test host")
		}
		if _, ok := sshUploadPayload(large); !ok {
			t.Fatal("large repetitive payload was not compressed")
		}
		f := newSSHFixture(t, "ubuntu", "s3cret", nil)
		f.withHome(t)
		f.runShell = true
		t.Setenv("TMPDIR", t.TempDir())
		cfg := f.config("password")
		cfg.Password = "s3cret"
		path, err := UploadSSHFile(context.Background(), cfg, "big.txt", large)
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, large) {
			t.Fatalf("stored %d bytes, err=%v", len(got), err)
		}
	})

	t.Run("size", func(t *testing.T) {
		if _, ok := sshUploadPayload([]byte("small")); ok {
			t.Fatal("small payload was compressed")
		}
		random := make([]byte, 8<<10)
		if _, err := rand.Read(random); err != nil {
			t.Fatal(err)
		}
		if _, ok := sshUploadPayload(random); ok {
			t.Fatal("incompressible payload was compressed")
		}
	})

	t.Run("fallback", func(t *testing.T) {
		if _, ok := sshUploadPayload(large); !ok {
			t.Skip("local gzip is not installed on the test host")
		}
		withoutGzipPath(t)
		f := newSSHFixture(t, "ubuntu", "s3cret", nil)
		f.withHome(t)
		f.runShell = true
		t.Setenv("TMPDIR", t.TempDir())
		cfg := f.config("password")
		cfg.Password = "s3cret"
		path, err := UploadSSHFile(context.Background(), cfg, "big.txt", large)
		if err != nil {
			t.Fatalf("fallback upload: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, large) {
			t.Fatalf("stored %d bytes, err=%v", len(got), err)
		}
	})
}
