// Package serverupdate replaces a standalone roostd binary with a newer
// release. It is pure Go (no mygo, no UI) so the headless server can import
// it: roostd never checks for updates on its own, but a person running
// `roostd update` or a remote client calling POST /v1/server/update drives the
// same download, checksum check and atomic binary replacement.
package serverupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Mirrors are the GitHub download accelerators the install scripts use. A
// mirror receives the original URL appended to its prefix.
var Mirrors = []string{
	"https://ghfast.top",
	"https://mirror.ghproxy.com",
	"https://gh-proxy.com",
	"https://gh-proxy.net",
}

const (
	repo          = "vst93/roost"
	probeTimeout  = 20 * time.Second
	feedLimit     = 2 << 20
	sumsLimit     = 1 << 20
	userAgent     = "roostd-updater"
	maxBinarySize = 256 << 20
)

// Options controls one update lookup or run. Zero values use the defaults:
// current source version, GitHub first with mirror fallback, the runnable
// binary's path, and the running OS/architecture.
type Options struct {
	// Current is the running version, without a leading "v".
	Current string
	// Version pins the target version; empty means the newest release.
	Version string
	// Prereleases allows preview releases when Version is empty. Zero value
	// (false) updates to stable releases only, even when Current is itself a
	// pre-release; callers that want the preview channel set it explicitly.
	Prereleases bool
	// Mirror replaces the mirror list; SkipGitHub drops the direct GitHub try.
	Mirror     string
	SkipGitHub bool
	// OS and Arch override the asset platform (runtime defaults; Termux maps
	// to the android arm64 CLI archive).
	OS, Arch string
	// ExePath is the binary to replace; empty uses the running executable.
	ExePath string
	// Client performs the HTTP requests; nil uses a proxy-aware default.
	Client *http.Client
	// Log receives progress lines when set.
	Log func(string)
}

// Result reports what a run did, or would do for a check.
type Result struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Changed bool   `json:"changed"`
	ExePath string `json:"exe_path,omitempty"`
}

type release struct {
	Version string
	Tag     string
}

func normalize(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// IsPrerelease reports whether v carries a pre-release suffix such as
// -preview.1. Build metadata after "+" is ignored.
func IsPrerelease(v string) bool {
	v = normalize(v)
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	_, pre, ok := strings.Cut(v, "-")
	return ok && strings.TrimSpace(pre) != ""
}

func tag(v string) string { return "v" + normalize(v) }

func current(opts Options) string {
	if v := normalize(opts.Current); v != "" {
		return v
	}
	return "0.0.0"
}

func platformOS(opts Options) string {
	osName := opts.OS
	if osName == "" {
		osName = runtime.GOOS
	}
	if osName == "linux" && strings.Contains(os.Getenv("PREFIX"), "com.termux") {
		return "android"
	}
	return osName
}

func platformArch(opts Options) string {
	if opts.Arch != "" {
		return opts.Arch
	}
	return runtime.GOARCH
}

// AssetName is the release archive name for one platform.
func AssetName(ver, osName, arch string) string {
	ext := ".tar.gz"
	if osName == "windows" {
		ext = ".zip"
	}
	return "roostd-" + normalize(ver) + "-" + osName + "-" + arch + ext
}

func bases(opts Options) []string {
	var out []string
	if !opts.SkipGitHub {
		out = append(out, "")
	}
	mirrors := Mirrors
	if opts.Mirror != "" {
		mirrors = []string{opts.Mirror}
	}
	for _, m := range mirrors {
		m = strings.TrimRight(strings.TrimSpace(m), "/")
		if m != "" {
			out = append(out, m)
		}
	}
	return out
}

func client(opts Options) *http.Client {
	if opts.Client != nil {
		return opts.Client
	}
	return &http.Client{Timeout: probeTimeout}
}

// downloadClient has no total timeout: an 8 MB archive over a slow link must
// not be aborted mid-stream. It only bounds waiting for response headers and
// follows the system proxy like the probe client.
func downloadClient(opts Options) *http.Client {
	if opts.Client != nil {
		return opts.Client
	}
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{}
	}
	clone := tr.Clone()
	clone.ResponseHeaderTimeout = probeTimeout
	return &http.Client{Transport: clone}
}

func (o Options) logf(format string, args ...any) {
	if o.Log != nil {
		o.Log(fmt.Sprintf(format, args...))
	}
}

