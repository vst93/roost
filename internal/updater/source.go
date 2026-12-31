// Package updater finds roost releases and install files, including through
// GitHub mirrors for networks where github.com is slow or unreachable.
//
// The desktop self-update still goes through mygo.Updater: it verifies the
// signed update-<target>.json manifest and archive. This package is the
// UpdateSource behind that updater, and the release query and asset naming
// used by builds that cannot update themselves (Android, package-manager
// installs, development builds).
package updater

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
	"github.com/vst93/roost/internal/mirror"
	"github.com/vst93/roost/internal/version"
)

// DefaultMirrors are the public GitHub download accelerators the install
// scripts already use. A mirror receives the original URL appended to its
// prefix, for example https://gh-proxy.com/https://github.com/vst93/roost/...
var DefaultMirrors = []string{
	"https://gh-proxy.com",
	"https://gh-proxy.org",
	"https://ghproxy.net",
}

const (
	probeTimeout  = 20 * time.Second
	releasesLimit = 2 << 20
	userAgent     = "roost-updater"
)

// Release is the newest release found in the releases feed.
type Release struct {
	// Version is the version without its leading "v".
	Version string
	// Tag is the GitHub release tag, such as v0.3.12.
	Tag string
}

// Source implements mygo.UpdateSource for roost releases and answers the
// release-feed queries other install kinds need.
//
// Zero options use the defaults: the public repository, DefaultMirrors,
// mirror acceleration off (direct only), and a netproxy-aware HTTP client.
type Source struct {
	// Repo is owner/name on GitHub. Empty uses the roost repository.
	Repo string
	// Mirrors are URL prefixes tried for GitHub URLs. Nil uses
	// DefaultMirrors; an empty non-nil slice disables mirrors.
	Mirrors []string
	// MirrorEnabled reports whether China mirror acceleration is on. On probes
	// the direct GitHub URL first and falls back to each mirror when it fails;
	// off uses the direct URL only. Nil means off.
	MirrorEnabled func() bool
	// Route remembers which source last answered so the feed, manifest and
	// archive of one update do not probe dead candidates again. Nil probes
	// fresh on every request.
	Route *mirror.Route
	// Client makes the requests. Nil uses a client that follows the system
	// proxy settings through mygo's netproxy.
	Client *http.Client
	// Target is the update manifest target, such as linux-amd64. Empty uses
	// runtime.GOOS + "-" + runtime.GOARCH.
	Target string
}

func (s Source) repo() string {
	if s.Repo != "" {
		return s.Repo
	}
	return version.Repo
}

func (s Source) githubBase() string { return "https://github.com/" + s.repo() }

func (s Source) target() string {
	if s.Target != "" {
		return s.Target
	}
	return runtime.GOOS + "-" + runtime.GOARCH
}

func (s Source) mirrors() []string {
	if s.Mirrors != nil {
		return s.Mirrors
	}
	return DefaultMirrors
}

func (s Source) mode() mirror.Mode {
	if s.MirrorEnabled != nil && s.MirrorEnabled() {
		return mirror.Auto
	}
	return mirror.DirectOnly
}

// defaultTransport clones mygo's shared netproxy transport once so a request
// timeout set here never mutates the transport other packages share.
var defaultTransport = sync.OnceValue(func() *http.Transport {
	return netproxy.Transport().Clone()
})

func (s Source) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Transport: defaultTransport()}
}

// get fetches rawURL through the configured source order and returns the
// first 200 response. probe bounds each attempt when positive; the body stays
// readable until it is closed, even though the attempt's context is canceled
// on Close.
func (s Source) get(ctx context.Context, rawURL string, probe time.Duration) (io.ReadCloser, error) {
	body, _, err := s.open(ctx, rawURL, probe)
	return body, err
}

// open is get with the response's Content-Length, -1 when the server does
// not send one.
func (s Source) open(ctx context.Context, rawURL string, probe time.Duration) (io.ReadCloser, int64, error) {
	mode := s.mode()
	headerTimeout := mirror.DefaultTimeout
	if mode == mirror.DirectOnly {
		// Acceleration is off: use the direct URL alone and give it the
		// patience it had before mirrors existed.
		headerTimeout = probeTimeout
	}
	resp, err := mirror.Open(ctx, mirror.Options{
		Client:         s.client(),
		Timeout:        headerTimeout,
		AttemptTimeout: probe,
		UserAgent:      userAgent,
		Mode:           mode,
		Mirrors:        s.mirrors(),
		Route:          s.Route,
	}, rawURL)
	if err != nil {
		return nil, 0, err
	}
	return resp.Body, resp.ContentLength, nil
}

// Manifest returns the signed update manifest of the running target: the
// release's update-<target>.json. Stable checks try the latest release
// first; pre-release checks resolve the newest tag, including pre-releases,
// from the releases feed.
func (s Source) Manifest(ctx context.Context, prereleases bool) (io.ReadCloser, error) {
	name := "update-" + s.target() + ".json"
	if !prereleases {
		raw := s.githubBase() + "/releases/latest/download/" + name
		if body, err := s.get(ctx, raw, probeTimeout); err == nil {
			return body, nil
		}
	}
	rel, err := s.Latest(ctx, prereleases)
	if err != nil {
		return nil, err
	}
	raw := s.assetURL(rel.Tag, name)
	return s.get(ctx, raw, probeTimeout)
}

