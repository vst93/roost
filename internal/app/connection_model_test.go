package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestLegacySettingsSourceLoadsWithoutConnectionIDRewrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	legacy := `{
  "sources": [
    {"id": "cloud", "kind": "hermes", "name": "Cloud", "addr": "https://fixture.invalid", "remote": true}
  ],
  "theme": "dark"
}
`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := f.Get()
	if len(s.Sources) != 1 || s.Sources[0].ConnectionID != "" || s.Sources[0].ID != "cloud" {
		t.Fatalf("legacy load = %+v, want empty connection ID and original source ID", s.Sources)
	}
	if got := secretOwner(s.Sources[0]); got != "cloud" {
		t.Fatalf("legacy secret owner = %q, want cloud", got)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != legacy {
		t.Fatal("loading legacy settings rewrote the file")
	}
}

func TestNewConnectionSavesThreeSiblingsWithStableIDsAndSharedFields(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	keys := &testKeys{data: map[string]string{}}
	a.secrets = keys
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	a.form.transport.Set(1)
	a.setFormKinds([]core.SourceKind{core.KindHermes, core.KindHerdrTUI, core.KindHerdrCore})
	a.form.name.Set("Edge")
	a.form.sshHost.Set("127.0.0.1")
	a.form.sshPort.Set("1")
	a.form.hermesToken.Set("secret-token")
	a.kindDraft(core.KindHermes).sshRemoteAddr.Set("127.0.0.1:9119")
	a.kindDraft(core.KindHerdrTUI).sshRemoteAddr.Set("/tmp/herdr.sock")
	a.kindDraft(core.KindHerdrCore).sshRemoteAddr.Set("/tmp/herdr-core.sock")
	a.saveSource()
	if a.form.err != nil {
		t.Fatalf("save failed: %v", a.form.err)
	}
	s := a.settings.Get()
	if len(s.Sources) != 3 {
		t.Fatalf("saved %d sources, want 3 siblings: %+v", len(s.Sources), s.Sources)
	}
	base := s.Sources[0].ConnectionID
	if !regexp.MustCompile(`^c[0-9]+$`).MatchString(base) {
		t.Fatalf("connection ID = %q, want c<unixnano>", base)
	}
	wantID := map[core.SourceKind]core.SourceID{
		core.KindHermes:    core.SourceID(base),
		core.KindHerdrTUI:  core.SourceID(base + "-herdr-tui"),
		core.KindHerdrCore: core.SourceID(base + "-herdr-core"),
	}
	wantRemote := map[core.SourceKind]string{
		core.KindHermes:    "127.0.0.1:9119",
		core.KindHerdrTUI:  "/tmp/herdr.sock",
		core.KindHerdrCore: "/tmp/herdr-core.sock",
	}
	for _, src := range s.Sources {
		if src.ID != wantID[src.Kind] {
			t.Errorf("%s ID = %q, want %q", src.Kind, src.ID, wantID[src.Kind])
		}
		if src.ConnectionID != base {
			t.Errorf("%s ConnectionID = %q, want %q", src.Kind, src.ConnectionID, base)
		}
		if src.Name != "Edge" || src.Transport != "ssh" || src.SSHHost != "127.0.0.1" || src.SSHPort != 1 {
			t.Errorf("%s shared fields = %+v", src.Kind, src)
		}
		if src.SSHRemoteAddr != wantRemote[src.Kind] {
			t.Errorf("%s SSHRemoteAddr = %q, want %q", src.Kind, src.SSHRemoteAddr, wantRemote[src.Kind])
		}
	}
	if keys.data[base+"/hermes-token"] != "secret-token" {
		t.Fatalf("credentials under %q = %v, want shared connection owner", base, keys.data)
	}
	for _, id := range []string{base + "-herdr-tui", base + "-herdr-core"} {
		if _, ok := keys.data[id+"/hermes-token"]; ok {
			t.Fatalf("cretential written under sibling id %q: %v", id, keys.data)
		}
	}
	for _, src := range s.Sources {
		if got := a.secret(secretOwner(src), "hermes-token"); got != "secret-token" {
			t.Fatalf("secret for %s = %q", src.ID, got)
		}
	}
}

