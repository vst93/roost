package app

import (
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"testing"
)

func TestSourceSectionDoesNotMigrateLegacyConfiguration(t *testing.T) {
	s := store.Settings{Access: map[core.SourceID]store.SourceAccess{"found": {Local: true}}}
	cases := []struct {
		src  core.Source
		want settingsSection
	}{
		{core.Source{ID: "found", Kind: core.KindHermes, Addr: "http://127.0.0.1:9119"}, settingsLocal},
		{core.Source{ID: "local", Kind: core.KindHermes, Addr: "http://localhost:9119"}, settingsAdvanced},
		{core.Source{ID: "ipv6", Kind: core.KindHermes, Addr: "http://[::1]:9119"}, settingsAdvanced},
		{core.Source{ID: "default", Kind: core.KindHermes}, settingsAdvanced},
		{core.Source{ID: "socket", Kind: core.KindHerdrCore, Addr: "/tmp/fixture.sock"}, settingsAdvanced},
		{core.Source{ID: "history", Kind: core.KindClaude, Addr: "/tmp/history"}, settingsAdvanced},
		{core.Source{ID: "legacy", Kind: core.KindHermes, Addr: "https://configured.invalid"}, settingsRemote},
		{core.Source{ID: "lan", Kind: core.KindHermes, Addr: "http://192.0.2.1:9119"}, settingsRemote},
		{core.Source{ID: "tunnel", Kind: core.KindHermes, Addr: "http://127.0.0.1:1234", Remote: true}, settingsRemote},
		{core.Source{ID: "hub", ViaHub: "saved"}, settingsRemote},
	}
	for _, tc := range cases {
		before := tc.src
		if got := sourceSection(s, tc.src); got != tc.want {
			t.Errorf("%s: %v", tc.src.ID, got)
		}
		if tc.src != before {
			t.Fatal("classification changed configuration")
		}
	}
}
func TestRemoteAddressValidationDoesNotDial(t *testing.T) {
	for _, addr := range []string{"https://configured.invalid", "http://127.0.0.1:1234", "https://[::1]:1234/base"} {
		if err := validateRemoteSource(core.Source{Kind: core.KindHermes, Addr: addr}); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"", "configured.invalid", "file:///tmp/service", "https://private@configured.invalid", "https://configured.invalid?token=private", "https://configured.invalid#secret"} {
		if err := validateRemoteSource(core.Source{Kind: core.KindHermes, Addr: addr}); err == nil {
			t.Error("accepted invalid address")
		}
	}
}

func TestRemoteRemoveSaveFailureKeepsConfiguration(t *testing.T) {
	a := newTestNoSource(t)
	src := core.Source{ID: "remote", Kind: core.KindHermes, Remote: true, Addr: "http://127.0.0.1:1"}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	path := a.settings.Path()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	before := a.client
	a.removeSource(src.ID)
	if a.form.err == nil || a.client != before || len(a.settings.Get().Sources) != 1 {
		t.Fatal("failed removal changed saved/runtime state")
	}
}