// Open returns the file named by a manifest URL (the archive or a delta). A
// GitHub URL is tried through the configured mirrors as well as directly;
// any other URL is fetched as it is.
func (s Source) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	return s.get(ctx, rawURL, 0)
}

// OpenWithLength is Open with the response's Content-Length, -1 when the
// server or mirror does not send one. It is what the in-app download of
// release assets (APK, installers, archives) uses, so the progress bar knows
// the total when it is available.
func (s Source) OpenWithLength(ctx context.Context, rawURL string) (io.ReadCloser, int64, error) {
	return s.open(ctx, rawURL, 0)
}

// Latest resolves the newest release from the repository's releases feed
// (the Atom document served from github.com, so mirrors cover it too).
// prereleases allows a pre-release tag; otherwise only stable tags are
// considered.
func (s Source) Latest(ctx context.Context, prereleases bool) (Release, error) {
	raw := s.githubBase() + "/releases.atom"
	body, err := s.get(ctx, raw, probeTimeout)
	if err != nil {
		return Release{}, fmt.Errorf("release feed: %w", err)
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, releasesLimit))
	if err != nil {
		return Release{}, fmt.Errorf("release feed: %w", err)
	}
	return parseFeed(data, prereleases)
}

// assetURL returns the GitHub download URL of an asset in a release tag.
func (s Source) assetURL(tag, name string) string {
	return s.githubBase() + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(name)
}

// ExternalURL rewrites a GitHub URL for opening in a browser: when mirror
// acceleration is on it uses the first mirror, otherwise GitHub itself.
// Browsers cannot fall back between sources, so this is the single URL a
// person opens.
func (s Source) ExternalURL(rawURL string) string {
	if s.MirrorEnabled == nil || !s.MirrorEnabled() || !strings.HasPrefix(rawURL, "https://github.com/") {
		return rawURL
	}
	for _, m := range s.mirrors() {
		m = strings.TrimRight(strings.TrimSpace(m), "/")
		if m != "" {
			return m + "/" + rawURL
		}
	}
	return rawURL
}

// AssetURL returns the GitHub download URL of an asset in a release tag.
func (s Source) AssetURL(tag, name string) string {
	return s.assetURL(tag, name)
}

// ReleasePageURL is the human-readable release page of tag, or the latest
// releases page when tag is empty.
func ReleasePageURL(tag string) string {
	base := "https://github.com/" + version.Repo + "/releases"
	if tag == "" {
		return base + "/latest"
	}
	return base + "/tag/" + url.PathEscape(version.Tag(tag))
}

// APKName is the release asset name of the side-loaded Android APK for abi.
func APKName(ver, abi string) string {
	return "roost-" + version.Normalize(ver) + "-" + abi + ".apk"
}

// DesktopAssetName is the release file a desktop build that cannot update
// itself downloads for goos and goarch: the DMG on macOS, the setup
// installer on Windows, and the portable archive on Linux.
func DesktopAssetName(goos, goarch, ver string) string {
	v := version.Normalize(ver)
	switch goos {
	case "darwin":
		return "roost-" + v + "-" + goarch + ".dmg"
	case "windows":
		return "roost-setup-" + v + "-" + goarch + ".exe"
	default:
		return "roost-" + v + "-" + goos + "-" + goarch + ".tar.gz"
	}
}

// AndroidABI maps a Go architecture to the Android ABI directory and APK
// suffix used in releases.
func AndroidABI(goarch string) string {
	switch goarch {
	case "arm64":
		return "arm64-v8a"
	case "arm":
		return "armeabi-v7a"
	case "amd64":
		return "x86_64"
	default:
		return "arm64-v8a"
	}
}

var releaseTagPattern = regexp.MustCompile(`^v?\d+(\.\d+)+([-+].+)?$`)

type atomFeed struct {
	Entries []struct {
		Links []struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// parseFeed returns the highest version among the release tags in a GitHub
// releases Atom feed, skipping pre-releases unless allowed.
func parseFeed(data []byte, prereleases bool) (Release, error) {
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return Release{}, fmt.Errorf("release feed: %w", err)
	}
	var best Release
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
			tag, err := url.PathUnescape(u.Path[i+len(marker):])
			if err != nil || !releaseTagPattern.MatchString(tag) {
				continue
			}
			v := version.Normalize(tag)
			if version.IsPrerelease(v) && !prereleases {
				continue
			}
			if best.Version == "" || version.Compare(v, best.Version) > 0 {
				best = Release{Version: v, Tag: version.Tag(v)}
			}
		}
	}
	if best.Version == "" {
		return Release{}, errors.New("release feed: no matching release")
	}
	return best, nil
}
