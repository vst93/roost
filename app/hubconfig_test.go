package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// fakeStore is localStorage in the host tests: a map, with the two keys the hub
// settings use.
type fakeStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (f *fakeStore) Get(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m[key]
}

func (f *fakeStore) Set(key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = make(map[string]string, 2)
	}
	f.m[key] = value
	return nil
}

func (f *fakeStore) all() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string, len(f.m))
	for k, v := range f.m {
		out[k] = v
	}
	return out
}

// getenvFrom is a fake environment: only the keys it is given exist.
func getenvFrom(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

// TestResolveHubConfigPrecedence is the one rule, all four ways: runtime env
// beats a link-time default, which beats the store; an empty value counts as
// unset, so a page that saved only a token still takes the environment's URL.
func TestResolveHubConfigPrecedence(t *testing.T) {
	store := &fakeStore{}
	_ = store.Set(hubURLKey, "http://stored:7799")
	_ = store.Set(hubTokenKey, "stored-token")

	// No environment, no link default: the store is all there is.
	got := resolveHubConfig(getenvFrom(nil), store)
	if got.URL != "http://stored:7799" || got.Token != "stored-token" {
		t.Errorf("store only = %+v, want the stored pair", got)
	}
	if !got.configured() {
		t.Error("the stored pair is not configured")
	}

	// The environment wins over the store, key by key.
	got = resolveHubConfig(getenvFrom(map[string]string{"ROOST_HUB": "127.0.0.1:8000"}), store)
	if got.URL != "http://127.0.0.1:8000" {
		t.Errorf("URL = %q, want the environment's (normalized)", got.URL)
	}
	if got.Token != "stored-token" {
		t.Errorf("token = %q, want the store's (the environment has none)", got.Token)
	}

	// The link-time default sits between the two.
	oldURL, oldToken := linkHubURL, linkHubToken
	linkHubURL, linkHubToken = "http://linked:7799", "linked-token"
	t.Cleanup(func() { linkHubURL, linkHubToken = oldURL, oldToken })

	got = resolveHubConfig(getenvFrom(nil), store)
	if got.URL != "http://linked:7799" || got.Token != "linked-token" {
		t.Errorf("link default = %+v, want the linked pair over the store's", got)
	}
	got = resolveHubConfig(getenvFrom(map[string]string{"ROOST_HUB": "http://env:1", "ROOST_TOKEN": "env-token"}), store)
	if got.URL != "http://env:1" || got.Token != "env-token" {
		t.Errorf("environment = %+v, want the environment's pair", got)
	}

	// A desktop build has no store at all: nothing is persisted.
	got = resolveHubConfig(getenvFrom(nil), nil)
	if got.URL != "http://linked:7799" || got.Token != "linked-token" {
		t.Errorf("nil store = %+v, want the link defaults only", got)
	}
}

func TestResolveHubConfigEmptyStoreIsUnset(t *testing.T) {
	got := resolveHubConfig(getenvFrom(map[string]string{"ROOST_HUB": "  ", "ROOST_TOKEN": ""}), &fakeStore{})
	if got.URL != "" || got.Token != "" {
		t.Errorf("config = %+v, want empty", got)
	}
	if got.configured() {
		t.Error("an empty config reports configured")
	}
}

// TestNormalizeHubURL: what a person types becomes a base URL.
func TestNormalizeHubURL(t *testing.T) {
	cases := map[string]string{
		"":                       "",
		"127.0.0.1:7799":         "http://127.0.0.1:7799",
		"http://127.0.0.1:7799":  "http://127.0.0.1:7799",
		"http://127.0.0.1:7799/": "http://127.0.0.1:7799",
		" https://hub.example/ ": "https://hub.example",
		"localhost:7799":         "http://localhost:7799",
	}
	for in, want := range cases {
		if got := normalizeHubURL(in); got != want {
			t.Errorf("normalizeHubURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestWebConfigFromStore is ④: on the web the token comes from localStorage
// (roost.hub / roost.token) when the environment has none — and the app really
// authenticates with it against a hub.
func TestWebConfigFromStore(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "stored-token")

	store := &fakeStore{}
	_ = store.Set(hubURLKey, server.URL)
	_ = store.Set(hubTokenKey, "stored-token")

	cfg := webConfig(getenvFrom(nil), store)
	if cfg.showHermes {
		t.Error("the web build offers a Hermes section: a browser cannot reach a loopback service")
	}
	if cfg.settings.Hub.URL != server.URL || cfg.settings.Hub.Token != "stored-token" {
		t.Errorf("panel opens with %+v, want the stored pair", cfg.settings.Hub)
	}
	src, ok := cfg.src.(*httpSource)
	if !ok || src == nil {
		t.Fatalf("src = %T, want the stored hub's httpSource", cfg.src)
	}
	if src.token != "stored-token" {
		t.Errorf("token = %q, want the stored one", src.token)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sessions, err := src.Sessions(ctx)
	if err != nil {
		t.Fatalf("Sessions with the stored token: %v", err)
	}
	if len(sessions) != 2 {
		t.Errorf("sessions = %d, want 2", len(sessions))
	}
}

// TestWebConfigWithoutHub: first run on the web — no environment, no store.
// There is no Source (so the app says "Set a hub to continue"), the panel is
// there, and Save refuses half a config.
func TestWebConfigWithoutHub(t *testing.T) {
	cfg := webConfig(getenvFrom(nil), &fakeStore{})
	if cfg.src != nil {
		t.Errorf("src = %T, want nil with no hub configured", cfg.src)
	}
	if cfg.showHermes {
		t.Error("the web build offers a Hermes section")
	}
	if _, err := cfg.connectHub(endpoint{URL: "http://127.0.0.1:7799"}); err == nil ||
		err.Error() != errHubIncomplete().Error() {
		t.Errorf("connect without a token = %v, want errHubIncomplete", err)
	}
	if _, err := cfg.connectHub(endpoint{URL: "http://127.0.0.1:7799", Token: "t"}); err != nil {
		t.Errorf("connect with both = %v, want a Source", err)
	}

	// Saving writes both keys, normalized.
	store := &fakeStore{}
	cfg = webConfig(getenvFrom(nil), store)
	if err := cfg.saveSettings(appSettings{Hub: endpoint{URL: normalizeHubURL("127.0.0.1:7799"), Token: "t"}}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := store.all(); got[hubURLKey] != "http://127.0.0.1:7799" || got[hubTokenKey] != "t" {
		t.Errorf("store = %v, want roost.hub/roost.token", got)
	}
}
