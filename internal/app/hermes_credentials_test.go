package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// headerRecorder answers every Hermes request with an error and records the
// headers it saw, so a test can tell which credential the adapter carried
// without knowing Hermes' login endpoints.
type headerRecorder struct {
	mu      sync.Mutex
	headers []http.Header
}

func (h *headerRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.headers = append(h.headers, r.Header.Clone())
	h.mu.Unlock()
	w.WriteHeader(http.StatusUnauthorized)
}

func (h *headerRecorder) saw(value string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, hdr := range h.headers {
		for _, values := range hdr {
			for _, v := range values {
				if v == value || v == "Bearer "+value {
					return true
				}
			}
		}
	}
	return false
}

// hermesProbe builds src through a and returns the headers the Hermes adapter
// sent for one listing call.
func hermesProbe(t *testing.T, a *App, src core.Source) *headerRecorder {
	t.Helper()
	rec := &headerRecorder{}
	srv := httptest.NewServer(rec)
	defer srv.Close()
	src.Addr = srv.URL
	ad, err := a.build(src)
	if err != nil {
		t.Fatalf("build %+v: %v", src, err)
	}
	defer ad.Close()
	_, _ = ad.List(context.Background())
	if len(rec.headers) == 0 {
		t.Fatalf("build %+v sent no request", src)
	}
	return rec
}

func hermesTestApp(t *testing.T, keys map[string]string) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.secrets = &testKeys{data: keys}
	return a
}

func TestHermesLegacyTokenReachesTheAdapter(t *testing.T) {
	a := hermesTestApp(t, map[string]string{"h1/token": "legacy-tok"})
	src := core.Source{ID: "h1", Kind: core.KindHermes, Name: "legacy"}
	if got := a.hermesToken(src); got != "legacy-tok" {
		t.Fatalf("hermesToken = %q, want legacy-tok", got)
	}
	if !hermesProbe(t, a, src).saw("legacy-tok") {
		t.Fatal("old data did not send the stored token to Hermes")
	}
}

func TestHermesAccountModeIgnoresStoredToken(t *testing.T) {
	a := hermesTestApp(t, map[string]string{
		"h2/token": "relay-tok",
		"h2/user":  "alice",
		"h2/pass":  "pw",
	})
	src := core.Source{ID: "h2", Kind: core.KindHermes, Name: "acct", HermesAuth: "account"}
	rec := hermesProbe(t, a, src)
	if rec.saw("relay-tok") {
		t.Fatal("account mode sent the relay token to Hermes")
	}
}

func TestHermesTokenModeDoesNotFallBackToLegacyToken(t *testing.T) {
	a := hermesTestApp(t, map[string]string{
		"h3/token": "old-tok",
		"h3/user":  "alice",
		"h3/pass":  "pw",
	})
	src := core.Source{ID: "h3", Kind: core.KindHermes, Name: "tok", HermesAuth: "token"}
	if got := a.hermesToken(src); got != "" {
		t.Fatalf("hermesToken = %q, want empty without hermes-token", got)
	}
	if hermesProbe(t, a, src).saw("old-tok") {
		t.Fatal("token mode fell back to the legacy token")
	}
}

func TestHermesAndRelayTokensAreSeparate(t *testing.T) {
	a := hermesTestApp(t, map[string]string{
		"h4/hermes-token": "hermes-A",
		"h4/token":        "relay-B",
	})
	src := core.Source{ID: "h4", Kind: core.KindHermes, Name: "split", Addr: "http://127.0.0.1:9119"}
	if got := a.hermesToken(src); got != "hermes-A" {
		t.Fatalf("hermesToken = %q, want hermes-A", got)
	}
	rec := hermesProbe(t, a, src)
	if !rec.saw("hermes-A") || rec.saw("relay-B") {
		t.Fatal("Hermes adapter did not use its own token")
	}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	s.InventoryOrder = []string{"hermes"}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, target := range a.relayTargets(a.settings.Get()) {
		if target.Kind != "hermes" {
			continue
		}
		found = true
		if target.Token != "hermes-A" {
			t.Fatalf("relay hermes target token = %q, want hermes-A", target.Token)
		}
	}
	if !found {
		t.Fatal("relayTargets listed no hermes target")
	}
}