// get fetches rawURL from GitHub or a mirror, whichever answers first.
func get(ctx context.Context, opts Options, rawURL string, limit int64) ([]byte, error) {
	var lastErr error
	for _, base := range bases(opts) {
		u := rawURL
		if base != "" {
			u = base + "/" + rawURL
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := client(opts).Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		return data, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no source available")
	}
	return nil, lastErr
}

var releaseTagPattern = regexp.MustCompile(`^v?\d+(\.\d+)+([-+].+)?$`)

type atomFeed struct {
	Entries []struct {
		Links []struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

func parseFeed(data []byte, prereleases bool) (release, error) {
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return release{}, fmt.Errorf("release feed: %w", err)
	}
	var best release
	for _, entry := range feed.Entries {
		for _, link := range entry.Links {
			u, err := url.Parse(link.Href)
			if err != nil {
				continue
			}
			const marker = "/releases/tag/"
			i := strings.Index(u.Path, marker)
			if i < 0 {
				continue
			}
			rawTag, err := url.PathUnescape(u.Path[i+len(marker):])
			if err != nil || !releaseTagPattern.MatchString(rawTag) {
				continue
			}
			v := normalize(rawTag)
			if IsPrerelease(v) && !prereleases {
				continue
			}
			if best.Version == "" || Compare(v, best.Version) > 0 {
				best = release{Version: v, Tag: tag(v)}
			}
		}
	}
	if best.Version == "" {
		return release{}, errors.New("release feed: no matching release")
	}
	return best, nil
}

// Latest returns the newest release version (without a leading "v").
func Latest(ctx context.Context, opts Options) (string, error) {
	feed, err := get(ctx, opts, "https://github.com/"+repo+"/releases.atom", feedLimit)
	if err != nil {
		return "", fmt.Errorf("release feed: %w", err)
	}
	rel, err := parseFeed(feed, opts.Prereleases)
	if err != nil {
		return "", err
	}
	return rel.Version, nil
}

func releaseAssetURL(ver, name string) string {
	return "https://github.com/" + repo + "/releases/download/" + url.PathEscape(tag(ver)) + "/" + url.PathEscape(name)
}

// expectedSum reads the SHA256SUMS entry for name.
func expectedSum(ctx context.Context, opts Options, ver, name string) (string, error) {
	data, err := get(ctx, opts, releaseAssetURL(ver, "SHA256SUMS"), sumsLimit)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == name && len(fields[0]) == 64 {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS has no entry for %s", name)
}

// downloadTo streams the asset into a temp file while hashing it, and checks
// the digest before returning the path.
func downloadTo(ctx context.Context, opts Options, ver, name, want string) (string, error) {
	var lastErr error
	for _, base := range bases(opts) {
		u := releaseAssetURL(ver, name)
		if base != "" {
			u = base + "/" + u
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := downloadClient(opts).Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
			continue
		}
		tmp, err := os.CreateTemp("", "roostd-download-*")
		if err != nil {
			resp.Body.Close()
			return "", err
		}
		hash := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(resp.Body, maxBinarySize))
		resp.Body.Close()
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmp.Name())
			if copyErr != nil {
				lastErr = copyErr
			} else {
				lastErr = closeErr
			}
			continue
		}
		got := hex.EncodeToString(hash.Sum(nil))
		if got != want {
			_ = os.Remove(tmp.Name())
			return "", fmt.Errorf("%s checksum mismatch: got %s, want %s", name, got, want)
		}
		return tmp.Name(), nil
	}
	if lastErr == nil {
		lastErr = errors.New("no source available")
	}
	return "", lastErr
}

// extractBinary pulls the roostd executable out of the release archive.
func extractBinary(archive, osName string, out io.Writer) error {
	if strings.HasSuffix(archive, ".zip") || osName == "windows" {
		return extractZip(archive, out)
	}
	return extractTarGz(archive, out)
}

func matchesExecutable(name, osName string) bool {
	base := filepath.Base(name)
	if osName == "windows" {
		return strings.EqualFold(base, "roostd.exe")
	}
	return base == "roostd"
}

func extractTarGz(archive string, out io.Writer) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("not a .tar.gz archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return errors.New("archive does not contain a roostd executable")
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == "roostd" {
			_, err := io.Copy(out, io.LimitReader(tr, maxBinarySize))
			return err
		}
	}
}

func extractZip(archive string, out io.Writer) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("not a .zip archive: %w", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !strings.EqualFold(filepath.Base(f.Name), "roostd.exe") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, maxBinarySize))
		rc.Close()
		return copyErr
	}
	return errors.New("archive does not contain a roostd.exe executable")
}

