package serverupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareOrdersVersions(t *testing.T) {
	ordered := []string{"0.3.2", "0.3.3-preview.1", "0.3.3-preview.2", "0.3.3-preview.10", "0.3.3", "0.3.12"}
	for i := 1; i < len(ordered); i++ {
		if Compare(ordered[i-1], ordered[i]) >= 0 {
			t.Errorf("Compare(%q, %q) >= 0; want ascending", ordered[i-1], ordered[i])
		}
		if Compare(ordered[i], ordered[i-1]) <= 0 {
			t.Errorf("Compare(%q, %q) <= 0; want descending", ordered[i], ordered[i-1])
		}
	}
	if Compare("v0.3.12", "0.3.12") != 0 {
		t.Error("leading v changed the comparison")
	}
	if Compare("0.3.12+build.5", "0.3.12") != 0 {
		t.Error("build metadata changed the comparison")
	}
	if !IsPrerelease("0.4.0-preview.1") || IsPrerelease("0.4.0") {
		t.Error("IsPrerelease disagreed with the version shape")
	}
}

func TestAssetNameUsesPlatformAndArchiveType(t *testing.T) {
	cases := map[string]string{
		"linux/amd64":   "roostd-0.3.15-linux-amd64.tar.gz",
		"darwin/arm64":  "roostd-0.3.15-darwin-arm64.tar.gz",
		"android/arm64": "roostd-0.3.15-android-arm64.tar.gz",
		"windows/amd64": "roostd-0.3.15-windows-amd64.zip",
	}
	for platform, want := range cases {
		parts := strings.Split(platform, "/")
		if got := AssetName("v0.3.15", parts[0], parts[1]); got != want {
			t.Errorf("AssetName(%s) = %q, want %q", platform, got, want)
		}
	}
}

const feedXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><link href="https://github.com/vst93/roost/releases/tag/v0.3.15"/></entry>
  <entry><link href="https://github.com/vst93/roost/releases/tag/v0.3.16-preview.1"/></entry>
  <entry><link href="https://github.com/vst93/roost/releases/tag/v0.3.14"/></entry>
