package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func loadLegacySettings(t *testing.T, body string) (*App, store.Settings) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.settings = f
	return a, f.Get()
}

const legacyThreeSources = `{
  "sources": [
    {"id": "cloud", "kind": "hermes", "name": "Cloud", "addr": "https://fixture.invalid", "remote": true},
    {"id": "build", "kind": "herdr-tui", "name": "Build", "remote": true, "transport": "relay-http", "addr": "https://fixture.invalid"},
    {"id": "core", "kind": "herdr-core", "name": "Core", "remote": true, "transport": "relay-http", "addr": "https://fixture.invalid"}
  ],
  "access": {
    "cloud": {"disabled": true},
    "build": {},
    "core": {"disabled": true}
  },
  "theme": "dark"
}
`

func TestLegacyThreeSourcesKeepIDsOwnersAndEnabledState(t *testing.T) {
	a, s := loadLegacySettings(t, legacyThreeSources)
	if len(s.Sources) != 3 {
		t.Fatalf("sources = %+v, want 3", s.Sources)
	}
	wantIDs := []core.SourceID{"cloud", "build", "core"}
	for i, src := range s.Sources {
		if src.ID != wantIDs[i] || src.ConnectionID != "" {
			t.Fatalf("source %d = %+v, want legacy id %q with empty connection", i, src, wantIDs[i])
		}
		if got := secretOwner(src); got != src.ID {
			t.Fatalf("%s secret owner = %q, want own id", src.ID, got)
		}
	}
	for _, id := range wantIDs {
		wantEnabled := id == "build"
		if got := s.Enabled(id); got != wantEnabled {
			t.Fatalf("%s enabled = %v, want %v", id, got, wantEnabled)
		}
	}
	groups := groupSources(s.Sources)
	if len(groups) != 3 {
		t.Fatalf("legacy sources grouped into %d groups, want 3 separate rows", len(groups))
	}
	visible := visibleEnabledSources(s, nil)
	if len(visible) != 1 || visible[0].ID != "build" {
		t.Fatalf("visibleEnabledSources = %+v, want only build", visible)
	}
	targets := a.relayTargets(s)
	if len(targets) != 0 {
		t.Fatalf("remote legacy sources shared through local relay: %+v", targets)
	}
	// A local legacy hermes source kept its own target id, unchanged by the
	// grouping change.
	local := store.Settings{Sources: []core.Source{
		{ID: "h1", Kind: core.KindHermes, Addr: "http://127.0.0.1:9119"},
		{ID: "t1", Kind: core.KindHerdrTUI, Addr: "/tmp/a.sock"},
	}}
	localTargets := a.relayTargets(local)
	ids := map[string]bool{}
	for _, target := range localTargets {
		ids[target.ID] = true
	}
	for _, want := range []string{"h1", "t1", "herdr-tui"} {
		if !ids[want] {
			t.Fatalf("legacy relay targets %v lack %q", ids, want)
		}
	}
	if len(groupSources(local.Sources)) != 2 {
		t.Fatalf("legacy local sources grouped together: %+v", groupSources(local.Sources))
	}
}

func TestLegacyAndConnectionSourcesCoexist(t *testing.T) {
	base := "c600"
	legacy := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "https://fixture.invalid"}
	hermes := core.Source{ID: core.SourceID(base), ConnectionID: base, Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	tui := core.Source{ID: core.SourceID(base + "-herdr-tui"), ConnectionID: base, Kind: core.KindHerdrTUI, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	a := settingsSourcesApp(t, settingsRemote, legacy, hermes, tui)
	groups := groupSources(a.settings.Get().Sources)
	if len(groups) != 2 {
		t.Fatalf("groups = %+v, want legacy row plus one connection row", groups)
	}
	if len(groups[0].Sources) != 1 || groups[0].Sources[0].ID != "cloud" {
		t.Fatalf("legacy row = %+v", groups[0])
	}
	if len(groups[1].Sources) != 2 || groups[1].ID != core.SourceID(base) {
		t.Fatalf("connection row = %+v", groups[1])
	}
	// Disabling the connection leaves the legacy source alone.
	a.setSourceEnabled(tui, false)
	s := a.settings.Get()
	if !s.Enabled("cloud") {
		t.Fatal("disabling a connection disabled the legacy source")
	}
	for _, src := range []core.Source{hermes, tui} {
		if s.Enabled(src.ID) {
			t.Fatalf("%s stayed enabled after group disable", src.ID)
		}
	}
	// Deleting the connection removes only its siblings.
	a.removeSource(tui.ID)
	s = a.settings.Get()
	if len(s.Sources) != 1 || s.Sources[0].ID != "cloud" {
		t.Fatalf("sources after deleting the connection = %+v, want only the legacy source", s.Sources)
	}
}