// replace writes the new binary next to the running one and renames it into
// place. Renaming over a running Unix executable works; Windows allows
// renaming the running image aside within the same directory.
func replace(exePath string, newBinary func(io.Writer) error) (string, error) {
	exe, err := filepath.Abs(exePath)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	staged, err := os.CreateTemp(dir, "."+filepath.Base(exe)+".new-*")
	if err != nil {
		return "", fmt.Errorf("cannot write next to %s: %w", exe, err)
	}
	stagedPath := staged.Name()
	cleanup := func() { _ = os.Remove(stagedPath) }
	if err := newBinary(staged); err != nil {
		staged.Close()
		cleanup()
		return "", err
	}
	if err := staged.Chmod(0o755); err != nil {
		staged.Close()
		cleanup()
		return "", err
	}
	if err := staged.Close(); err != nil {
		cleanup()
		return "", err
	}
	if runtime.GOOS == "windows" {
		old := filepath.Join(dir, filepath.Base(exe)+".old")
		_ = os.Remove(old)
		if err := os.Rename(exe, old); err != nil {
			cleanup()
			return "", fmt.Errorf("cannot move the running binary aside: %w", err)
		}
		if err := os.Rename(stagedPath, exe); err != nil {
			_ = os.Rename(old, exe)
			cleanup()
			return "", err
		}
		_ = os.Remove(old)
		return exe, nil
	}
	if err := os.Rename(stagedPath, exe); err != nil {
		cleanup()
		return "", err
	}
	return exe, nil
}

func executablePath(opts Options) (string, error) {
	if opts.ExePath != "" {
		return opts.ExePath, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return exe, nil
}

// Update installs the requested (or newest) roostd release over the running
// binary. When the target is already current it reports Changed=false without
// touching the disk.
func Update(ctx context.Context, opts Options) (Result, error) {
	from := current(opts)
	target := normalize(opts.Version)
	pinned := target != ""
	if !pinned {
		latest, err := Latest(ctx, opts)
		if err != nil {
			return Result{}, err
		}
		target = latest
	}
	res := Result{From: from, To: target}
	if !pinned && Compare(target, from) <= 0 {
		res.To = from
		return res, nil
	}

	exe, err := executablePath(opts)
	if err != nil {
		return Result{}, fmt.Errorf("cannot locate the executable: %w", err)
	}
	osName, arch := platformOS(opts), platformArch(opts)
	name := AssetName(target, osName, arch)
	opts.logf("checking %s", name)
	want, err := expectedSum(ctx, opts, target, name)
	if err != nil {
		return Result{}, err
	}
	opts.logf("downloading %s", name)
	archive, err := downloadTo(ctx, opts, target, name, want)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(archive)
	opts.logf("replacing %s", exe)
	newPath, err := replace(exe, func(w io.Writer) error {
		return extractBinary(archive, osName, w)
	})
	if err != nil {
		return Result{}, err
	}
	res.Changed = true
	res.ExePath = newPath
	return res, nil
}

func cutBuild(v string) string {
	if i := strings.IndexByte(v, '+'); i >= 0 {
		return v[:i]
	}
	return v
}

func splitPre(v string) (core, pre string) {
	if i := strings.IndexByte(v, '-'); i >= 0 {
		return v[:i], v[i+1:]
	}
	return v, ""
}

func compareNumeric(a, b string) int {
	// Split on dots; missing segments count as zero.
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		var av, bv string
		if i < len(as) {
			av = as[i]
		}
		if i < len(bs) {
			bv = bs[i]
		}
		ai, aerr := strconv.Atoi(av)
		bi, berr := strconv.Atoi(bv)
		switch {
		case aerr == nil && berr == nil:
			if ai != bi {
				if ai < bi {
					return -1
				}
				return 1
			}
		case aerr == nil:
			return 1
		case berr == nil:
			return -1
		default:
			if av != bv {
				if av < bv {
					return -1
				}
				return 1
			}
		}
	}
	return 0
}

func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		if i >= len(as) {
			return -1
		}
		if i >= len(bs) {
			return 1
		}
		ai, aerr := strconv.Atoi(as[i])
		bi, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			if ai != bi {
				if ai < bi {
					return -1
				}
				return 1
			}
		case aerr == nil:
			return -1 // numeric identifiers sort before alphanumeric ones
		case berr == nil:
			return 1
		default:
			if as[i] != bs[i] {
				if as[i] < bs[i] {
					return -1
				}
				return 1
			}
		}
	}
	return 0
}

// Compare orders two versions: numbers numerically, a pre-release before its
// release, ignoring a leading "v" and "+..." build metadata.
func Compare(a, b string) int {
	a, b = cutBuild(normalize(a)), cutBuild(normalize(b))
	ac, ap := splitPre(a)
	bc, bp := splitPre(b)
	if c := compareNumeric(ac, bc); c != 0 {
		return c
	}
	switch {
	case ap == "" && bp == "":
		return 0
	case ap == "":
		return 1
	case bp == "":
		return -1
	}
	return comparePre(ap, bp)
}
