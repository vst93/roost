package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestRemoteHistoryHostSwitchFiltersAndCaches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "saved.jsonl")
	body := `{"type":"session","id":"fixture"}
{"type":"message","message":{"role":"user","content":"remote hello"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/history/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"sessions": []core.Session{{ID: path, Title: "Remote saved", Agent: "pi", ReadOnly: true, Updated: time.Unix(100, 0)}}})
		case "/v1/history/transcript":
			page := adapter.TranscriptPage{Events: []core.Event{{ID: "1", Kind: core.EventMessage, Role: core.RoleUser, Text: "remote hello"}}}
			_ = json.NewEncoder(w).Encode(page)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.cache = store.OpenCache(filepath.Dir(a.settings.Path()))
	s := a.settings.Get()
	s.Sources = []core.Source{{ID: "edge", Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "relay-http", Addr: srv.URL, ConnectionID: "c1"}}
	s.Access = map[core.SourceID]store.SourceAccess{"edge": {Disabled: false}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	// local fixture
	localDir := t.TempDir()
	localPath := filepath.Join(localDir, "local.jsonl")
	_ = os.WriteFile(localPath, []byte(`{"type":"session","id":"local"}
{"type":"message","message":{"role":"user","content":"local hello"}}
`), 0o644)
	a.client.Add(t.Context(), core.Source{ID: "local-history-pi", Kind: core.KindPi, Name: "Pi", Addr: localDir}, a.build)
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) > 0 })
	a.setInventory(inventoryHistory)
	hosts := a.historyHosts()
	if len(hosts) != 2 || hosts[0].ID != "local" || hosts[1].ID != "remote:c1" {
		t.Fatalf("hosts = %+v", hosts)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("local hello") || tt.HasText("Remote saved") {
		t.Fatalf("local history view mismatch: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTab, "Edge"); !ok {
		t.Fatalf("no host switch: %v", tt.Texts())
	}
	tt.Click("Edge")
	waitForApp(t, a, func() bool { return len(a.client.SessionsOf("remote-history-c1")) > 0 })
	tt.Frame()
	if !tt.HasText("Remote saved") || tt.HasText("local hello") {
		t.Fatalf("remote history view mismatch: %v", tt.Texts())
	}
	// The remote row opens its transcript through the relay history API.
	if err := tt.Click("Remote saved"); err != nil {
		t.Fatal(err)
	}
	waitLoad(t, a)
	tt.Frame()
	if !tt.HasText("remote hello") {
		t.Fatalf("remote transcript missing: %v", tt.Texts())
	}

	// Return to this device, then make the remote unavailable. The cached
	// rows must paint again when the host is selected, even though the list
	// request fails. Leave the open transcript first so the old host source
	// is allowed to detach.
	a.hasSel.Set(false)
	a.selected.Set(core.SessionKey{})
	a.selectHistoryHost(historyHostLocal)
	a.refresh()
	tt.Frame()
	host := a.historyHosts()[1]
	src := a.remoteHistorySourceFor(host)
	if _, ok := a.cache.SourceSessions(src.ID, cacheSourceFingerprint(src)); !ok {
		t.Fatal("remote history listing was not cached")
	}
	waitForApp(t, a, func() bool { _, ok := a.client.Conn(src.ID); return !ok })
	srv.Close()
	tt.Click("Edge")
	tt.Frame()
	if len(a.client.SessionsOf(src.ID)) == 0 {
		t.Fatalf("cached remote rows were not seeded when switching back")
	}
	if !tt.HasText("Remote saved") {
		t.Fatalf("cached remote history missing: %v", tt.Texts())
	}
}

func TestPhoneHistoryOmitsLocalHostAndDefaultsToRemote(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	a.settings.Update(func(s *store.Settings) {
		s.Sources = []core.Source{{ID: "edge", Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "127.0.0.1", SSHPort: 1, ConnectionID: "c1"}}
	})
	hosts := a.historyHosts()
	if len(hosts) != 1 || hosts[0].Local || hosts[0].ID != "remote:c1" || hosts[0].Name != "Edge" {
		t.Fatalf("phone history hosts = %+v", hosts)
	}
	if got := a.activeHistoryHostID(); got != "remote:c1" {
		t.Fatalf("phone history default host = %q", got)
	}
}