func TestEditingConnectionKeepsExistingIDsAndAppendsRemoves(t *testing.T) {
	base := core.SourceID("c100")
	baseStr := string(base)
	hermes := core.Source{ID: base, ConnectionID: baseStr, Kind: core.KindHermes, Name: "Old", Remote: true, Transport: "ssh", SSHHost: "dev.example.com"}
	tui := core.Source{ID: base + "-herdr-tui", ConnectionID: baseStr, Kind: core.KindHerdrTUI, Name: "Old", Remote: true, Transport: "ssh", SSHHost: "dev.example.com", SSHRemoteAddr: "/tmp/herdr.sock"}
	coreSrc := core.Source{ID: base + "-herdr-core", ConnectionID: baseStr, Kind: core.KindHerdrCore, Name: "Old", Remote: true, Transport: "ssh", SSHHost: "dev.example.com"}
	a := settingsSourcesApp(t, settingsRemote, hermes, tui, coreSrc)
	a.secrets = &testKeys{data: map[string]string{}}
	a.editSource(hermes)
	// Remove herdr-core, rename the connection, and add a custom relay target for herdr.
	a.setFormKinds([]core.SourceKind{core.KindHermes, core.KindHerdrTUI})
	a.form.name.Set("Renamed")
	a.kindDraft(core.KindHerdrTUI).sshRemoteAddr.Set("/tmp/new.sock")
	a.saveSource()
	if a.form.err != nil {
		t.Fatalf("edit save failed: %v", a.form.err)
	}
	s := a.settings.Get()
	if len(s.Sources) != 2 {
		t.Fatalf("sources after removal = %+v, want 2", s.Sources)
	}
	byKind := map[core.SourceKind]core.Source{}
	for _, src := range s.Sources {
		byKind[src.Kind] = src
		if src.Name != "Renamed" || src.ConnectionID != baseStr {
			t.Errorf("sibling not synced: %+v", src)
		}
	}
	if byKind[core.KindHermes].ID != base || byKind[core.KindHerdrTUI].ID != base+"-herdr-tui" {
		t.Fatalf("existing IDs changed: %+v", byKind)
	}
	if _, ok := byKind[core.KindHerdrCore]; ok {
		t.Fatal("unchecked herdr-core survived")
	}
	if _, ok := s.Access[core.SourceID(base+"-herdr-core")]; ok {
		t.Fatal("removed sibling access entry survived")
	}
	if byKind[core.KindHerdrTUI].SSHRemoteAddr != "/tmp/new.sock" {
		t.Fatalf("herdr SSHRemoteAddr = %q", byKind[core.KindHerdrTUI].SSHRemoteAddr)
	}
	// Re-adding herdr-core appends the sibling with the existing connection base.
	a.editSource(byKind[core.KindHermes])
	a.setFormKinds([]core.SourceKind{core.KindHermes, core.KindHerdrTUI, core.KindHerdrCore})
	a.saveSource()
	if a.form.err != nil {
		t.Fatalf("re-add save failed: %v", a.form.err)
	}
	s = a.settings.Get()
	if len(s.Sources) != 3 || s.Sources[0].ID != base || s.Sources[1].ID != base+"-herdr-tui" || s.Sources[2].ID != base+"-herdr-core" {
		t.Fatalf("sources after re-add = %+v", s.Sources)
	}
	for _, src := range s.Sources {
		if src.ConnectionID != baseStr {
			t.Fatalf("re-added sibling connection = %q, want %q", src.ConnectionID, baseStr)
		}
	}
}

func TestDirectRejectsNonHermesAndSaveRefusesIt(t *testing.T) {
	for _, src := range []core.Source{
		{ID: "h", Kind: core.KindHerdrTUI, Remote: true, Addr: "https://fixture.invalid"},
		{ID: "h", Kind: core.KindHerdrCore, Remote: true, Transport: "direct", Addr: "https://fixture.invalid"},
	} {
		err := validateRemoteSource(src)
		if err == nil || !strings.Contains(err.Error(), S("remote.directHermesOnly")) {
			t.Fatalf("direct %s error = %v", src.Kind, err)
		}
	}
	a := settingsSourcesApp(t, settingsRemote)
	a.secrets = &testKeys{data: map[string]string{}}
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	a.setFormKinds([]core.SourceKind{core.KindHermes, core.KindHerdrTUI})
	a.form.transport.Set(0)
	a.form.name.Set("Bad")
	a.form.addr.Set("https://fixture.invalid")
	a.saveSource()
	if a.form.err == nil || !strings.Contains(a.form.err.Error(), S("remote.directHermesOnly")) {
		t.Fatalf("save error = %v, want direct Hermes-only rejection", a.form.err)
	}
	if len(a.settings.Get().Sources) != 0 {
		t.Fatal("rejected direct connection was saved")
	}
}

