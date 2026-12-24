package updater

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeTransport answers requests from a URL->response table and records the
// order of every request, so tests can see which source was tried first.
type fakeTransport struct {
	mu        sync.Mutex
	seen      []string
	status    map[string]int
	body      map[string]string
	defStatus int
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{status: map[string]int{}, body: map[string]string{}, defStatus: http.StatusNotFound}
}

func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	f.mu.Lock()
	f.seen = append(f.seen, u)
	code, ok := f.status[u]
	if !ok {
		code = f.defStatus
	}
	body := f.body[u]
	f.mu.Unlock()
	return &http.Response{
		StatusCode:    code,
		Status:        http.StatusText(code),
		Body:          io.NopCloser(strings.NewReader(body)),
		Header:        make(http.Header),
		Request:       req,
		ContentLength: int64(len(body)),
	}, nil
}

func (f *fakeTransport) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func testSource(rt http.RoundTripper, mirrors []string, mirrorFirst bool) Source {
	return Source{
		Mirrors:     mirrors,
		MirrorFirst: func() bool { return mirrorFirst },
		Client:      &http.Client{Transport: rt},
		Target:      "linux-amd64",
	}
}

const gh = "https://github.com/vst93/roost"

func TestSourceFallsBackToMirrorForStableManifest(t *testing.T) {
	rt := newFakeTransport()
	manifest := `{"version":"0.4.0"}`
	rt.body[gh+"/releases/latest/download/update-linux-amd64.json"] = "" // placeholder overwritten below
	delete(rt.body, gh+"/releases/latest/download/update-linux-amd64.json")
	// Direct GitHub fails with 503; the first mirror answers.
	rt.status[gh+"/releases/latest/download/update-linux-amd64.json"] = http.StatusServiceUnavailable
	mirrorURL := "https://mirror.test/" + gh + "/releases/latest/download/update-linux-amd64.json"
	rt.status[mirrorURL] = http.StatusOK
	rt.body[mirrorURL] = manifest

	src := testSource(rt, []string{"https://mirror.test"}, false)
	body, err := src.Manifest(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	body.Close()
	if string(got) != manifest {
		t.Fatalf("manifest = %q", got)
	}
	reqs := rt.requests()
	if len(reqs) != 2 || reqs[0] != gh+"/releases/latest/download/update-linux-amd64.json" || reqs[1] != mirrorURL {
		t.Fatalf("requests = %v, want GitHub first then mirror", reqs)
	}
}

func TestSourceMirrorFirstPrefersMirror(t *testing.T) {
	rt := newFakeTransport()
	mirrorURL := "https://mirror.test/" + gh + "/releases/latest/download/update-linux-amd64.json"
	rt.status[mirrorURL] = http.StatusOK
	rt.body[mirrorURL] = `{"version":"0.4.0"}`
	src := testSource(rt, []string{"https://mirror.test"}, true)
	body, err := src.Manifest(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	reqs := rt.requests()
	if len(reqs) != 1 || reqs[0] != mirrorURL {
		t.Fatalf("requests = %v, want only the mirror", reqs)
	}
}

func TestSourcePrereleaseManifestUsesFeedTag(t *testing.T) {
	rt := newFakeTransport()
	feed := `<?xml version="1.0"?><feed>
<entry><link rel="alternate" href="https://github.com/vst93/roost/releases/tag/v0.4.0-preview.2"/></entry>
<entry><link rel="alternate" href="https://github.com/vst93/roost/releases/tag/v0.4.0-preview.10"/></entry>
<entry><link rel="alternate" href="https://github.com/vst93/roost/releases/tag/v0.3.12"/></entry>
<entry><link rel="alternate" href="https://github.com/vst93/roost/releases/tag/legacy%2Fasuka-0.2.12"/></entry>
</feed>`
	rt.status[gh+"/releases.atom"] = http.StatusOK
	rt.body[gh+"/releases.atom"] = feed
	wantManifest := gh + "/releases/download/v0.4.0-preview.10/update-linux-amd64.json"
	rt.status[wantManifest] = http.StatusOK
	rt.body[wantManifest] = `{"version":"0.4.0-preview.10"}`

	src := testSource(rt, []string{}, false)
	body, err := src.Manifest(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	body.Close()
	if string(got) != `{"version":"0.4.0-preview.10"}` {
		t.Fatalf("manifest = %q", got)
	}
}

func TestParseFeedSelectsStableByDefault(t *testing.T) {
	feed := []byte(`<feed>
<entry><link href="https://github.com/vst93/roost/releases/tag/v0.4.0-preview.1"/></entry>
<entry><link href="https://github.com/vst93/roost/releases/tag/v0.3.12"/></entry>
<entry><link href="https://github.com/vst93/roost/releases/tag/v0.3.3"/></entry>
</feed>`)
	stable, err := parseFeed(feed, false)
	if err != nil {
		t.Fatal(err)
	}
	if stable.Version != "0.3.12" || stable.Tag != "v0.3.12" {
		t.Fatalf("stable = %+v, want 0.3.12", stable)
	}
	pre, err := parseFeed(feed, true)
	if err != nil {
		t.Fatal(err)
	}
	if pre.Version != "0.4.0-preview.1" {
		t.Fatalf("prerelease = %+v, want 0.4.0-preview.1", pre)
	}
}

func TestSourceOpenPrefersMirrorAndFallsBack(t *testing.T) {
	rt := newFakeTransport()
	archive := gh + "/releases/download/v0.4.0/roost-0.4.0-linux-amd64.tar.gz"
	mirrorURL := "https://mirror.test/" + archive
	rt.status[mirrorURL] = http.StatusBadGateway
	rt.status[archive] = http.StatusOK
	rt.body[archive] = "archive-bytes"

	src := testSource(rt, []string{"https://mirror.test"}, true)
	body, err := src.Open(context.Background(), archive)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	body.Close()
	if string(got) != "archive-bytes" {
		t.Fatalf("archive = %q", got)
	}
	reqs := rt.requests()
	if len(reqs) != 2 || reqs[0] != mirrorURL || reqs[1] != archive {
		t.Fatalf("requests = %v, want mirror then GitHub", reqs)
	}
}

func TestSourceExternalURLAndAssetNames(t *testing.T) {
	src := testSource(newFakeTransport(), []string{"https://mirror.test/"}, true)
	raw := gh + "/releases/download/v0.4.0/roost-0.4.0-arm64-v8a.apk"
	if got := src.ExternalURL(raw); got != "https://mirror.test/"+raw {
		t.Fatalf("ExternalURL = %q", got)
	}
	direct := testSource(newFakeTransport(), []string{"https://mirror.test"}, false)
	if got := direct.ExternalURL(raw); got != raw {
		t.Fatalf("ExternalURL without mirror = %q", got)
	}
	if got := APKName("v0.4.0", AndroidABI("arm64")); got != "roost-0.4.0-arm64-v8a.apk" {
		t.Fatalf("APK name = %q", got)
	}
	if got := AndroidABI("amd64"); got != "x86_64" {
		t.Fatalf("amd64 ABI = %q", got)
	}
	if got := ReleasePageURL("0.4.0"); got != gh+"/releases/tag/v0.4.0" {
		t.Fatalf("release page = %q", got)
	}
	if got := ReleasePageURL(""); got != gh+"/releases/latest" {
		t.Fatalf("latest release page = %q", got)
	}
}

func TestInstallKindClassification(t *testing.T) {
	cases := []struct {
		goos      string
		dev, self bool
		want      Kind
	}{
		{"js", false, false, KindWeb},
		{"linux", true, false, KindDev},
		{"android", false, false, KindAndroid},
		{"linux", false, true, KindSelf},
		{"darwin", false, true, KindSelf},
		{"windows", false, false, KindManual},
	}
	for _, tc := range cases {
		if got := classify(tc.goos, tc.dev, tc.self); got != tc.want {
			t.Errorf("classify(%s, dev=%v, self=%v) = %s, want %s", tc.goos, tc.dev, tc.self, got, tc.want)
		}
	}
	for _, p := range []string{"/usr/bin/roost", "/opt/roost/roost", "/nix/store/x/bin/roost", "/snap/roost/current/roost", "/home/linuxbrew/.linuxbrew/bin/roost"} {
		if !isPackagePath(p) {
			t.Errorf("%s should be a package-manager path", p)
		}
	}
	for _, p := range []string{"/home/me/.local/bin/roost", "/Applications/roost.app/Contents/MacOS/roost"} {
		if isPackagePath(p) {
			t.Errorf("%s should not be a package-manager path", p)
		}
	}
	if !isWindowsAppsPath(`C:\Program Files\WindowsApps\Roost_1.0\roost.exe`) {
		t.Error("WindowsApps path not recognized")
	}
}

func TestSourceOpenWithLengthReportsSizeAndUnknown(t *testing.T) {
	rt := newFakeTransport()
	asset := gh + "/releases/download/v0.4.0/roost-0.4.0-linux-amd64.tar.gz"
	rt.status[asset] = http.StatusOK
	rt.body[asset] = "12345678"
	src := testSource(rt, []string{}, false)
	body, n, err := src.OpenWithLength(context.Background(), asset)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if n != 8 {
		t.Fatalf("OpenWithLength size = %d, want 8", n)
	}
	// A response without Content-Length reports -1, which the UI treats as an
	// unknown total.
	unknown := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Status:        http.StatusText(http.StatusOK),
			Body:          io.NopCloser(strings.NewReader("abc")),
			Header:        make(http.Header),
			Request:       req,
			ContentLength: -1,
		}, nil
	})
	src = testSource(unknown, []string{}, false)
	body, n, err = src.OpenWithLength(context.Background(), asset)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if n != -1 {
		t.Fatalf("OpenWithLength without Content-Length = %d, want -1", n)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDesktopAssetName(t *testing.T) {
	cases := []struct {
		goos, goarch, ver, want string
	}{
		{"darwin", "arm64", "v0.4.0", "roost-0.4.0-arm64.dmg"},
		{"windows", "amd64", "0.4.0", "roost-setup-0.4.0-amd64.exe"},
		{"linux", "arm64", "0.4.0-preview.1", "roost-0.4.0-preview.1-linux-arm64.tar.gz"},
	}
	for _, tc := range cases {
		if got := DesktopAssetName(tc.goos, tc.goarch, tc.ver); got != tc.want {
			t.Errorf("DesktopAssetName(%s, %s, %s) = %q, want %q", tc.goos, tc.goarch, tc.ver, got, tc.want)
		}
	}
}
