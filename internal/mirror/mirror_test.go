package mirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeRT answers requests from a URL->status table and records every request
// in order, so tests can see which candidate was tried first.
type fakeRT struct {
	mu     sync.Mutex
	seen   []string
	status map[string]int
	body   map[string]string
}

func newFakeRT() *fakeRT {
	return &fakeRT{status: map[string]int{}, body: map[string]string{}}
}

func (f *fakeRT) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	f.mu.Lock()
	f.seen = append(f.seen, u)
	code, ok := f.status[u]
	if !ok {
		code = http.StatusNotFound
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

func (f *fakeRT) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *fakeRT) client() *http.Client { return &http.Client{Transport: f} }

const ghURL = "https://github.com/vst93/roost/releases.atom"

func TestAutoProbesDirectThenFallsBackToMirrors(t *testing.T) {
	rt := newFakeRT()
	rt.status[ghURL] = http.StatusServiceUnavailable
	m1 := "https://m1.test/" + ghURL
	m2 := "https://m2.test/" + ghURL
	rt.status[m1] = http.StatusBadGateway
	rt.status[m2] = http.StatusOK
	rt.body[m2] = "ok"

	data, err := Get(context.Background(), Options{
		Client:  rt.client(),
		Mode:    Auto,
		Mirrors: []string{"https://m1.test", "https://m2.test"},
	}, ghURL, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "ok" {
		t.Fatalf("data = %q, want ok", data)
	}
	got := rt.requests()
	want := []string{ghURL, m1, m2}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}

func TestDirectOnlyNeverTouchesMirrors(t *testing.T) {
	rt := newFakeRT()
	rt.status[ghURL] = http.StatusServiceUnavailable
	m := "https://m.test/" + ghURL
	rt.status[m] = http.StatusOK
	rt.body[m] = "mirror"

	_, err := Get(context.Background(), Options{
		Client:  rt.client(),
		Mode:    DirectOnly,
		Mirrors: []string{"https://m.test"},
	}, ghURL, 1<<20)
	if err == nil {
		t.Fatal("DirectOnly succeeded through a mirror")
	}
	for _, req := range rt.requests() {
		if strings.Contains(req, "m.test") {
			t.Fatalf("requests = %v, mirror contacted", rt.requests())
		}
	}
}

func TestMirrorsOnlySkipsDirect(t *testing.T) {
	rt := newFakeRT()
	m := "https://m.test/" + ghURL
	rt.status[m] = http.StatusOK
	rt.body[m] = "mirror"

	data, err := Get(context.Background(), Options{
		Client:  rt.client(),
		Mode:    MirrorsOnly,
		Mirrors: []string{"https://m.test"},
	}, ghURL, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "mirror" {
		t.Fatalf("data = %q", data)
	}
	got := rt.requests()
	if len(got) != 1 || got[0] != m {
		t.Fatalf("requests = %v, want only %s", got, m)
	}
}

func TestPreferTriesMirrorBeforeDirect(t *testing.T) {
	rt := newFakeRT()
	m := "https://m.test/" + ghURL
	rt.status[m] = http.StatusOK
	rt.body[m] = "mirror"
	rt.status[ghURL] = http.StatusOK
	rt.body[ghURL] = "direct"

	data, err := Get(context.Background(), Options{
		Client:  rt.client(),
		Mode:    Prefer,
		Mirrors: []string{"https://m.test"},
	}, ghURL, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "mirror" {
		t.Fatalf("data = %q, want mirror", data)
	}
	got := rt.requests()
	if len(got) != 1 || got[0] != m {
		t.Fatalf("requests = %v, want only the mirror", got)
	}
}

func TestRouteRemembersWinnerAndForgetsOnFailure(t *testing.T) {
	rt := newFakeRT()
	rt.status[ghURL] = http.StatusServiceUnavailable
	m := "https://m.test/" + ghURL
	rt.status[m] = http.StatusOK
	rt.body[m] = "mirror"

	route := &Route{}
	opts := Options{
		Client:  rt.client(),
		Mode:    Auto,
		Mirrors: []string{"https://m.test"},
		Route:   route,
	}
	for i := 0; i < 2; i++ {
		if _, err := Get(context.Background(), opts, ghURL, 1<<20); err != nil {
			t.Fatal(err)
		}
	}
	got := rt.requests()
	want := []string{ghURL, m, m}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	// The remembered mirror dying makes the next call fall back to direct.
	rt.mu.Lock()
	rt.status[ghURL] = http.StatusOK
	rt.body[ghURL] = "direct"
	rt.status[m] = http.StatusBadGateway
	rt.mu.Unlock()
	data, err := Get(context.Background(), opts, ghURL, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "direct" {
		t.Fatalf("data = %q, want direct after mirror failure", data)
	}
	// Reset forgets the winner: the next call probes direct first again.
	rt.mu.Lock()
	rt.status[ghURL] = http.StatusServiceUnavailable
	rt.status[m] = http.StatusOK
	rt.mu.Unlock()
	route.Reset()
	if _, err := Get(context.Background(), opts, ghURL, 1<<20); err != nil {
		t.Fatal(err)
	}
	got = rt.requests()
	last := got[len(got)-2:]
	if last[0] != ghURL || last[1] != m {
		t.Fatalf("requests after reset = %v, want direct then mirror", got)
	}
}

func TestAbortStopsWalk(t *testing.T) {
	rt := newFakeRT()
	rt.status[ghURL] = http.StatusServiceUnavailable
	m := "https://m.test/" + ghURL
	rt.status[m] = http.StatusOK

	err := Do(context.Background(), Options{
		Client:  rt.client(),
		Mode:    Auto,
		Mirrors: []string{"https://m.test"},
	}, ghURL, func(*http.Response) error {
		return fmt.Errorf("bad bytes: %w", Abort)
	})
	if !errors.Is(err, Abort) {
		t.Fatalf("err = %v, want Abort", err)
	}
	got := rt.requests()
	if len(got) != 2 || got[0] != ghURL || got[1] != m {
		t.Fatalf("requests = %v, want direct then the mirror where Abort stopped the walk", got)
	}
}

func TestNonGitHubURLIsFetchedDirectly(t *testing.T) {
	rt := newFakeRT()
	raw := "https://example.com/file.zip"
	rt.status[raw] = http.StatusOK
	rt.body[raw] = "bytes"

	data, err := Get(context.Background(), Options{
		Client:  rt.client(),
		Mode:    Auto,
		Mirrors: []string{"https://m.test"},
	}, raw, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "bytes" {
		t.Fatalf("data = %q", data)
	}
	if got := rt.requests(); len(got) != 1 || got[0] != raw {
		t.Fatalf("requests = %v, want the direct URL only", got)
	}
}