func TestConnectionDisableSwitchAppliesToWholeGroupAndRowIsGrouped(t *testing.T) {
	base := core.SourceID("c200")
	baseStr := string(base)
	hermes := core.Source{ID: base, ConnectionID: baseStr, Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	tui := core.Source{ID: base + "-herdr-tui", ConnectionID: baseStr, Kind: core.KindHerdrTUI, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	coreSrc := core.Source{ID: base + "-herdr-core", ConnectionID: baseStr, Kind: core.KindHerdrCore, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	a := settingsSourcesApp(t, settingsRemote, hermes, tui, coreSrc)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	switchLabel := fmt.Sprintf(S("source.accessLabel"), "Edge")
	switchCount := 0
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleSwitch && n.Name == switchLabel {
			switchCount++
		}
	}
	if switchCount != 1 {
		t.Fatalf("grouped rows expose %d switches, want 1: %v", switchCount, tt.Texts())
	}
	for _, text := range []string{"SSH", "Hermes", "herdr", "herdr-core"} {
		if !tt.HasText(text) {
			t.Fatalf("grouped row lacks %q: %v", text, tt.Texts())
		}
	}
	if err := tt.Click(switchLabel); err != nil {
		t.Fatalf("click group switch: %v", err)
	}
	tt.Frame()
	s := a.settings.Get()
	for _, src := range []core.Source{hermes, tui, coreSrc} {
		if s.Enabled(src.ID) {
			t.Fatalf("%s stayed enabled after group disable", src.ID)
		}
	}
	if groupEnabled(s, groupSources(s.Sources)[0]) {
		t.Fatal("group still shows enabled after any sibling disabled")
	}
	// Enabling from any sibling clears every sibling's disabled flag.
	a.setSourceEnabled(tui, true)
	s = a.settings.Get()
	for _, src := range []core.Source{hermes, tui, coreSrc} {
		if !s.Enabled(src.ID) {
			t.Fatalf("%s stayed disabled after group enable", src.ID)
		}
	}
}

func TestDeletingConnectionRemovesAllSiblingsAndCredentials(t *testing.T) {
	base := core.SourceID("c300")
	baseStr := string(base)
	hermes := core.Source{ID: base, ConnectionID: baseStr, Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	tui := core.Source{ID: base + "-herdr-tui", ConnectionID: baseStr, Kind: core.KindHerdrTUI, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"}
	a := settingsSourcesApp(t, settingsRemote, hermes, tui)
	keys := &testKeys{data: map[string]string{baseStr + "/token": "tok", baseStr + "/sshpass": "pw"}}
	a.secrets = keys
	a.secretStoreOnce.Do(func() { a.secretStoreImpl = keys })
	a.removeSource(tui.ID)
	s := a.settings.Get()
	if len(s.Sources) != 0 {
		t.Fatalf("sources left after deleting connection: %+v", s.Sources)
	}
	if len(keys.data) != 0 {
		t.Fatalf("credentials left after deleting connection: %v", keys.data)
	}
}

func TestRelayTargetsPerSiblingAndDefaultKinds(t *testing.T) {
	a := newTestNoSource(t)
	base := core.SourceID("c400")
	baseStr := string(base)
	s := store.Settings{Sources: []core.Source{
		{ID: base, ConnectionID: baseStr, Kind: core.KindHermes, Name: "Local", Addr: "http://127.0.0.1:9119"},
		{ID: base + "-herdr-tui", ConnectionID: baseStr, Kind: core.KindHerdrTUI, Name: "Local", Addr: "/tmp/herdr.sock"},
		{ID: base + "-herdr-core", ConnectionID: baseStr, Kind: core.KindHerdrCore, Name: "Local", Addr: "/tmp/herdr-core.sock"},
	}}
	targets := a.relayTargets(s)
	if len(targets) != 3 {
		t.Fatalf("relay targets = %+v, want 3", targets)
	}
	ids := map[string]bool{}
	for _, target := range targets {
		ids[target.ID] = true
	}
	for _, want := range []string{"hermes", "herdr-tui", "herdr-core"} {
		if !ids[want] {
			t.Fatalf("targets %v lack default kind ID %q", ids, want)
		}
	}
	enabled := enabledSources(s, nil)
	if len(enabled) != 3 {
		t.Fatalf("enabledSources returned %d siblings, want 3", len(enabled))
	}
	var gotIDs []core.SourceID
	for _, src := range enabled {
		if src.ConnectionID != baseStr {
			t.Fatalf("enabled sibling connection = %q", src.ConnectionID)
		}
		gotIDs = append(gotIDs, src.ID)
	}
	if !reflect.DeepEqual(gotIDs, []core.SourceID{base, base + "-herdr-tui", base + "-herdr-core"}) {
		t.Fatalf("enabled source IDs = %v", gotIDs)
	}
}

func TestDirectRestrictionTranslations(t *testing.T) {
	everyKeyTranslated(t, "remote.directHermesOnly", "remote.directRemovedKinds", "remote.kindRequired", "remote.kindAtLeastOne")
}