</feed>`

func TestParseFeedPicksHighestVersion(t *testing.T) {
	rel, err := parseFeed([]byte(feedXML), false)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.3.15" || rel.Tag != "v0.3.15" {
		t.Fatalf("stable feed = %+v, want 0.3.15", rel)
	}
	rel, err = parseFeed([]byte(feedXML), true)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.3.16-preview.1" {
		t.Fatalf("preview feed = %+v, want 0.3.16-preview.1", rel)
	}
}

func TestLatestDefaultsToStableEvenOnPrereleaseBuild(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "releases.atom") {
			_, _ = w.Write([]byte(feedXML))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	stable, err := Latest(context.Background(), Options{
		Current: "0.3.16-preview.1", Mirror: srv.URL, SkipGitHub: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stable != "0.3.15" {
		t.Fatalf("default Latest = %q, want stable 0.3.15", stable)
	}
	preview, err := Latest(context.Background(), Options{
		Current: "0.3.16-preview.1", Prereleases: true, Mirror: srv.URL, SkipGitHub: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if preview != "0.3.16-preview.1" {
		t.Fatalf("preview Latest = %q, want 0.3.16-preview.1", preview)
	}
}

func tarGzWithBinary(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mirrorServer serves a fake release tree in the shape the updater requests it
// through a mirror: <base>/https://github.com/vst93/roost/...
func mirrorServer(t *testing.T, archive []byte, archiveName string) *httptest.Server {
	t.Helper()
	sum := sha256.Sum256(archive)
	sums := fmt.Sprintf("%s  %s\n%s  roostd-0.3.14-linux-amd64.tar.gz\n", hex.EncodeToString(sum[:]), archiveName, strings.Repeat("0", 64))
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "releases.atom"):
			_, _ = w.Write([]byte(feedXML))
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
			_, _ = w.Write([]byte(sums))
		case strings.HasSuffix(r.URL.Path, "/"+archiveName):
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestUpdateDownloadsVerifiesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "roostd")
	if err := os.WriteFile(exe, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	const archiveName = "roostd-0.3.15-linux-amd64.tar.gz"
	archive := tarGzWithBinary(t, "roostd-0.3.15-linux-amd64/roostd", []byte("NEWBIN"))
	srv := mirrorServer(t, archive, archiveName)
	defer srv.Close()

	var logs []string
	res, err := Update(context.Background(), Options{
		Current:    "0.3.14",
		Mirror:     srv.URL,
		SkipGitHub: true,
		OS:         "linux",
		Arch:       "amd64",
		ExePath:    exe,
		Log:        func(s string) { logs = append(logs, s) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.To != "0.3.15" || res.From != "0.3.14" {
		t.Fatalf("result = %+v", res)
	}
	got, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "NEWBIN" {
		t.Fatalf("binary = %q, want NEWBIN", got)
	}
	st, err := os.Stat(exe)
	if err != nil || st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("replaced binary lost its executable bit: %v %v", st, err)
	}
	if len(logs) == 0 {
		t.Error("progress log callback was never used")
	}
}

func TestUpdateSkipsWhenAlreadyCurrent(t *testing.T) {
	srv := mirrorServer(t, nil, "unused")
	defer srv.Close()
	res, err := Update(context.Background(), Options{
		Current: "0.3.15", Mirror: srv.URL, SkipGitHub: true,
		OS: "linux", Arch: "amd64", ExePath: filepath.Join(t.TempDir(), "roostd"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || res.To != "0.3.15" {
		t.Fatalf("result = %+v, want unchanged", res)
	}
}

func TestUpdateRejectsChecksumMismatchAndKeepsOldBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "roostd")
	if err := os.WriteFile(exe, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	const archiveName = "roostd-0.3.15-linux-amd64.tar.gz"
	archive := tarGzWithBinary(t, "roostd", []byte("NEWBIN"))
	srv := mirrorServer(t, archive, archiveName)
	defer srv.Close()
	// Corrupt the archive after the checksum table was computed.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "releases.atom"):
			_, _ = w.Write([]byte(feedXML))
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  " + archiveName + "\n"))
		case strings.HasSuffix(r.URL.Path, "/"+archiveName):
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	})
	_, err := Update(context.Background(), Options{
		Current: "0.3.14", Mirror: srv.URL, SkipGitHub: true,
		OS: "linux", Arch: "amd64", ExePath: exe,
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v, want checksum mismatch", err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "OLD" {
		t.Fatalf("binary = %q, want OLD untouched", got)
	}
}

func TestUpdatePinnedVersionInstallsThatRelease(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "roostd")
	if err := os.WriteFile(exe, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	const archiveName = "roostd-0.3.15-linux-amd64.tar.gz"
	archive := tarGzWithBinary(t, "roostd", []byte("PINNED"))
	srv := mirrorServer(t, archive, archiveName)
	defer srv.Close()
	res, err := Update(context.Background(), Options{
		Current: "0.3.14", Version: "0.3.15", Mirror: srv.URL, SkipGitHub: true,
		OS: "linux", Arch: "amd64", ExePath: exe,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.To != "0.3.15" {
		t.Fatalf("result = %+v", res)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "PINNED" {
		t.Fatalf("binary = %q, want PINNED", got)
	}
}

func TestUpdatePinnedPrereleaseWorksWithoutPreviewFlag(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "roostd")
	if err := os.WriteFile(exe, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	const archiveName = "roostd-0.3.15-preview.1-linux-amd64.tar.gz"
	archive := tarGzWithBinary(t, "roostd", []byte("PREVIEW"))
	srv := mirrorServer(t, archive, archiveName)
	defer srv.Close()
	res, err := Update(context.Background(), Options{
		Current: "0.3.14", Version: "v0.3.15-preview.1", Mirror: srv.URL, SkipGitHub: true,
		OS: "linux", Arch: "amd64", ExePath: exe,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.To != "0.3.15-preview.1" {
		t.Fatalf("result = %+v", res)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "PREVIEW" {
		t.Fatalf("binary = %q, want PREVIEW", got)
	}
}

func TestExtractZipReadsWindowsServerBinary(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("roostd-0.3.15-windows-amd64/roostd.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("WINBIN")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "archive.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := extractBinary(path, "windows", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "WINBIN" {
		t.Fatalf("extracted %q, want WINBIN", out.String())
	}

	if err := extractBinary(filepath.Join(t.TempDir(), "empty.zip"), "windows", &out); err == nil {
		t.Fatal("missing archive must fail")
	}
}
